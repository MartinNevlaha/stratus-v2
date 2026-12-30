package main

import (
	"cmp"
	"context"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"log"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/MartinNevlaha/stratus-v2/api"
	"github.com/MartinNevlaha/stratus-v2/config"
	"github.com/MartinNevlaha/stratus-v2/db"
	"github.com/MartinNevlaha/stratus-v2/events"
	"github.com/MartinNevlaha/stratus-v2/hooks"
	"github.com/MartinNevlaha/stratus-v2/internal/insight/llm"
	"github.com/MartinNevlaha/stratus-v2/internal/insight/onboarding"
	"github.com/MartinNevlaha/stratus-v2/internal/insight/prompts"
	wiki_engine "github.com/MartinNevlaha/stratus-v2/internal/insight/wiki_engine"
	"github.com/MartinNevlaha/stratus-v2/internal/wikihost"
	"github.com/MartinNevlaha/stratus-v2/mcp"
	"github.com/MartinNevlaha/stratus-v2/orchestration"
	"github.com/MartinNevlaha/stratus-v2/terminal"
	"github.com/MartinNevlaha/stratus-v2/vexor"
)

const (
	sttContainerName = "stratus-stt"
	sttImageCPU      = "ghcr.io/speaches-ai/speaches:latest-cpu"
	sttImageCUDA     = "ghcr.io/speaches-ai/speaches:latest-cuda"
	sttDefaultModel  = "matoog/whisper-large-v3-turbo-sk-ct2"
	sttLegacySKModel = "NaiveNeuron/whisper-large-v3-turbo-sk"
	sttHost          = "http://localhost:8011"
)

//go:embed skills
var skillsFS embed.FS

//go:embed agents
var agentsFS embed.FS

//go:embed rules
var rulesFS embed.FS

// all: keeps the .claude-plugin/ manifests, which plain go:embed skips.
//
//go:embed all:mods
var modsFS embed.FS

//go:embed opencode-assets
var opencodeFS embed.FS

//go:embed static
var staticFiles embed.FS

func main() {
	if len(os.Args) < 2 {
		printUsage()
		os.Exit(1)
	}

	switch os.Args[1] {
	case "serve":
		cmdServe()
	case "mcp-serve":
		cmdMCPServe()
	case "hook":
		cmdHook()
	case "codex-hook":
		cmdCodexHook()
	case "init":
		cmdInit()
	case "update":
		cmdUpdate()
	case "refresh":
		cmdRefresh()
	case "statusline":
		cmdStatusline()
	case "version":
		fmt.Println("stratus v" + Version)
	case "port":
		cmdPort()
	case "onboard":
		cmdOnboard()
	case "ingest":
		cmdIngest()
	case "pty-host":
		cmdPtyHost()
	case "coordinator-run":
		cmdCoordinatorRun()
	default:
		fmt.Fprintf(os.Stderr, "unknown command: %s\n", os.Args[1])
		printUsage()
		os.Exit(1)
	}
}

func printUsage() {
	fmt.Fprintln(os.Stderr, `stratus - Claude Code extension framework

Commands:
  serve       Start HTTP API server + dashboard
  mcp-serve   Start MCP stdio server
  hook <name> Run a Claude Code hook handler
  init        Initialize stratus in the current project
              Flags: --force (re-run), --target [claude-code|codex],
              --ask-git-push (ask before every git push in this project)
  update      Update stratus binary and refresh project files
  refresh     Refresh agents, skills, and rules from the current binary
              Flags: --target [claude-code|codex]
  statusline  Emit ANSI status bar (invoked by Claude Code via settings.json)
  version     Print version
  port        Print the configured API port (reads .stratus.json / STRATUS_PORT env)
  onboard     Auto-generate project documentation wiki pages
  ingest      Ingest a PDF/URL/YouTube/markdown/text source into the wiki
              Flags: --tags a,b,c --title "..." --no-synth --skip-links
  coordinator-run  Prepare a flow's worktree, then start claude in it
              Usage: coordinator-run --flow <id> -- <claude argv...>`)
}

// llmAutodocEnricher calls an LLM to rewrite the base autodoc markdown into a
// richer functional description. Implements orchestration.WikiEnricher.
type llmAutodocEnricher struct {
	client   llm.Client
	language string
	// maxTokens caps the rewritten page (wiki.max_page_size_tokens); 0 = 2048.
	maxTokens int
}

func (e *llmAutodocEnricher) Enrich(ctx context.Context, w *orchestration.WorkflowState, base string) (string, error) {
	if e == nil || e.client == nil {
		return "", nil
	}
	sys := prompts.WithLanguage(
		prompts.Compose(prompts.WikiWorkflowEnrichment, prompts.ObsidianMarkdown),
		e.language,
	)

	ctxFields := map[string]any{
		"title":            w.Title,
		"workflow_id":      w.ID,
		"plan":             w.PlanContent,
		"tasks":            w.Tasks,
		"delegated_agents": w.Delegated,
		"change_summary":   w.ChangeSummary,
	}
	if w.RunSummary != "" {
		ctxFields["run_summary"] = w.RunSummary
	}
	userCtx, err := json.Marshal(ctxFields)
	if err != nil {
		return "", fmt.Errorf("autodoc enricher: marshal context: %w", err)
	}

	userMsg := fmt.Sprintf(
		"Workflow context (JSON):\n%s\n\nBase markdown to rewrite:\n\n%s",
		string(userCtx), base,
	)

	resp, err := e.client.Complete(ctx, llm.CompletionRequest{
		SystemPrompt: sys,
		Messages:     []llm.Message{{Role: "user", Content: userMsg}},
		MaxTokens:    cmp.Or(e.maxTokens, 2048),
		Temperature:  0.3,
	})
	if err != nil {
		return "", fmt.Errorf("autodoc enricher: llm complete: %w", err)
	}
	return resp.Content, nil
}

