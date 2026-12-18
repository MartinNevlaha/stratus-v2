package main

import (
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"os/signal"
	"syscall"
	"time"

	"github.com/MartinNevlaha/stratus-v2/config"
	"github.com/MartinNevlaha/stratus-v2/worktree"
)

// coordinatorRun is one `stratus coordinator-run`. The fields that touch the process are
// injected so a test never changes directory or replaces itself.
type coordinatorRun struct {
	base   string // API base URL, http://localhost:<port>
	root   string // project root
	client *http.Client
	out    io.Writer
	chdir  func(dir string) error
	exec   func(argv []string) error // replaces the process; returns only on failure
}

// cmdCoordinatorRun is `stratus coordinator-run --flow <id> -- <claude argv...>`: the command a
// coordinator terminal runs. It prepares the flow's worktree in the foreground of the terminal,
// so the user sees the progress and can interrupt a hanging setup, then starts claude in it.
func cmdCoordinatorRun() {
	flowID, argv, err := parseCoordinatorRunArgs(os.Args[2:])
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
	root := os.Getenv("STRATUS_PROJECT_ROOT")
	if root == "" {
		if root, err = os.Getwd(); err != nil {
			fmt.Fprintf(os.Stderr, "coordinator-run: read working directory: %v\n", err)
			os.Exit(1)
		}
	}
	run := coordinatorRun{
		base:   fmt.Sprintf("http://localhost:%d", config.Load().Port), // STRATUS_PORT wins over .stratus.json
		root:   root,
		client: &http.Client{Timeout: 10 * time.Second},
		out:    os.Stdout,
		chdir:  enterDir,
		exec:   execReplace,
	}
	os.Exit(run.run(context.Background(), flowID, argv))
}

// parseCoordinatorRunArgs reads --flow <id> and the command after "--".
func parseCoordinatorRunArgs(args []string) (flowID string, argv []string, err error) {
	flags := flag.NewFlagSet("coordinator-run", flag.ContinueOnError)
	flags.SetOutput(io.Discard) // the caller reports the error
	id := flags.String("flow", "", "ID of the flow")
	if err := flags.Parse(args); err != nil {
		return "", nil, fmt.Errorf("coordinator-run: %w", err)
	}
	if *id == "" {
		return "", nil, fmt.Errorf("usage: stratus coordinator-run --flow <id> -- <claude argv...>: --flow is required")
	}
	if flags.NArg() == 0 {
		return "", nil, fmt.Errorf("usage: stratus coordinator-run --flow <id> -- <claude argv...>: the command to start is missing")
	}
	return *id, flags.Args(), nil
}

// enterDir changes to dir and points PWD at it, so claude does not inherit the PWD of the
// directory the terminal started in.
func enterDir(dir string) error {
	if err := os.Chdir(dir); err != nil {
		return fmt.Errorf("enter %s: %w", dir, err)
	}
	if err := os.Setenv("PWD", dir); err != nil {
		return fmt.Errorf("set PWD to %s: %w", dir, err)
	}
	return nil
}

// execReplace replaces the process with argv. It returns only when that fails.
func execReplace(argv []string) error {
	path, err := exec.LookPath(argv[0])
	if err != nil {
		return fmt.Errorf("find %s: %w", argv[0], err)
	}
	if err := syscall.Exec(path, argv, os.Environ()); err != nil {
		return fmt.Errorf("exec %s: %w", path, err)
	}
	return nil
}

// run prepares the worktree, reports it to the server and starts argv in it. It returns the
// exit code; with a real exec it returns only on failure.
func (c coordinatorRun) run(ctx context.Context, flowID string, argv []string) int {
	dir, branch, err := c.prepare(ctx, flowID)
	if err != nil {
		fmt.Fprintf(c.out, "Worktree sa nepodarilo pripraviť: %v. Koordinátor sa nespustí.\n", err)
		c.postReady(flowID, readyBody{Error: err.Error()})
		return 1
	}
	c.postReady(flowID, readyBody{Worktree: dir, Branch: branch})

	if err := c.chdir(dir); err != nil {
		fmt.Fprintf(c.out, "Koordinátora sa nepodarilo spustiť: %v\n", err)
		return 1
	}
	if err := c.exec(argv); err != nil {
		fmt.Fprintf(c.out, "Koordinátora sa nepodarilo spustiť: %v\n", err)
		return 1
	}
	return 0
}

