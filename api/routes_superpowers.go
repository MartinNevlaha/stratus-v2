package api

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/MartinNevlaha/stratus-v2/flow"
)

const (
	superpowersReleaseURL = "https://api.github.com/repos/obra/superpowers/releases/latest"
	superpowersPluginKey  = "superpowers@"
	superpowersCacheTTL   = 6 * time.Hour
	superpowersRetryAfter = time.Minute // how long a failed GitHub lookup is not repeated
	superpowersCmdTimeout = 5 * time.Minute
	// superpowersWaitDelay bounds the wait for descendants (git, ...) that keep the output pipe open
	// after the claude process was killed.
	superpowersWaitDelay = 10 * time.Second
)

var marketplaceNameRE = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)

// superpowersInstall is one installation of the Superpowers plugin from
// ~/.claude/plugins/installed_plugins.json. MarketplaceOffers and MarketplaceBehind
// are filled by the status handler.
type superpowersInstall struct {
	Scope             string `json:"scope"`
	Version           string `json:"version"`
	Marketplace       string `json:"marketplace"`
	ProjectPath       string `json:"project_path"`
	GitCommitSha      string `json:"git_commit_sha"`
	MarketplaceOffers string `json:"marketplace_offers"`
	MarketplaceBehind bool   `json:"marketplace_behind"`
	// Enabled is the install's enabledPlugins value: the user settings' for a user install, the
	// one its own project's sessions see (local over project over user) for a project or local one.
	Enabled bool `json:"enabled"`
}

// marketplaceInfo is what a marketplace lists for Superpowers: a version, a commit, or neither.
type marketplaceInfo struct {
	Version string `json:"version"`
	Sha     string `json:"sha"`
}

type superpowersStatus struct {
	Installed       []superpowersInstall       `json:"installed"`
	Latest          string                     `json:"latest"`
	LatestURL       string                     `json:"latest_url"`
	Verified        []string                   `json:"verified"`
	Marketplaces    map[string]marketplaceInfo `json:"marketplaces"`
	UpdateAvailable bool                       `json:"update_available"`
	Updating        bool                       `json:"updating"`
	// EnabledHere tells whether Claude Code loads Superpowers in this project's sessions.
	EnabledHere bool `json:"enabled_here"`
}

// superpowersLatest caches the latest GitHub release of Superpowers.
type superpowersLatest struct {
	mu      sync.Mutex
	version string
	url     string
	until   time.Time // the cached answer (or failure) is good until then
}

// readSuperpowersInstalls lists every installation of Superpowers from
// <home>/.claude/plugins/installed_plugins.json. A missing file means none.
func readSuperpowersInstalls(home string) ([]superpowersInstall, error) {
	path := filepath.Join(home, ".claude", "plugins", "installed_plugins.json")
	raw, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", path, err)
	}
	var file struct {
		Plugins map[string][]struct {
			Scope        string `json:"scope"`
			Version      string `json:"version"`
			ProjectPath  string `json:"projectPath"`
			GitCommitSha string `json:"gitCommitSha"`
		} `json:"plugins"`
	}
	if err := json.Unmarshal(raw, &file); err != nil {
		return nil, fmt.Errorf("parse %s: %w", path, err)
	}
	keys := make([]string, 0, len(file.Plugins))
	for key := range file.Plugins {
		if strings.HasPrefix(key, superpowersPluginKey) {
			keys = append(keys, key)
		}
	}
	sort.Strings(keys)
	var out []superpowersInstall
	for _, key := range keys {
		for _, e := range file.Plugins[key] {
			out = append(out, superpowersInstall{
				Scope:        e.Scope,
				Version:      e.Version,
				Marketplace:  strings.TrimPrefix(key, superpowersPluginKey),
				ProjectPath:  e.ProjectPath,
				GitCommitSha: e.GitCommitSha,
			})
		}
	}
	return out, nil
}