func cmdServe() {
	cfg := config.Load()
	database := mustOpenDB(cfg)
	defer database.Close()

	// Index governance docs on startup (best-effort)
	go func() {
		if err := database.IndexGovernance(cfg.ProjectRoot); err != nil {
			log.Printf("governance index warning: %v", err)
		}
	}()

	coord := orchestration.NewCoordinator(database)
	coord.SetWikiStore(database)
	// The event bus is always created. Nothing publishes to it or subscribes to it any more
	// (the coordinator's SetEventBus is a stub); it stays so the server keeps its SetEventBus seam.
	eventBus := events.NewInMemoryBus(1000)
	coord.SetEventBus(eventBus)
	vexorClient := vexor.New(cfg.Vexor.BinaryPath, cfg.Vexor.Model, cfg.Vexor.TimeoutSec, cfg.Vexor.IndexTimeoutSec).WithRoot(cfg.ProjectRoot)
	hub := api.NewHub()

	termMgr, err := terminal.NewManager(filepath.Join(cfg.ProjectDataDir(), "pty"))
	if err != nil {
		log.Fatalf("terminal manager: %v", err)
	}

	// Strip the "static/" prefix so the FS root is the build output directory.
	staticFS, err := fs.Sub(staticFiles, "static")
	if err != nil {
		log.Fatalf("static fs: %v", err)
	}

	var syncedVersion string
	var skippedFiles []string
	if cfg.SyncState != nil {
		syncedVersion = cfg.SyncState.SyncedVersion
		skippedFiles = cfg.SyncState.SkippedFiles
	}

	cfg.STT.Model = normalizeSTTModel(cfg.STT.Model)

	srv := api.NewServer(database, coord, vexorClient, hub, termMgr, cfg.ProjectRoot, cfg.STT.Endpoint, cfg.STT.Model, staticFS, Version, syncedVersion, skippedFiles, &cfg)
	if eventBus != nil {
		srv.SetEventBus(eventBus)
	}

	// bgCtx stops the background loops started below on shutdown.
	bgCtx, bgCancel := context.WithCancel(context.Background())

	// Wiki runtime: LLM ingest/maintenance/cluster jobs, the inbox watcher and
	// the startup staleness check, switched by wiki.enabled. Without a working
	// LLM client the host still runs the staleness check.
	var wikiHost *wikihost.Host
	if cfg.Wiki.Enabled {
		wikiClient, err := wikihost.NewLLMClient(cfg.LLM, database, cfg.DailyTokenBudget)
		if err != nil {
			log.Printf("warning: wiki LLM client unavailable, wiki LLM jobs are off: %v", err)
			wikiClient = nil
		}
		wikiHost = wikihost.New(database, cfg.Wiki, wikiClient, cfg.ProjectRoot, cfg.LLM.ContextTokens)
		wikiHost.Start(bgCtx)
		srv.SetWikiHost(wikiHost)
	}

	// Wire optional LLM enricher for wiki autodoc (learn→complete) and wiki link
	// suggestions. Fail-open: if no top-level provider is configured or the
	// client fails to init, the coordinator falls back to the template-only
	// autodoc and link rebuilds skip suggestions.
	if cfg.LLM.Provider != "" && cfg.LLM.Model != "" {
		autodocCfg := llm.Config{
			Provider:             cfg.LLM.Provider,
			Model:                cfg.LLM.Model,
			APIKey:               cfg.LLM.APIKey,
			BaseURL:              cfg.LLM.BaseURL,
			Timeout:              cfg.LLM.Timeout,
			MaxTokens:            cfg.LLM.MaxTokens,
			Temperature:          cfg.LLM.Temperature,
			MaxRetries:           cfg.LLM.MaxRetries,
			Concurrency:          cfg.LLM.Concurrency,
			MinRequestIntervalMs: cfg.LLM.MinRequestIntervalMs,
			Effort:               cfg.LLM.Effort,
		}.WithEnv()
		if autodocClient, err := llm.NewClient(autodocCfg); err == nil {
			coord.SetAutodocEnricher(&llmAutodocEnricher{client: autodocClient, language: cfg.Language, maxTokens: cfg.Wiki.MaxPageSizeTokens})
			srv.SetLLMClient(autodocClient)
			log.Printf("autodoc: using LLM enricher (provider=%s, model=%s)", autodocCfg.Provider, autodocCfg.Model)
		} else {
			log.Printf("autodoc: LLM client unavailable, using template fallback: %v", err)
		}
	}

	// Wire the summary-event sink so pipeline outcomes show up in the workflow
	// timeline.
	coord.SetLearnEventStore(database)
	if cfg.Learn.PipelineTimeoutSec > 0 {
		coord.SetLearnPipelineTimeout(time.Duration(cfg.Learn.PipelineTimeoutSec) * time.Second)
	}

	// Periodic vault pull: pull external .md edits from the Obsidian vault back
	// into the DB. Fail-open; intervals < 1 or wiki disabled skip the loop.
	if cfg.Wiki.Enabled && cfg.Wiki.VaultPath != "" && cfg.Wiki.VaultPullIntervalMinutes > 0 {
		interval := time.Duration(cfg.Wiki.VaultPullIntervalMinutes) * time.Minute
		go func() {
			ticker := time.NewTicker(interval)
			defer ticker.Stop()
			log.Printf("vault pull: enabled, every %s", interval)
			for {
				select {
				case <-bgCtx.Done():
					return
				case <-ticker.C:
					vs := srv.GetVaultSync()
					if vs == nil {
						continue
					}
					ctx, cancel := context.WithTimeout(bgCtx, interval)
					status, err := vs.PullAll(ctx)
					cancel()
					if err != nil {
						log.Printf("warn: vault pull: %v", err)
						continue
					}
					if status.PagesUpdated > 0 || status.PagesCreated > 0 || status.Conflicts > 0 {
						log.Printf("vault pull: scanned=%d created=%d updated=%d conflicts=%d",
							status.FilesScanned, status.PagesCreated, status.PagesUpdated, status.Conflicts)
					}
				}
			}
		}()
	}

	// Start the STT container (best-effort) when an endpoint points at it. It is
	// shared by every stratus on the machine, so no instance stops it; a
	// transcription that finds it down starts it again. The starter reads the
	// live config: Settings can change the endpoint while the server runs, and
	// a model chosen there is installed in the container at once.
	installModel := func(model string) { go sttInstallModel(sttHost, model) }
	startLocalSTT(cfg, sttStart, installModel)
	srv.SetModelInstaller(installModel)
	srv.SetSTTStarter(func() bool {
		var live config.Config
		_ = config.WithWriteLock(func() error {
			live.STT, live.Voice = cfg.STT, cfg.Voice
			return nil
		})
		return recoverLocalSTT(live, sttStart, installModel)
	})

	// Handle SIGINT/SIGTERM for graceful shutdown.
	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)
	go func() {
		<-sigCh
		log.Println("stratus shutting down…")
		bgCancel()
		if wikiHost != nil {
			wikiHost.Stop()
		}
		if eventBus != nil {
			eventBus.Close()
		}
		// The terminals keep running; the next server attaches to them again.
		termMgr.Disconnect()
		os.Exit(0)
	}()

	// Bind the port last, right before Serve: a port that is bound but not yet
	// served makes hooks and MCP clients wait for their timeouts while the
	// startup above (terminal takeover, STT) runs. Without STRATUS_PORT the bind
	// may fall through to the next free port, so it does not refuse a second
	// server; the terminal manager's lock does.
	configuredPort := cfg.Port
	ln, actualPort, err := listenAutoPort(configuredPort)
	if err != nil {
		log.Fatalf("server error: %v", err)
	}
	cfg.Port = actualPort
	if cfg.DevMode {
		log.Printf("stratus running in DEV mode — open http://localhost:5173 for frontend")
	}

	// Only a server that has started records its port: one that failed above
	// must not point the project's hooks and MCP clients at a dead port.
	if actualPort != configuredPort {
		log.Printf("stratus: port %d in use, serving on http://localhost:%d", configuredPort, actualPort)
		if err := config.SavePort(".stratus.json", actualPort); err != nil {
			log.Printf("warning: could not update .stratus.json with port %d: %v", actualPort, err)
		}
	} else {
		log.Printf("stratus serving on http://localhost:%d", cfg.Port)
	}
	if err := srv.Serve(ln); err != nil {
		log.Fatalf("server error: %v", err)
	}
}