// prepare makes the worktree ready and prints one calm line per step.
func (c coordinatorRun) prepare(ctx context.Context, flowID string) (dir, branch string, err error) {
	var f struct {
		Worktree string `json:"worktree"`
	}
	if err := c.getJSON("/api/flows/"+url.PathEscape(flowID), &f); err != nil {
		return "", "", fmt.Errorf("read flow %s: %w", flowID, err)
	}
	dir, branch, _, err = worktree.Prepare(ctx, c.root, flowID, f.Worktree)
	if err != nil {
		return "", "", err
	}
	fmt.Fprintf(c.out, "Worktree: %s (vetva %s)\n", dir, branch)

	included, err := worktree.CopyIncludes(c.root, dir)
	if err != nil {
		return "", "", err
	}
	if len(included) > 0 {
		fmt.Fprintf(c.out, "Skopírované zo .worktreeinclude: %d súborov\n", len(included))
	}
	assets, err := worktree.CopyClaudeAssets(c.root, dir)
	if err != nil {
		return "", "", err
	}
	if len(assets) > 0 {
		fmt.Fprintf(c.out, "Skopírované nastavenia Claude Code: %d súborov\n", len(assets))
	}

	done, err := worktree.SetupDone(ctx, dir)
	if err != nil {
		return "", "", err
	}
	if done {
		fmt.Fprintln(c.out, "Príprava preskočená: už bola dokončená.")
		return dir, branch, nil
	}
	var cfg config.WorktreeConfig
	if err := c.getJSON("/api/config/worktree", &cfg); err != nil {
		fmt.Fprintf(c.out, "Nastavenie prípravy sa nepodarilo načítať (%v), použijem automatickú detekciu.\n", err)
	}
	// Setup commands may fail; Run reports each failure and the launch goes on. Only a setup
	// that finished cleanly is marked done, so an interrupted or failed one runs again.
	steps := worktree.SetupCommands(dir, cfg.SetupCommands)
	if worktree.Succeeded(steps, runSetup(ctx, steps, c.out)) {
		if err := worktree.MarkSetupDone(ctx, dir); err != nil {
			fmt.Fprintf(c.out, "Dokončenie prípravy sa nepodarilo zapísať (%v), pri ďalšom spustení pobeží znova.\n", err)
		}
	}
	return dir, branch, nil
}

// runSetup runs the setup steps while Ctrl+C is caught. The steps run in the terminal's
// foreground process group, so Ctrl+C still ends a step that hangs, and the launch goes on to
// claude. Only caught (not ignored) signals return to their default across exec, so claude
// handles Ctrl+C as usual.
func runSetup(ctx context.Context, steps []worktree.Step, out io.Writer) []worktree.Result {
	interrupts := make(chan os.Signal, 1) // never read: Notify drops what does not fit
	signal.Notify(interrupts, os.Interrupt)
	defer signal.Stop(interrupts)
	return worktree.Run(ctx, steps, out)
}

// readyBody is the body of POST /api/flows/{id}/coordinator/ready.
type readyBody struct {
	Worktree string `json:"worktree"`
	Branch   string `json:"branch"`
	Error    string `json:"error,omitempty"`
}

// postReady tells the server how the preparation ended. A failure is one line, never fatal:
// the server may predate the route.
func (c coordinatorRun) postReady(flowID string, body readyBody) {
	data, err := json.Marshal(body)
	if err != nil {
		fmt.Fprintf(c.out, "Stav worktree sa nepodarilo odoslať serveru: encode: %v\n", err)
		return
	}
	resp, err := c.client.Post(c.base+"/api/flows/"+url.PathEscape(flowID)+"/coordinator/ready", "application/json", bytes.NewReader(data))
	if err != nil {
		fmt.Fprintf(c.out, "Stav worktree sa nepodarilo odoslať serveru: %v\n", err)
		return
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, resp.Body)
	if resp.StatusCode/100 != 2 {
		fmt.Fprintf(c.out, "Stav worktree sa nepodarilo odoslať serveru: HTTP %d\n", resp.StatusCode)
	}
}

func (c coordinatorRun) getJSON(path string, out any) error {
	resp, err := c.client.Get(c.base + path)
	if err != nil {
		return fmt.Errorf("get %s: %w", path, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("get %s: HTTP %d", path, resp.StatusCode)
	}
	if err := json.NewDecoder(resp.Body).Decode(out); err != nil {
		return fmt.Errorf("decode %s: %w", path, err)
	}
	return nil
}