// marketplaceSuperpowers returns the version and the source commit a marketplace lists for
// Superpowers, each "" when absent, null, or when the marketplace cannot be read.
func marketplaceSuperpowers(home, mkt string) (version, sha string) {
	path := filepath.Join(home, ".claude", "plugins", "marketplaces", mkt, ".claude-plugin", "marketplace.json")
	raw, err := os.ReadFile(path)
	if err != nil {
		return "", ""
	}
	// A plugin's source is an object or, for plugins inside the marketplace, a path string.
	var file struct {
		Plugins []struct {
			Name    string          `json:"name"`
			Version *string         `json:"version"`
			Source  json.RawMessage `json:"source"`
		} `json:"plugins"`
	}
	if json.Unmarshal(raw, &file) != nil {
		return "", ""
	}
	for _, p := range file.Plugins {
		if p.Name != "superpowers" {
			continue
		}
		if p.Version != nil {
			version = *p.Version
		}
		var src struct {
			Sha string `json:"sha"`
		}
		if json.Unmarshal(p.Source, &src) != nil {
			return version, ""
		}
		return version, src.Sha
	}
	return "", ""
}

// pluginSetting returns the enabledPlugins value of key in the settings file at path and whether
// the file sets one. Anything but true counts as disabled.
func pluginSetting(path, key string) (enabled, set bool) {
	raw, err := os.ReadFile(path)
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			log.Printf("superpowers: read %s: %v", path, err)
		}
		return false, false
	}
	var file struct {
		EnabledPlugins map[string]json.RawMessage `json:"enabledPlugins"`
	}
	if err := json.Unmarshal(raw, &file); err != nil {
		log.Printf("superpowers: parse %s: %v", path, err)
		return false, false
	}
	v, ok := file.EnabledPlugins[key]
	return ok && string(v) == "true", ok
}

// keyEnabledIn tells whether the settings a session in root sees enable key: local settings over
// the project's over the user's; no setting means disabled.
func keyEnabledIn(home, root, key string) bool {
	if root == "" {
		return false
	}
	for _, path := range []string{
		filepath.Join(root, ".claude", "settings.local.json"),
		filepath.Join(root, ".claude", "settings.json"),
		filepath.Join(home, ".claude", "settings.json"),
	} {
		if enabled, set := pluginSetting(path, key); set {
			return enabled
		}
	}
	return false
}

// superpowersEnabledIn tells whether a session in root loads one of the installs: an install that
// applies to root (user scope, or root's own project or local install) whose key is enabled there.
func superpowersEnabledIn(home, root string, installs []superpowersInstall) bool {
	for _, in := range installs {
		if in.Scope != "user" && filepath.Clean(in.ProjectPath) != filepath.Clean(root) {
			continue
		}
		if keyEnabledIn(home, root, superpowersPluginKey+in.Marketplace) {
			return true
		}
	}
	return false
}

// latestSuperpowers returns the latest release of Superpowers on GitHub, cached for six hours.
// A failed lookup gives "" and is not repeated for a minute.
func (s *Server) latestSuperpowers(ctx context.Context) (version, url string) {
	c := &s.superpowersCache
	c.mu.Lock()
	defer c.mu.Unlock()
	if time.Now().Before(c.until) {
		return c.version, c.url
	}
	version, url, err := s.fetchSuperpowersRelease(ctx)
	if err != nil {
		log.Printf("superpowers: latest release: %v", err)
		c.version, c.url, c.until = "", "", time.Now().Add(superpowersRetryAfter)
		return "", ""
	}
	c.version, c.url, c.until = version, url, time.Now().Add(superpowersCacheTTL)
	return version, url
}