// listenAutoPort tries to listen on the given loopback port: the dashboard has a
// terminal and no login, so it must not be reachable from the network. If
// STRATUS_PORT is set, it fails immediately on conflict. Otherwise it tries
// port+1 through port+10.
func listenAutoPort(port int) (net.Listener, int, error) {
	ln, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", port))
	if err == nil {
		return ln, port, nil
	}
	// If port was explicitly set via env var, don't auto-detect.
	if os.Getenv("STRATUS_PORT") != "" {
		return nil, 0, fmt.Errorf("port %d is not available (set via STRATUS_PORT): %w", port, err)
	}
	for p := port + 1; p <= port+10; p++ {
		ln, err = net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", p))
		if err == nil {
			return ln, p, nil
		}
	}
	return nil, 0, fmt.Errorf("no available port in range %d–%d", port, port+10)
}

// startLocalSTT starts the shared container through start only when the transcription or the
// speech endpoint points at it; after a start it installs through install the model of each
// endpoint that does. It reports whether the container is starting or running.
func startLocalSTT(cfg config.Config, start func(model string) bool, install func(model string)) bool {
	sttLocal := config.PointsAtLocalSTT(cfg.STT.Endpoint)
	speechLocal := config.PointsAtLocalSTT(cfg.Voice.TTSEndpoint)
	if !sttLocal && !speechLocal {
		return false
	}
	if !start(cfg.STT.Model) {
		return false
	}
	if sttLocal {
		install(cfg.STT.Model)
	}
	if speechLocal {
		install(cfg.Voice.TTSModel)
	}
	return true
}

// recoverLocalSTT starts the shared container again for a transcription that found it down,
// only when the transcription endpoint points at it; see startLocalSTT.
func recoverLocalSTT(cfg config.Config, start func(model string) bool, install func(model string)) bool {
	return config.PointsAtLocalSTT(cfg.STT.Endpoint) && startLocalSTT(cfg, start, install)
}

// sttStart starts the speaches STT container unless it is already running. It
// reports whether the container is running or was started.
func sttStart(model string) bool {
	if _, err := exec.LookPath("docker"); err != nil {
		return false
	}
	model = normalizeSTTModel(model)

	// Check existing container state.
	out, _ := exec.Command("docker", "inspect", "-f", "{{.State.Running}}", sttContainerName).Output()
	switch strings.TrimSpace(string(out)) {
	case "true":
		log.Printf("STT: container %q already running", sttContainerName)
		return true
	case "false":
		// Stale stopped container — remove so we can recreate with current config.
		exec.Command("docker", "rm", sttContainerName).Run()
	}

	gpu := sttDockerHasNVIDIA()
	if err := exec.Command("docker", sttRunArgs(model, gpu)...).Run(); err != nil {
		log.Printf("STT: could not start container: %v", err)
		return false
	}
	log.Printf("STT: container started (model: %s, gpu: %t)", model, gpu)
	return true
}

// sttRunArgs builds the `docker run` arguments; with gpu it uses the CUDA image.
func sttRunArgs(model string, gpu bool) []string {
	args := []string{
		"run", "-d",
		"--name", sttContainerName,
		"--restart", "unless-stopped",
		"-p", "8011:8000",
		"-e", "WHISPER__MODEL=" + model,
		"-v", "stratus-whisper-cache:/home/ubuntu/.cache/huggingface", // speaches runs as user ubuntu
	}
	if gpu {
		return append(args, "--gpus", "all", sttImageCUDA)
	}
	return append(args, sttImageCPU)
}

// sttDockerHasNVIDIA reports whether Docker has the NVIDIA container runtime.
func sttDockerHasNVIDIA() bool {
	out, err := exec.Command("docker", "info", "--format", "{{json .Runtimes}}").Output()
	return err == nil && strings.Contains(string(out), `"nvidia"`)
}

func normalizeSTTModel(model string) string {
	// "whisper-1" is the OpenAI API alias; speaches needs a HuggingFace model ID.
	// The previous Slovak default no longer appears in Speaches' model catalog.
	if model == "" || model == "whisper-1" || model == sttLegacySKModel {
		return sttDefaultModel
	}
	return model
}

// sttInstallModel waits for the speaches health endpoint then installs the model.
// speaches tracks installed models apart from the HuggingFace file cache and
// downloads one only when asked; installing an installed model is a no-op.
func sttInstallModel(host, model string) {
	client := &http.Client{Timeout: 5 * time.Second}
	// Wait up to 30s for the container to be healthy.
	for range 30 {
		resp, err := client.Get(host + "/health")
		if err == nil {
			resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				break
			}
		}
		time.Sleep(time.Second)
	}

	// POST /v1/models/{model_id} — triggers async download. Use a longer timeout
	// since speaches may need time to start the download before responding.
	installClient := &http.Client{Timeout: 120 * time.Second}
	encoded := strings.ReplaceAll(model, "/", "%2F")
	req, err := http.NewRequest(http.MethodPost, host+"/v1/models/"+encoded, nil)
	if err != nil {
		log.Printf("STT: model install request error: %v", err)
		return
	}
	resp, err := installClient.Do(req)
	if err != nil {
		log.Printf("STT: model install failed: %v", err)
		return
	}
	resp.Body.Close()
	if resp.StatusCode == http.StatusOK || resp.StatusCode == http.StatusCreated || resp.StatusCode == http.StatusConflict {
		log.Printf("STT: model %s installing/ready (status %d)", model, resp.StatusCode)
	} else {
		log.Printf("STT: model install returned %d", resp.StatusCode)
	}
}

// sttPullImage pulls the speaches Docker image during init (best-effort).
func sttPullImage() {
	if _, err := exec.LookPath("docker"); err != nil {
		fmt.Println("docker not found — skipping STT image pull (install Docker to enable voice input)")
		return
	}
	image := sttImageCPU
	if sttDockerHasNVIDIA() {
		image = sttImageCUDA
	}
	fmt.Printf("Pulling STT image (%s)… \n", image)
	cmd := exec.Command("docker", "pull", image)
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	if err := cmd.Run(); err != nil {
		fmt.Printf("warning: docker pull failed: %v\n", err)
		return
	}
	fmt.Println("STT image ready.")
}

func cmdPort() {
	cfg := config.Load()
	fmt.Println(cfg.Port)
}

// cmdPtyHost runs the holder process of one terminal:
// `stratus pty-host --socket <path> --id <id> [-- <command>...]`. The server
// starts it, so it is left out of the usage text.
func cmdPtyHost() {
	opts, err := ptyHostOptions(os.Args[2:])
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
	if err := terminal.RunHost(opts); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

// ptyHostOptions parses the arguments of `stratus pty-host`: --socket and --id,
// and after "--" the command that runs in place of the shell.
func ptyHostOptions(args []string) (terminal.HostOptions, error) {
	flags := flag.NewFlagSet("pty-host", flag.ContinueOnError)
	flags.SetOutput(io.Discard) // the caller reports the error
	socket := flags.String("socket", "", "path of the terminal's Unix socket")
	id := flags.String("id", "", "terminal session ID")
	if err := flags.Parse(args); err != nil {
		return terminal.HostOptions{}, fmt.Errorf("pty-host: %w", err)
	}
	return terminal.HostOptions{Socket: *socket, ID: *id, Command: flags.Args()}, nil
}

func cmdMCPServe() {
	cfg := config.Load()
	apiBase := fmt.Sprintf("http://localhost:%d", cfg.Port)

	httpClient := &http.Client{Timeout: 10 * time.Second}
	srv := mcp.New()
	opts, err := parseMCPRuntime(os.Args[2:])
	if err != nil {
		log.Fatal(err)
	}
	mcp.RegisterToolsForRuntime(srv, apiBase, httpClient, opts)

	if err := srv.Serve(); err != nil {
		log.Fatalf("mcp serve error: %v", err)
	}
}

func cmdHook() {
	if len(os.Args) < 3 {
		fmt.Fprintln(os.Stderr, "usage: stratus hook <name>")
		os.Exit(1)
	}
	hooks.Run(os.Args[2], hookHandlers)
}

// hookHandlers answers `stratus hook <name>`; the stratus plugin's hooks/hooks.json
// registers each of them with Claude Code, except the legacy entries named below.
var hookHandlers = map[string]hooks.Handler{
	"phase_guard":    hooks.PhaseGuard,
	"agent_guard":    hooks.AgentGuard,
	"watcher":        hooks.Watcher,
	"session_start":  hooks.SessionStart,
	"agent_activity": hooks.AgentActivity,
	"ask_question":   hooks.AskQuestion,
	"inbox":          hooks.Inbox,
	"session_end":    hooks.SessionEnd,

	// One process per event: hooks.json registers these. The legacy entries watcher, inbox,
	// coordinator_stop and voice_prompt stay handled for a project whose hooks.json
	// `stratus refresh` has not rewritten yet.
	"post_tool": hooks.PostTool,
	"prompt":    hooks.Prompt,
	"stop":      hooks.Stop,
	// wait_message is the second Stop entry, in the background (asyncRewake).
	"wait_message": hooks.WaitMessage,

	"coordinator_stop": hooks.StopCheck,
	"voice_prompt":     hooks.VoicePrompt,
}

func parseInitFlags() (force bool, target string) {
	target = "claude-code"
	for i := 2; i < len(os.Args); i++ {
		switch {
		case os.Args[i] == "--force":
			force = true
		case os.Args[i] == "--target" && i+1 < len(os.Args):
			target = os.Args[i+1]
			i++
		case strings.HasPrefix(os.Args[i], "--target="):
			target = strings.TrimPrefix(os.Args[i], "--target=")
		}
	}
	return
}

// initProject writes the project's .stratus.json, its Claude Code files and the sync state, and
// with askPush the git push rule. It returns false when the project is already initialised and
// force is off; the rule is still added then, since it does not need the rest of init.
func initProject(wd string, force, askPush bool) bool {
	cfgPath := filepath.Join(wd, ".stratus.json")

	if _, err := os.Stat(cfgPath); err == nil && !force {
		fmt.Println("stratus already initialized (.stratus.json exists) — use --force to re-run")
		if askPush {
			askGitPush(wd) // the rule does not need the rest of init
		}
		return false
	}

	// The last run's hashes, read before --force writes .stratus.json again.
	stored := storedAssetHashes()

	cfgContent := `{
  "port": 41777,
  "vexor": {
    "binary_path": "vexor",
    "model": "nomic-embed-text-v1.5",
    "timeout_sec": 15,
    "index_timeout_sec": 600
  },
  "stt": {
    "endpoint": "http://localhost:8011",
    "model": "matoog/whisper-large-v3-turbo-sk-ct2",
    "language": "sk"
  }
}
`
	if err := os.WriteFile(cfgPath, []byte(cfgContent), 0o644); err != nil {
		log.Fatalf("write .stratus.json: %v", err)
	}

	allHashes := make(map[string]string)
	initClaudeCode(wd, allHashes)
	skipped, err := installOpenCodePlugin(wd, stored, allHashes)
	if err != nil {
		log.Printf("warning: %v", err)
	}
	reportSkippedPlugin(skipped)
	if allHashes[opencodePluginKey] != "" {
		fmt.Printf("OpenCode comms plugin written to %s\n", opencodePluginFile)
	}
	if askPush {
		askGitPush(wd)
	}

	// Record sync state so future refreshes can detect user customizations.
	if err := saveSyncState(cfgPath, func(cfg *config.Config) {
		cfg.SyncState = &config.SyncState{
			SyncedVersion: Version,
			AssetHashes:   allHashes,
		}
	}); err != nil {
		log.Printf("warning: could not save sync state: %v", err)
	}
	return true
}

func cmdInit() {
	force, target := parseInitFlags()
	if err := checkTarget(target); err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
	if target == "codex" {
		root, _ := os.Getwd()
		if err := installCodex(root, false); err != nil {
			log.Fatal(err)
		}
		return
	}
	wd, _ := os.Getwd()
	if !initProject(wd, force, slices.Contains(os.Args[2:], "--ask-git-push")) {
		return
	}

	// Pull STT Docker image (best-effort — skip if docker not installed)
	sttPullImage()

	// Run initial Vexor index (best-effort — skip if vexor not installed)
	vexorIndex(wd)

	// Index governance docs into the DB (best-effort)
	governanceIndex(wd)

	// Detect non-greenfield project and suggest onboarding.
	if isNonGreenfield, confidence := onboarding.IsNonGreenfield(wd); isNonGreenfield {
		fmt.Printf("\n  Detected existing project (confidence: %.0f%%).\n", confidence*100)
		fmt.Println("  Run `stratus onboard` to auto-generate documentation wiki pages.")
	}

	printInitSummary()
	if note := inactiveRulesNote(wd); note != "" {
		fmt.Println()
		fmt.Println(note)
	}
}

// askGitPushRule is the permission rule that makes Claude Code ask before every git push.
const askGitPushRule = "Bash(git push *)"

// askGitPush adds the git push rule to the project's settings and tells the user how it went.
func askGitPush(wd string) {
	if err := initAskGitPush(wd); err != nil {
		log.Printf("warning: could not add the git push rule: %v", err)
		return
	}
	fmt.Printf("Claude Code will ask before git push (%s in permissions.ask of .claude/settings.json).\n", askGitPushRule)
}

// initAskGitPush adds "Bash(git push *)" to permissions.ask of <wd>/.claude/settings.json, once,
// creating the file when it is missing. Every other key is kept (the file is written back with
// sorted keys and two-space indentation). A file that is not a JSON object, or has a
// permissions or ask of another shape, is left untouched and reported.
func initAskGitPush(wd string) error {
	path := filepath.Join(wd, ".claude", "settings.json")
	settings := map[string]any{}
	switch data, err := os.ReadFile(path); {
	case errors.Is(err, os.ErrNotExist):
	case err != nil:
		return fmt.Errorf("read %s: %w", path, err)
	default:
		if err := json.Unmarshal(data, &settings); err != nil {
			return fmt.Errorf("parse %s: %w", path, err)
		}
		if settings == nil { // the file holds null
			return fmt.Errorf("parse %s: it is not a JSON object", path)
		}
	}
	perms := map[string]any{}
	if raw, ok := settings["permissions"]; ok {
		if perms, ok = raw.(map[string]any); !ok {
			return fmt.Errorf("%s: permissions is not an object", path)
		}
	}
	var ask []any
	if raw, ok := perms["ask"]; ok {
		if ask, ok = raw.([]any); !ok {
			return fmt.Errorf("%s: permissions.ask is not a list", path)
		}
	}
	if slices.Contains(ask, any(askGitPushRule)) {
		return nil
	}
	perms["ask"] = append(ask, askGitPushRule)
	settings["permissions"] = perms
	out, err := json.MarshalIndent(settings, "", "  ")
	if err != nil {
		return fmt.Errorf("encode %s: %w", path, err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return fmt.Errorf("create directory of %s: %w", path, err)
	}
	if err := os.WriteFile(path, append(out, '\n'), 0o644); err != nil {
		return fmt.Errorf("write %s: %w", path, err)
	}
	return nil
}

// initClaudeCode writes all Claude Code integration files: .mcp.json,
// .claude/skills|agents|rules, the stratus plugin (hooks) and mods in .claude/skills, and
// moves Stratus hooks out of .claude/settings.json into that plugin.
func initClaudeCode(wd string, allHashes map[string]string) {
	if err := writeMCP(wd); err != nil {
		log.Printf("warning: could not write .mcp.json: %v", err)
	}
	for _, spec := range []struct {
		fsys   embed.FS
		root   string
		subdir string
	}{
		{skillsFS, "skills", "skills"},
		{agentsFS, "agents", "agents"},
		{rulesFS, "rules", "rules"},
		{modsFS, "mods", "skills"}, // the stratus (hooks), mdview and stratus-hud plugins
	} {
		res, err := writeAssetsFS(spec.fsys, spec.root, spec.subdir, wd, nil)
		if err != nil {
			log.Printf("warning: could not write %s: %v", spec.root, err)
		}
		for k, v := range res.hashes {
			allHashes[k] = v
		}
	}
	if err := writeHooks(wd); err != nil {
		log.Printf("warning: could not register hooks: %v", err)
	}
}

// embeddedNames returns the sorted names of the entries directly under root in fsys,
// without a ".md" suffix; dirsOnly keeps directories only (skills, plugins).
func embeddedNames(fsys embed.FS, root string, dirsOnly bool) []string {
	entries, err := fs.ReadDir(fsys, root)
	if err != nil {
		return nil
	}
	var names []string
	for _, e := range entries {
		if dirsOnly != e.IsDir() {
			continue
		}
		names = append(names, strings.TrimSuffix(e.Name(), ".md"))
	}
	slices.Sort(names)
	return names
}

var hookCommandRe = regexp.MustCompile(`stratus hook (\w+)`)

// embeddedHookNames returns the sorted, deduplicated names of the hooks the embedded
// stratus plugin registers.
func embeddedHookNames() []string {
	data, err := modsFS.ReadFile("mods/stratus/hooks/hooks.json")
	if err != nil {
		return nil
	}
	var names []string
	for _, m := range hookCommandRe.FindAllSubmatch(data, -1) {
		names = append(names, string(m[1]))
	}
	slices.Sort(names)
	return slices.Compact(names)
}

// initSummary is the text printed after `stratus init`. It lists what ships from the
// embedded files, so it cannot drift from them.
func initSummary() string {
	var b strings.Builder
	b.WriteString("stratus initialized!\n\n")

	b.WriteString("Skills written to .claude/skills/:\n")
	for _, n := range embeddedNames(skillsFS, "skills", true) {
		fmt.Fprintf(&b, "  /%s\n", n)
	}
	b.WriteString("\nLarger changes run as a flow with the Superpowers plugin (flow_start, flow_steps).\n")
	b.WriteString("Install Superpowers 7.0.2 or 7.1.0 next to Stratus; small changes need no flow.\n\n")

	fmt.Fprintf(&b, "Agents written to .claude/agents/: %s\n\n", strings.Join(embeddedNames(agentsFS, "agents", false), ", "))
	fmt.Fprintf(&b, "Rules written to .claude/rules/: %s\n\n", strings.Join(embeddedNames(rulesFS, "rules", false), ", "))
	fmt.Fprintf(&b, "Hooks registered by the stratus plugin (.claude/skills/stratus/hooks/hooks.json): %s\n\n", strings.Join(embeddedHookNames(), ", "))
	b.WriteString("Statusline registered in .claude/settings.json — workflow status visible in Claude Code status bar\n\n")
	fmt.Fprintf(&b, "Plugins written to .claude/skills/ (Claude Code loads them once the project folder is trusted): %s\n\n", strings.Join(embeddedNames(modsFS, "mods", true), ", "))
	b.WriteString("ADRs and architecture docs are indexed for retrieve\n")
	return b.String()
}

func printInitSummary() {
	fmt.Print(initSummary())
}

// sha256hex returns the hex-encoded SHA-256 digest of data.
func sha256hex(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// diskSHA256 returns the SHA-256 hex digest of the file at path, or "" if the
// file cannot be read (does not exist, permission error, etc.).
func diskSHA256(path string) string {
	data, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	return sha256hex(data)
}

// assetWriteResult holds the outcome of a writeAssetsFS call.
type assetWriteResult struct {
	hashes  map[string]string // embedded path -> embedded hash (files written)
	skipped []string          // embedded paths skipped (user-customized)
}

// writeAssetsTo walks fsys starting at fsRoot, writing each file under destDir.
// When storedHashes is nil (force mode, used by init) every file is written
// unconditionally.  In smart mode (storedHashes != nil) the 3-way comparison is
// applied:
//
//   - stored hash == ""       → new in this version: write it, unless a different file
//     already sits there (someone else's, e.g. a mod they installed), which is reported
//   - embedded == stored      → unchanged in new version, skip write
//   - embedded == disk        → already current (another target wrote it this run)
//   - embedded != stored AND disk == stored  → user hasn't touched, safe to overwrite
//   - embedded != stored AND disk != stored  → user customized, skip and report
func writeAssetsTo(
	fsys embed.FS, fsRoot, destDir string,
	storedHashes map[string]string,
) (assetWriteResult, error) {
	result := assetWriteResult{hashes: make(map[string]string)}
	err := fs.WalkDir(fsys, fsRoot, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		data, err := fsys.ReadFile(path)
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(fsRoot, path)
		dest := filepath.Join(destDir, rel)

		embeddedHash := sha256hex(data)

		if storedHashes != nil {
			storedHash := storedHashes[path]
			onDisk := diskSHA256(dest)
			switch {
			case onDisk == embeddedHash:
				result.hashes[path] = embeddedHash
				return nil
			case storedHash == "" && onDisk != "":
				// New to Stratus, yet a different file is already there: not ours to replace.
				result.skipped = append(result.skipped, path)
				return nil
			case storedHash != "" && embeddedHash == storedHash:
				// Content unchanged in new binary — no need to write.
				return nil
			case storedHash != "" && onDisk != storedHash:
				// Disk differs from what we last wrote → user customized it, skip.
				result.skipped = append(result.skipped, path)
				return nil
			}
			// New file, or disk matches what we wrote → safe to (over)write.
		}

		if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(dest, data, 0o644); err != nil {
			return err
		}
		result.hashes[path] = embeddedHash
		return nil
	})
	return result, err
}

// writeAssetsFS is a convenience wrapper around writeAssetsTo that writes to
// <projectRoot>/.claude/<claudeSubdir>/.
func writeAssetsFS(
	fsys embed.FS, fsRoot, claudeSubdir, projectRoot string,
	storedHashes map[string]string,
) (assetWriteResult, error) {
	return writeAssetsTo(fsys, fsRoot, filepath.Join(projectRoot, ".claude", claudeSubdir), storedHashes)
}

// pluginDir is the stratus plugin init writes: Stratus' hooks, beside the mdview and
// stratus-hud mods. Each is a skills-directory plugin, which Claude Code loads from this
// project's .claude/skills once the folder is trusted, with no registration in settings.
const pluginDir = ".claude/skills/stratus"

// inactiveRulesNote is one line naming the rules the installed stratus plugin's hooks.json
// leaves off because it does not register their guard (a customized copy that refresh
// skipped, for example); "" when it registers them all.
func inactiveRulesNote(projectRoot string) string {
	rel := pluginDir + "/hooks/hooks.json"
	data, _ := os.ReadFile(filepath.Join(projectRoot, rel)) // a missing file registers nothing
	var guards, rules []string
	for _, g := range []struct{ hook, rule string }{{"agent_guard", "1"}, {"phase_guard", "2"}} {
		if !strings.Contains(string(data), "stratus hook "+g.hook) {
			guards, rules = append(guards, g.hook), append(rules, g.rule)
		}
	}
	switch len(rules) {
	case 0:
		return ""
	case 1:
		return fmt.Sprintf("note: %s does not register %s, so rule %s is not active until that file is updated or reset.", rel, guards[0], rules[0])
	}
	return fmt.Sprintf("note: %s does not register %s, so rules %s are not active until that file is updated or reset.",
		rel, joinAnd(guards), joinAnd(rules))
}

// joinAnd lists two or more items as "a and b" or "a, b and c".
func joinAnd(items []string) string {
	last := len(items) - 1
	return strings.Join(items[:last], ", ") + " and " + items[last]
}

// cmdUpdate updates the stratus binary via `go install`, then re-execs the new
// binary with `stratus refresh` to update project files from the latest embedded content.
func cmdUpdate() {
	if _, err := exec.LookPath("go"); err != nil {
		fmt.Fprintln(os.Stderr, "error: 'go' not found in PATH — install Go or update manually:")
		fmt.Fprintln(os.Stderr, "  go install github.com/MartinNevlaha/stratus-v2/cmd/stratus@latest")
		os.Exit(1)
	}

	fmt.Println("Updating stratus binary…")
	cmd := exec.Command("go", "install", "github.com/MartinNevlaha/stratus-v2/cmd/stratus@latest")
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	if err := cmd.Run(); err != nil {
		log.Fatalf("update failed: %v", err)
	}
	fmt.Println("Binary updated.")

	// Locate the newly installed binary and re-exec it with `refresh`
	// so project files are written from the new binary's embedded content.
	gopath := os.Getenv("GOPATH")
	if gopath == "" {
		home, _ := os.UserHomeDir()
		gopath = filepath.Join(home, "go")
	}
	newBin := filepath.Join(gopath, "bin", "stratus")

	wd, _ := os.Getwd()
	refresh := exec.Command(newBin, "refresh")
	refresh.Dir = wd
	refresh.Stdout = os.Stdout
	refresh.Stderr = os.Stderr
	if err := refresh.Run(); err != nil {
		log.Fatalf("refresh failed: %v", err)
	}
}

// cmdRefresh re-writes agents, skills, and rules from the current binary's
// embedded content. Safe to run on an already-initialized project — it writes
// sync_state to .stratus.json and keeps the file's other sections (including
// those of removed features), and never touches .mcp.json.
//
// Smart mode: if sync_state.asset_hashes is present in .stratus.json, files
// that the user has customized (disk hash differs from stored hash) are skipped
// rather than overwritten.
//
// Flags: --target [claude-code|codex]
func cmdRefresh() {
	_, target := parseInitFlags() // reuse flag parser; force is ignored for refresh
	if err := checkTarget(target); err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
	if target == "codex" {
		root, _ := os.Getwd()
		// A project initialised for Codex only may have no .stratus.json yet: nothing to prune
		// or update then.
		if _, err := os.Stat(filepath.Join(root, ".stratus.json")); err == nil {
			cfgPath, stored := filepath.Join(root, ".stratus.json"), storedAssetHashes()
			pruneAssets(root, cfgPath, stored)
			if err := refreshOpenCodePlugin(root, cfgPath, stored); err != nil {
				log.Printf("warning: %v", err)
			}
		}
		cleanOpenCodeConfig(root)
		if err := installCodex(root, true); err != nil {
			log.Fatal(err)
		}
		return
	}
	wd, _ := os.Getwd()
	cfgPath := filepath.Join(wd, ".stratus.json")

	if _, err := os.Stat(cfgPath); err != nil {
		fmt.Fprintln(os.Stderr, "error: stratus not initialized here (no .stratus.json) — run `stratus init` first")
		os.Exit(1)
	}

	storedHashes := storedAssetHashes()
	pruneAssets(wd, cfgPath, storedHashes)
	cleanOpenCodeConfig(wd)

	allHashes := make(map[string]string)
	allSkipped := refreshClaudeCode(wd, storedHashes, allHashes)
	skipped, err := installOpenCodePlugin(wd, storedHashes, allHashes)
	if err != nil {
		log.Printf("warning: %v", err)
	}
	allSkipped = append(allSkipped, skipped...)

	slices.Sort(allSkipped)
	allSkipped = slices.Compact(allSkipped)

	// Persist updated sync state.
	if err := saveSyncState(cfgPath, func(cfg *config.Config) {
		if cfg.SyncState == nil {
			cfg.SyncState = &config.SyncState{}
		}
		if cfg.SyncState.AssetHashes == nil {
			cfg.SyncState.AssetHashes = make(map[string]string)
		}
		for k, v := range allHashes {
			cfg.SyncState.AssetHashes[k] = v
		}
		cfg.SyncState.SyncedVersion = Version
		cfg.SyncState.SkippedFiles = allSkipped
	}); err != nil {
		log.Printf("warning: could not save sync state: %v", err)
	}

	if len(allSkipped) > 0 {
		fmt.Printf("stratus refreshed — %d customized file(s) skipped (your changes preserved).\n", len(allSkipped))
		for _, f := range allSkipped {
			fmt.Printf("  ⚠ skipped: %s\n", f)
		}
		fmt.Println("Run /sync-stratus to review the new asset versions.")
	} else {
		fmt.Println("stratus refreshed — agents, skills, rules, mods, and hooks updated to latest version.")
	}
	if note := inactiveRulesNote(wd); note != "" {
		fmt.Println(note)
	}
}

// storedAssetHashes returns sync_state.asset_hashes of the .stratus.json in the working directory.
func storedAssetHashes() map[string]string {
	cfg := config.Load()
	if cfg.SyncState == nil {
		return nil
	}
	return cfg.SyncState.AssetHashes
}

// saveSyncState reloads the config from disk right before saving and applies
// only the sync-state change. init and refresh copy assets for a while, and
// the server (another process, outside config's in-process write lock) may
// save settings in the meantime; saving the copy loaded at start would undo them.
func saveSyncState(cfgPath string, apply func(*config.Config)) error {
	cfg := config.Load()
	apply(&cfg)
	return cfg.Save(cfgPath)
}

// refreshClaudeCode refreshes Claude Code assets (skills, agents, rules, hooks).
func refreshClaudeCode(wd string, storedHashes map[string]string, allHashes map[string]string) []string {
	var allSkipped []string
	for _, spec := range []struct {
		fsys   embed.FS
		root   string
		subdir string
	}{
		{skillsFS, "skills", "skills"},
		{agentsFS, "agents", "agents"},
		{rulesFS, "rules", "rules"},
		{modsFS, "mods", "skills"}, // the stratus (hooks), mdview and stratus-hud plugins
	} {
		res, err := writeAssetsFS(spec.fsys, spec.root, spec.subdir, wd, storedHashes)
		if err != nil {
			log.Printf("warning: %v", err)
		}
		for k, v := range res.hashes {
			allHashes[k] = v
		}
		allSkipped = append(allSkipped, res.skipped...)
	}
	if err := writeHooks(wd); err != nil {
		log.Printf("warning: could not register hooks: %v", err)
	}
	return allSkipped
}

// writeMCP merges the stratus MCP server entry into <project>/.mcp.json.
// If the file already contains other MCP servers they are preserved.
func writeMCP(projectRoot string) error {
	mcpPath := filepath.Join(projectRoot, ".mcp.json")

	// Read existing config (best-effort).
	var existing map[string]any
	if data, err := os.ReadFile(mcpPath); err == nil {
		_ = json.Unmarshal(data, &existing)
	}
	if existing == nil {
		existing = map[string]any{}
	}

	// Get or create "mcpServers" object.
	servers, _ := existing["mcpServers"].(map[string]any)
	if servers == nil {
		servers = map[string]any{}
	}

	// Only add stratus if not already present.
	if _, ok := servers["stratus"]; !ok {
		servers["stratus"] = map[string]any{
			"type":    "stdio",
			"command": "stratus",
			"args":    []string{"mcp-serve"},
		}
	}

	existing["mcpServers"] = servers
	out, err := json.MarshalIndent(existing, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(mcpPath, append(out, '\n'), 0o644)
}

// writeHooks registers stratus hooks in <project>/.claude/settings.json.
// It reads the existing file (if any), merges the stratus hooks without
// disturbing user-defined hooks, then writes the result back.
func writeHooks(projectRoot string) error {
	claudeDir := filepath.Join(projectRoot, ".claude")
	if err := os.MkdirAll(claudeDir, 0o755); err != nil {
		return err
	}

	settingsPath := filepath.Join(claudeDir, "settings.json")

	// Read existing settings; a missing file starts empty, one that cannot be read or parsed is
	// left untouched (writing {} over it would lose the user's settings).
	settings := map[string]any{}
	switch data, err := os.ReadFile(settingsPath); {
	case errors.Is(err, os.ErrNotExist):
	case err != nil:
		return fmt.Errorf("read %s: %w", settingsPath, err)
	default:
		if err := json.Unmarshal(data, &settings); err != nil {
			return fmt.Errorf("parse %s: %w", settingsPath, err)
		}
		if settings == nil { // the file holds null
			return fmt.Errorf("parse %s: it is not a JSON object", settingsPath)
		}
	}

	// The stratus plugin registers the hooks now; once its hooks.json is in place, drop
	// every entry an earlier version wrote here, and the events and hooks object that
	// leaves empty. Without it (the plugin could not be written) the entries stay, so the
	// guards keep running.
	_, pluginErr := os.Stat(filepath.Join(projectRoot, pluginDir, "hooks", "hooks.json"))
	if hooksSection, ok := settings["hooks"].(map[string]any); ok && pluginErr == nil {
		for event, raw := range hooksSection {
			groups, _ := raw.([]any)
			if groups = removeStratusHooks(groups); len(groups) > 0 {
				hooksSection[event] = groups
			} else {
				delete(hooksSection, event)
			}
		}
		if len(hooksSection) == 0 {
			delete(settings, "hooks")
		}
	}

	// Register env non-destructively (preserve user customisation).
	envSection, _ := settings["env"].(map[string]any)
	if envSection == nil {
		envSection = map[string]any{}
	}
	// Agent teams are no longer enabled by default: with them on, every subagent Claude
	// names launches as a teammate instead of returning its result like a subagent.
	// Drop the "1" earlier versions wrote; keep the setting in .claude/settings.local.json
	// to use teams anyway.
	if envSection["CLAUDE_CODE_EXPERIMENTAL_AGENT_TEAMS"] == "1" {
		delete(envSection, "CLAUDE_CODE_EXPERIMENTAL_AGENT_TEAMS")
		fmt.Println("Removed CLAUDE_CODE_EXPERIMENTAL_AGENT_TEAMS=1 from .claude/settings.json (agent teams are now opt-in; set it in .claude/settings.local.json to keep them).")
	}
	// Earlier versions wrote STRATUS_EXECUTOR, which nothing reads.
	if envSection["STRATUS_EXECUTOR"] == "cc" {
		delete(envSection, "STRATUS_EXECUTOR")
	}
	if len(envSection) > 0 {
		settings["env"] = envSection
	} else {
		delete(settings, "env")
	}

	// Register statusLine non-destructively (preserve user customisation).
	if _, ok := settings["statusLine"]; !ok {
		settings["statusLine"] = map[string]any{
			"type":            "command",
			"command":         "stratus statusline",
			"padding":         0,
			"refreshInterval": 5,
		}
	}

	out, err := json.MarshalIndent(settings, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(settingsPath, append(out, '\n'), 0o644)
}

// removeStratusHooks drops every "stratus hook <name>" command from the hook groups, and
// any group that leaves empty.
func removeStratusHooks(groups []any) []any {
	var kept []any
	for _, g := range groups {
		group, ok := g.(map[string]any)
		if !ok {
			kept = append(kept, g)
			continue
		}

		hooksList, _ := group["hooks"].([]any)
		var hookKept []any
		for _, h := range hooksList {
			entry, ok := h.(map[string]any)
			if !ok {
				hookKept = append(hookKept, h)
				continue
			}
			if cmd, _ := entry["command"].(string); strings.HasPrefix(cmd, "stratus hook ") {
				continue
			}
			hookKept = append(hookKept, h)
		}
		if len(hookKept) == 0 {
			continue
		}
		group["hooks"] = hookKept
		kept = append(kept, group)
	}
	return kept
}

// vexorIndex runs `vexor index` in the project root directory.
// Best-effort: skipped silently if the vexor binary is not installed.
func vexorIndex(projectRoot string) {
	if _, err := exec.LookPath("vexor"); err != nil {
		fmt.Println("vexor not found — skipping code index (install vexor to enable semantic code search)")
		return
	}
	fmt.Print("Indexing codebase with vexor… ")
	cmd := exec.Command("vexor", "index")
	cmd.Dir = projectRoot
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	if err := cmd.Run(); err != nil {
		fmt.Printf("warning: vexor index failed: %v\n", err)
		return
	}
	fmt.Println("done.")
}

// governanceIndex indexes governance docs into the DB at init time.
// Best-effort: errors are printed as warnings, never fatal.
func governanceIndex(projectRoot string) {
	fmt.Print("Indexing governance docs… ")
	cfg := config.Load()
	database := mustOpenDB(cfg)
	defer database.Close()
	if err := database.IndexGovernance(projectRoot); err != nil {
		fmt.Printf("warning: governance index failed: %v\n", err)
		return
	}
	fmt.Println("done.")
}

func mustOpenDB(cfg config.Config) *db.DB {
	projectDir := cfg.ProjectDataDir()
	dbPath := filepath.Join(projectDir, "stratus.db")
	database, err := db.Open(dbPath)
	if err != nil {
		log.Fatalf("open database: %v", err)
	}
	writeProjectInfo(projectDir, cfg.ProjectRoot)
	return database
}

func writeProjectInfo(dir, projectRoot string) {
	infoPath := filepath.Join(dir, "project_info.json")
	if _, err := os.Stat(infoPath); err == nil {
		return
	}
	info := map[string]string{
		"project_root": projectRoot,
		"created_at":   time.Now().UTC().Format(time.RFC3339),
	}
	data, _ := json.MarshalIndent(info, "", "  ")
	_ = os.WriteFile(infoPath, data, 0o644)
}

func cmdOnboard() {
	// Parse flags
	depth := "standard"
	outputDir := ""
	dryRun := false
	maxPages := 0

	for i := 2; i < len(os.Args); i++ {
		switch os.Args[i] {
		case "--depth":
			if i+1 < len(os.Args) {
				i++
				depth = os.Args[i]
			}
		case "--output-dir":
			if i+1 < len(os.Args) {
				i++
				outputDir = os.Args[i]
			}
		case "--dry-run":
			dryRun = true
		case "--max-pages":
			if i+1 < len(os.Args) {
				i++
				n, parseErr := strconv.Atoi(os.Args[i])
				if parseErr != nil {
					fmt.Fprintf(os.Stderr, "invalid --max-pages value %q: must be a number\n", os.Args[i])
					os.Exit(1)
				}
				maxPages = n
			}
		default:
			fmt.Fprintf(os.Stderr, "unknown flag: %s\n", os.Args[i])
			os.Exit(1)
		}
	}

	// Validate depth
	validDepths := map[string]bool{"shallow": true, "standard": true, "deep": true}
	if !validDepths[depth] {
		fmt.Fprintf(os.Stderr, "invalid depth %q, must be one of: shallow, standard, deep\n", depth)
		os.Exit(1)
	}

	// Validate output-dir path traversal.
	if outputDir != "" {
		abs, absErr := filepath.Abs(outputDir)
		if absErr != nil {
			fmt.Fprintf(os.Stderr, "invalid --output-dir: %v\n", absErr)
			os.Exit(1)
		}
		wd, _ := os.Getwd()
		projectRoot, _ := filepath.Abs(wd)
		if !strings.HasPrefix(abs, projectRoot+string(filepath.Separator)) && abs != projectRoot {
			fmt.Fprintf(os.Stderr, "--output-dir must be within the project directory\n")
			os.Exit(1)
		}
	}

	cfg := config.Load()
	wd, err := os.Getwd()
	if err != nil {
		log.Fatalf("onboard: get working directory: %v", err)
	}

	fmt.Println("  Scanning project...")
	profile, err := onboarding.ScanProject(wd, depth, cfg.LLM.ContextTokens)
	if err != nil {
		log.Fatalf("onboard: scan project: %v", err)
	}

	if dryRun {
		data, _ := json.MarshalIndent(profile, "", "  ")
		fmt.Println(string(data))
		return
	}

	// Open database
	dataDir := cfg.ProjectDataDir()
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		log.Fatalf("onboard: create data dir: %v", err)
	}
	database, err := db.Open(filepath.Join(dataDir, "stratus.db"))
	if err != nil {
		log.Fatalf("onboard: open database: %v", err)
	}
	defer database.Close()

	// Create LLM client
	llmCfg := llm.Config{
		Provider:             cfg.LLM.Provider,
		Model:                cfg.LLM.Model,
		APIKey:               cfg.LLM.APIKey,
		BaseURL:              cfg.LLM.BaseURL,
		Timeout:              cfg.LLM.Timeout,
		MaxTokens:            cfg.LLM.MaxTokens,
		Temperature:          cfg.LLM.Temperature,
		MaxRetries:           cfg.LLM.MaxRetries,
		Concurrency:          cfg.LLM.Concurrency,
		MinRequestIntervalMs: cfg.LLM.MinRequestIntervalMs,
		Effort:               cfg.LLM.Effort,
	}.WithEnv()

	if llmCfg.Provider == "" {
		fmt.Fprintln(os.Stderr, "  Error: No LLM provider configured.")
		fmt.Fprintln(os.Stderr, "  Set llm.provider and llm.api_key in .stratus.json, or set LLM_API_KEY env var.")
		os.Exit(1)
	}

	bareClient, err := llm.NewClient(llmCfg)
	if err != nil {
		log.Fatalf("onboard: create LLM client: %v", err)
	}
	budgetedClient := llm.NewBudgetedClient(bareClient, database, cfg.DailyTokenBudget)
	llmClient := llm.NewSubsystemClient(budgetedClient, "onboarding", llm.PriorityMedium)

	// Create wiki store, linker, vault sync
	wikiStore := wiki_engine.NewDBWikiStore(database)
	linker := wiki_engine.NewLinker(wikiStore)
	var vaultSync *wiki_engine.VaultSync
	if cfg.Wiki.VaultPath != "" {
		vaultSync = wiki_engine.NewVaultSync(wikiStore, cfg.Wiki.VaultPath)
	}

	// Determine max pages
	if maxPages <= 0 {
		maxPages = cfg.Wiki.OnboardingMaxPages
	}
	if maxPages <= 0 {
		maxPages = 20
	}

	// Run onboarding
	fmt.Printf("  Generating documentation (depth=%s, max_pages=%d)...\n", depth, maxPages)
	result, err := onboarding.RunOnboarding(
		context.Background(),
		wikiStore,
		llmClient,
		linker,
		vaultSync,
		profile,
		onboarding.OnboardingOpts{
			Depth:     depth,
			MaxPages:  maxPages,
			OutputDir: outputDir,
			ProgressFn: func(p onboarding.OnboardingProgress) {
				if p.CurrentPage != "" {
					fmt.Printf("  [%d/%d] %s\n", p.Generated, p.Total, p.CurrentPage)
				}
			},
		},
	)
	if err != nil {
		log.Fatalf("onboard: %v", err)
	}

	// Print summary
	fmt.Println()
	fmt.Printf("  Onboarding complete:\n")
	fmt.Printf("    Pages generated: %d\n", result.PagesGenerated)
	if result.PagesSkipped > 0 {
		fmt.Printf("    Pages skipped:   %d (already exist)\n", result.PagesSkipped)
	}
	if result.PagesFailed > 0 {
		fmt.Printf("    Pages failed:    %d\n", result.PagesFailed)
	}
	fmt.Printf("    Links created:   %d\n", result.LinksCreated)
	fmt.Printf("    Tokens used:     %d\n", result.TokensUsed)
	if result.VaultSynced {
		fmt.Printf("    Vault synced:    yes (%s)\n", cfg.Wiki.VaultPath)
	}
	if result.OutputDir != "" {
		fmt.Printf("    Output dir:      %s\n", result.OutputDir)
	}
	fmt.Printf("    Duration:        %s\n", result.Duration.Round(time.Millisecond))
}