func (s *Server) fetchSuperpowersRelease(ctx context.Context) (version, url string, err error) {
	target := s.superpowersReleaseURL
	if target == "" {
		target = superpowersReleaseURL
	}
	client := s.superpowersClient
	if client == nil {
		client = &http.Client{Timeout: 5 * time.Second}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return "", "", fmt.Errorf("build request: %w", err)
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	resp, err := client.Do(req)
	if err != nil {
		return "", "", fmt.Errorf("request %s: %w", target, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", "", fmt.Errorf("request %s: status %d", target, resp.StatusCode)
	}
	var release githubRelease
	if err := json.NewDecoder(io.LimitReader(resp.Body, 100*1024)).Decode(&release); err != nil {
		return "", "", fmt.Errorf("decode release: %w", err)
	}
	if release.TagName == "" {
		return "", "", errors.New("release has no tag_name")
	}
	return strings.TrimPrefix(release.TagName, "v"), release.HTMLURL, nil
}

// handleSuperpowers returns the installed Superpowers versions, the latest release and what the
// marketplaces offer.
func (s *Server) handleSuperpowers(w http.ResponseWriter, r *http.Request) {
	installs, err := readSuperpowersInstalls(s.userHome)
	if err != nil {
		jsonErr(w, http.StatusInternalServerError, "read installed Superpowers: "+err.Error())
		return
	}
	if installs == nil {
		installs = []superpowersInstall{}
	}
	latest, latestURL := s.latestSuperpowers(r.Context())

	st := superpowersStatus{
		Installed:    installs,
		Latest:       latest,
		LatestURL:    latestURL,
		Verified:     flow.VerifiedSuperpowers,
		Marketplaces: map[string]marketplaceInfo{},
		Updating:     s.superpowersUpdating.Load(),
	}
	highest := ""
	for i := range st.Installed {
		in := &st.Installed[i]
		if _, ok := st.Marketplaces[in.Marketplace]; !ok {
			v, sha := marketplaceSuperpowers(s.userHome, in.Marketplace)
			st.Marketplaces[in.Marketplace] = marketplaceInfo{Version: v, Sha: sha}
		}
		if highest == "" || semverGT(in.Version, highest) {
			highest = in.Version
		}
		m := st.Marketplaces[in.Marketplace]
		if semverGT(latest, in.Version) && (m.Version == "" || !semverGT(m.Version, in.Version)) {
			in.MarketplaceBehind = true
			in.MarketplaceOffers = m.Version
			switch {
			case in.MarketplaceOffers != "":
			case m.Sha != "" && m.Sha == in.GitCommitSha:
				in.MarketplaceOffers = in.Version
			case len(m.Sha) >= 7:
				in.MarketplaceOffers = "commit " + m.Sha[:7]
			}
		}
		if in.Scope == "user" {
			in.Enabled, _ = pluginSetting(filepath.Join(s.userHome, ".claude", "settings.json"), superpowersPluginKey+in.Marketplace)
		} else {
			in.Enabled = keyEnabledIn(s.userHome, in.ProjectPath, superpowersPluginKey+in.Marketplace)
		}
	}
	st.UpdateAvailable = semverGT(latest, highest)
	if s.cfg != nil {
		st.EnabledHere = superpowersEnabledIn(s.userHome, s.cfg.ProjectRoot, st.Installed)
	}
	json200(w, st)
}

// handleSuperpowersUpdate starts the Claude Code plugin update in the background and answers 202,
// or 409 while one is running.
func (s *Server) handleSuperpowersUpdate(w http.ResponseWriter, r *http.Request) {
	if !s.superpowersUpdating.CompareAndSwap(false, true) {
		jsonErr(w, http.StatusConflict, "Superpowers update already in progress")
		return
	}
	installs, err := readSuperpowersInstalls(s.userHome)
	if err != nil {
		s.superpowersUpdating.Store(false)
		jsonErr(w, http.StatusInternalServerError, "read installed Superpowers: "+err.Error())
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusAccepted)
	_ = json.NewEncoder(w).Encode(map[string]bool{"accepted": true})

	go s.runSuperpowersUpdate(installs)
}

// runSuperpowersUpdate refreshes each marketplace once, then updates each install, sending every
// output line and the end as superpowers_update events. A failing command does not stop the rest.
func (s *Server) runSuperpowersUpdate(installs []superpowersInstall) {
	var failures []string
	defer func() {
		done := map[string]any{"done": true}
		if len(failures) > 0 {
			done["error"] = strings.Join(failures, "; ")
		}
		// Release first: a client that reloads on done must not see the update still running.
		s.superpowersUpdating.Store(false)
		s.hub.BroadcastJSON("superpowers_update", done)
	}()
	say := func(msg string) { s.hub.BroadcastJSON("superpowers_update", map[string]any{"msg": msg}) }

	look := s.lookClaude
	if look == nil {
		look = defaultLookClaude
	}
	bin, err := look()
	if err != nil {
		failures = append(failures, fmt.Sprintf("find claude: %v", err))
		return
	}
	if len(installs) == 0 {
		say("Superpowers nie je nainštalovaný.")
		return
	}
	run := s.runCommand
	if run == nil {
		run = runClaudeCommand
	}
	step := func(args []string, dir string) {
		say("$ claude " + strings.Join(args, " "))
		if err := run(bin, args, dir, say); err != nil {
			failures = append(failures, fmt.Sprintf("claude %s: %v", strings.Join(args, " "), err))
		}
	}

	var runnable []superpowersInstall
	for _, in := range installs {
		switch {
		case in.Scope != "user" && in.Scope != "project" && in.Scope != "local":
			say(fmt.Sprintf("Preskakujem inštaláciu s neznámym rozsahom %q.", in.Scope))
			log.Printf("superpowers: skip install with scope %q", in.Scope)
		case !marketplaceNameRE.MatchString(in.Marketplace):
			say(fmt.Sprintf("Preskakujem marketplace s neplatným názvom %q.", in.Marketplace))
			log.Printf("superpowers: skip marketplace %q", in.Marketplace)
		default:
			runnable = append(runnable, in)
		}
	}

	seen := map[string]bool{}
	for _, in := range runnable {
		if !seen[in.Marketplace] {
			seen[in.Marketplace] = true
			step([]string{"plugin", "marketplace", "update", in.Marketplace}, "")
		}
	}
	for _, in := range runnable {
		if in.Scope != "user" && in.ProjectPath == "" {
			failures = append(failures, fmt.Sprintf("%s scope install of %s has no project path", in.Scope, in.Marketplace))
			say(fmt.Sprintf("Inštalácia (%s, %s) nemá cestu projektu, preskakujem.", in.Scope, in.Marketplace))
			continue
		}
		step([]string{"plugin", "update", superpowersPluginKey + in.Marketplace, "--scope", in.Scope, "--json"}, in.ProjectPath)
	}
}

// runClaudeCommand runs the claude binary and passes each line of its output to onLine.
func runClaudeCommand(name string, args []string, dir string, onLine func(string)) error {
	return runClaudeCommandLimited(superpowersCmdTimeout, superpowersWaitDelay, name, args, dir, onLine)
}

// runClaudeCommandLimited kills the command after timeout and gives up on output still held open by
// its descendants waitDelay later, so a hung update cannot keep the update lock forever.
func runClaudeCommandLimited(timeout, waitDelay time.Duration, name string, args []string, dir string, onLine func(string)) error {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.WaitDelay = waitDelay
	cmd.Dir = dir
	cmd.Env = claudeUpdateEnv(os.Environ())
	pr, pw := io.Pipe()
	cmd.Stdout, cmd.Stderr = pw, pw
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("start: %w", err)
	}
	scanned := make(chan struct{})
	go func() {
		defer close(scanned)
		sc := bufio.NewScanner(pr)
		sc.Buffer(make([]byte, 0, 64*1024), 1024*1024)
		for sc.Scan() {
			onLine(sc.Text())
		}
		_, _ = io.Copy(io.Discard, pr) // keep draining after an over-long line
	}()
	err := cmd.Wait()
	_ = pw.Close()
	<-scanned
	if err != nil {
		return fmt.Errorf("run: %w", err)
	}
	return nil
}

// claudeUpdateEnv drops the variables of a running Claude Code session; a nested claude refuses to
// run inside one.
func claudeUpdateEnv(env []string) []string {
	out := make([]string, 0, len(env))
	for _, kv := range env {
		name, _, _ := strings.Cut(kv, "=")
		if name == "CLAUDECODE" || strings.HasPrefix(name, "CLAUDE_CODE_") {
			continue
		}
		out = append(out, kv)
	}
	return out
}
