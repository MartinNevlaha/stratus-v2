// Package shell serves the window's own page and its API on a loopback port.
// The page shows each project's dashboard in an iframe and talks to this
// server for everything that is not a dashboard's business: which projects
// exist, starting their servers, the folder dialog and the clipboard.
package shell

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"net"
	"net/http"
	"sync"
	"time"

	"github.com/MartinNevlaha/stratus-v2/cmd/stratus-app/internal/projects"
	"github.com/MartinNevlaha/stratus-v2/cmd/stratus-app/internal/servers"
	"github.com/MartinNevlaha/stratus-v2/cmd/stratus-app/internal/watch"
)

const (
	tokenHeader      = "X-Stratus-App-Token"
	defaultKeepalive = 25 * time.Second
	clientBuffer     = 16 // frames queued per SSE client before it is dropped

	maxBody          = 64 << 10
	maxClipboardBody = 4 << 20

	indexMissingText = "Rozhranie appky nie je zostavené: spusti make install-app."
	notStratusText   = "V priečinku nie je Stratus (chýba .stratus.json). Spusti v ňom stratus init."
	restartOldText   = "Server beží na príliš starej verzii na reštart z appky. Reštartuj ho tlačidlom Aktualizovať v Nastaveniach jeho dashboardu."
)

// ServerControl starts and restarts the project servers (servers.Manager).
type ServerControl interface {
	Ensure(ctx context.Context, root string) (int, error)
	Restart(ctx context.Context, root, want string) error
}

// StateSource is the watcher: the last snapshot, and the two flags the
// handlers set on it.
type StateSource interface {
	Snapshot() []watch.ProjectState
	SetStarting(root string, on bool)
	SetError(root, msg string)
}

// Options configures a Server. The funcs are always set by the app; a test
// sets the ones it uses.
type Options struct {
	Token          string
	Assets         fs.FS // app.html, assets/, logo.png
	Projects       *projects.Registry
	Servers        ServerControl
	State          StateSource
	DataDir        string
	Installed      func() string // installed stratus version, "" unknown
	StratusMissing bool
	PickFolder     func() (string, error) // "" when cancelled
	OpenFolder     func(root string) error
	ReadClipboard  func() (string, bool)
	WriteClipboard func(string) bool

	keepalive time.Duration // SSE comment interval; 0 means 25 s
}

// Server is the shell HTTP server.
type Server struct {
	opts Options

	// pubMu serializes every broadcast of the state and guards last. Lock
	// order: the Watcher's publication lock, then pubMu, then the registry
	// and mu. Never call State (Snapshot, SetStarting, SetError) under pubMu.
	pubMu sync.Mutex
	last  []watch.ProjectState // the states of the last Publish

	mu      sync.Mutex // guards clients; never held across a call out of the package
	clients map[*client]struct{}
}

type client struct{ ch chan []byte }

// New returns a Server for o.
func New(o Options) *Server {
	if o.keepalive <= 0 {
		o.keepalive = defaultKeepalive
	}
	return &Server{opts: o, clients: make(map[*client]struct{})}
}

// Listen opens the shell's listener on a free loopback port.
func Listen() (net.Listener, error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, fmt.Errorf("listen for the shell server: %w", err)
	}
	return ln, nil
}

// NewToken returns a random per-run token: 32 random bytes, hex.
func NewToken() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", fmt.Errorf("generate the shell token: %w", err)
	}
	return hex.EncodeToString(b), nil
}

// Handler returns the page, its static files and the guarded API.
func (s *Server) Handler() http.Handler {
	api := http.NewServeMux()
	api.HandleFunc("GET /api/state", s.handleState)
	api.HandleFunc("GET /api/events", s.handleEvents)
	api.HandleFunc("GET /api/known", s.handleKnown)
	api.HandleFunc("POST /api/projects", s.handleAddProject)
	api.HandleFunc("DELETE /api/projects", s.handleRemoveProject)
	api.HandleFunc("POST /api/projects/open", s.handleOpenProject)
	api.HandleFunc("POST /api/projects/folder", s.handleOpenFolder)
	api.HandleFunc("POST /api/pick-folder", s.handlePickFolder)
	api.HandleFunc("POST /api/servers/restart", s.handleRestart)
	api.HandleFunc("GET /api/clipboard", s.handleReadClipboard)
	api.HandleFunc("POST /api/clipboard", s.handleWriteClipboard)
	guarded := s.guard(api)

	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", s.handleIndex)
	mux.HandleFunc("GET /assets/", s.handleStatic)
	mux.HandleFunc("GET /logo.png", s.handleStatic)
	mux.Handle("/api", guarded)
	mux.Handle("/api/", guarded)
	return mux
}

// guard lets a request through only when its Host names this listener's own
// port on a loopback name (so a rebound DNS name cannot reach the API) and it
// carries the token: in the header, or, for the event stream only, in ?t=
// (EventSource cannot set headers).
func (s *Server) guard(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !s.authorized(r) {
			writeError(w, http.StatusForbidden, "forbidden")
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) authorized(r *http.Request) bool {
	if s.opts.Token == "" {
		return false
	}
	local, ok := r.Context().Value(http.LocalAddrContextKey).(net.Addr)
	if !ok {
		return false
	}
	_, port, err := net.SplitHostPort(local.String())
	if err != nil {
		return false
	}
	if r.Host != "127.0.0.1:"+port && r.Host != "localhost:"+port {
		return false
	}
	got := r.Header.Get(tokenHeader)
	if got == "" && r.Method == http.MethodGet && r.URL.Path == "/api/events" {
		got = r.URL.Query().Get("t")
	}
	return subtle.ConstantTimeCompare([]byte(got), []byte(s.opts.Token)) == 1
}

// --- page and static files ---

func (s *Server) handleIndex(w http.ResponseWriter, r *http.Request) {
	page, err := fs.ReadFile(s.opts.Assets, "app.html")
	if err != nil {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.WriteHeader(http.StatusServiceUnavailable)
		_, _ = w.Write([]byte(indexMissingText))
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = w.Write(page)
}

// handleStatic serves a file of the assets, never a directory listing.
func (s *Server) handleStatic(w http.ResponseWriter, r *http.Request) {
	name := r.URL.Path[1:] // the mux only sends rooted paths
	if !fs.ValidPath(name) {
		http.NotFound(w, r)
		return
	}
	fi, err := fs.Stat(s.opts.Assets, name)
	if err != nil || fi.IsDir() {
		http.NotFound(w, r)
		return
	}
	http.ServeFileFS(w, r, s.opts.Assets, name)
}

// --- state ---

type projectState struct {
	watch.ProjectState
	Outdated bool `json:"outdated"`
}

type stateBody struct {
	InstalledVersion string         `json:"installed_version"`
	LastOpen         string         `json:"last_open"`
	StratusMissing   bool           `json:"stratus_missing"`
	Projects         []projectState `json:"projects"`
}

// state builds what the page shows: the registered projects in registry
// order, each with its snapshot (or just stopped).
func (s *Server) state(states []watch.ProjectState) stateBody {
	byRoot := make(map[string]watch.ProjectState, len(states))
	for _, st := range states {
		if _, dup := byRoot[st.Root]; !dup {
			byRoot[st.Root] = st
		}
	}
	installed := s.opts.Installed()
	list := s.opts.Projects.List()
	body := stateBody{
		InstalledVersion: installed,
		LastOpen:         s.opts.Projects.LastOpen(),
		StratusMissing:   s.opts.StratusMissing,
		Projects:         make([]projectState, 0, len(list)),
	}
	for _, p := range list {
		st, ok := byRoot[p.Root]
		if !ok {
			st = watch.ProjectState{Root: p.Root, Name: p.Name}
		}
		if st.Sessions == nil {
			st.Sessions = []watch.Session{}
		}
		body.Projects = append(body.Projects, projectState{
			ProjectState: st,
			Outdated:     st.Running && servers.NewerVersion(installed, st.Version),
		})
	}
	return body
}

func (s *Server) handleState(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.state(s.opts.State.Snapshot()))
}

// --- events ---

// Publish sends the state to every connected page and remembers the states
// for Republish.
func (s *Server) Publish(states []watch.ProjectState) {
	s.pubMu.Lock()
	defer s.pubMu.Unlock()
	s.last = states
	s.broadcast("state", s.state(states))
}

// Republish sends the states of the last Publish again, built with the
// current registry, last open project and installed version; before any
// Publish the registered projects appear as stopped. The handlers call it
// after the registry changed, and the app calls it when the installed version
// changes. It serializes with Publish, so a page never ends on an older
// snapshot than the newest one published. Installed runs under the publish
// lock: it must be cheap and must not call the Watcher or the Server.
func (s *Server) Republish() {
	s.pubMu.Lock()
	defer s.pubMu.Unlock()
	s.broadcast("state", s.state(s.last))
}

// Focus asks every connected page to show a project's terminal.
func (s *Server) Focus(root, terminalID string) {
	s.broadcast("focus", struct {
		Root       string `json:"root"`
		TerminalID string `json:"terminal_id"`
	}{root, terminalID})
}

func eventFrame(name string, v any) ([]byte, error) {
	data, err := json.Marshal(v)
	if err != nil {
		return nil, fmt.Errorf("encode the %s event: %w", name, err)
	}
	return []byte("event: " + name + "\ndata: " + string(data) + "\n\n"), nil
}

// broadcast never blocks: a client whose buffer is full is dropped and its
// EventSource reconnects and gets the current state.
func (s *Server) broadcast(name string, v any) {
	frame, err := eventFrame(name, v)
	if err != nil {
		log.Printf("shell: %v", err)
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for c := range s.clients {
		select {
		case c.ch <- frame:
		default:
			delete(s.clients, c)
			close(c.ch)
		}
	}
}

func (s *Server) addClient() *client {
	c := &client{ch: make(chan []byte, clientBuffer)}
	s.mu.Lock()
	s.clients[c] = struct{}{}
	s.mu.Unlock()
	return c
}

func (s *Server) removeClient(c *client) {
	s.mu.Lock()
	delete(s.clients, c)
	s.mu.Unlock()
}

func (s *Server) clientCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.clients)
}

func (s *Server) handleEvents(w http.ResponseWriter, r *http.Request) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		writeError(w, http.StatusInternalServerError, "streaming is not supported")
		return
	}
	// Register first, so that an event raised after the initial state was
	// read still reaches this client.
	c := s.addClient()
	defer s.removeClient(c)

	initial, err := eventFrame("state", s.state(s.opts.State.Snapshot()))
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.WriteHeader(http.StatusOK)
	if _, err := w.Write(initial); err != nil {
		return
	}
	flusher.Flush()

	tick := time.NewTicker(s.opts.keepalive)
	defer tick.Stop()
	for {
		var frame []byte
		select {
		case <-r.Context().Done():
			return
		case f, open := <-c.ch:
			if !open {
				return
			}
			frame = f
		case <-tick.C:
			frame = []byte(": keepalive\n\n")
		}
		if _, err := w.Write(frame); err != nil {
			return
		}
		flusher.Flush()
	}
}

// --- projects ---

type rootRequest struct {
	Root string `json:"root"`
}

func (s *Server) handleKnown(w http.ResponseWriter, r *http.Request) {
	list := s.opts.Projects.List()
	registered := make([]string, 0, len(list))
	for _, p := range list {
		registered = append(registered, p.Root)
	}
	known, err := projects.Known(s.opts.DataDir, registered)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if known == nil {
		known = []projects.Project{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"projects": known})
}

func (s *Server) handleAddProject(w http.ResponseWriter, r *http.Request) {
	var req rootRequest
	if !readJSON(w, r, maxBody, &req) {
		return
	}
	if req.Root == "" {
		writeError(w, http.StatusBadRequest, "root is required")
		return
	}
	p, err := s.opts.Projects.Add(req.Root)
	if errors.Is(err, projects.ErrNotStratusProject) {
		writeError(w, http.StatusBadRequest, notStratusText)
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.Republish()
	writeJSON(w, http.StatusCreated, p)
}

func (s *Server) handleRemoveProject(w http.ResponseWriter, r *http.Request) {
	root := r.URL.Query().Get("root")
	if root == "" {
		writeError(w, http.StatusBadRequest, "root is required")
		return
	}
	if err := s.opts.Projects.Remove(root); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.Republish()
	w.WriteHeader(http.StatusNoContent)
}

// registeredRoot reads {"root"} and answers the error itself unless the root
// is registered. Only the registry's own normalized roots may reach the
// server Manager, which keys its start lock and port cache by the string.
func (s *Server) registeredRoot(w http.ResponseWriter, r *http.Request) (string, bool) {
	var req rootRequest
	if !readJSON(w, r, maxBody, &req) {
		return "", false
	}
	if req.Root == "" {
		writeError(w, http.StatusBadRequest, "root is required")
		return "", false
	}
	if !s.opts.Projects.Has(req.Root) {
		writeError(w, http.StatusNotFound, "project is not registered")
		return "", false
	}
	return req.Root, true
}

func (s *Server) handleOpenProject(w http.ResponseWriter, r *http.Request) {
	root, ok := s.registeredRoot(w, r)
	if !ok {
		return
	}
	if err := s.opts.Projects.SetLastOpen(root); err != nil {
		log.Printf("shell: remember the open project %s: %v", root, err)
	}
	s.opts.State.SetStarting(root, true)
	port, err := s.opts.Servers.Ensure(r.Context(), root)
	s.opts.State.SetStarting(root, false)
	if err != nil {
		s.opts.State.SetError(root, err.Error())
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	s.opts.State.SetError(root, "")
	writeJSON(w, http.StatusOK, map[string]any{
		"port": port,
		"url":  fmt.Sprintf("http://127.0.0.1:%d/", port),
	})
}

// handleOpenFolder shows the project's folder in the file manager. It leaves
// the project's server and the last open project alone.
func (s *Server) handleOpenFolder(w http.ResponseWriter, r *http.Request) {
	root, ok := s.registeredRoot(w, r)
	if !ok {
		return
	}
	if err := s.opts.OpenFolder(root); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleRestart(w http.ResponseWriter, r *http.Request) {
	root, ok := s.registeredRoot(w, r)
	if !ok {
		return
	}
	err := s.opts.Servers.Restart(r.Context(), root, s.opts.Installed())
	switch {
	case errors.Is(err, servers.ErrRestartUnsupported):
		writeError(w, http.StatusConflict, restartOldText)
	case err != nil:
		writeError(w, http.StatusBadGateway, err.Error())
	default:
		w.WriteHeader(http.StatusNoContent)
	}
}

func (s *Server) handlePickFolder(w http.ResponseWriter, r *http.Request) {
	root, err := s.opts.PickFolder()
	switch {
	case err != nil:
		writeError(w, http.StatusInternalServerError, err.Error())
	case root == "":
		w.WriteHeader(http.StatusNoContent)
	default:
		writeJSON(w, http.StatusOK, rootRequest{Root: root})
	}
}

// --- clipboard ---

func (s *Server) handleReadClipboard(w http.ResponseWriter, r *http.Request) {
	text, ok := s.opts.ReadClipboard()
	if !ok {
		writeError(w, http.StatusServiceUnavailable, "clipboard unavailable")
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"text": text})
}

func (s *Server) handleWriteClipboard(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Text string `json:"text"`
	}
	if !readJSON(w, r, maxClipboardBody, &req) {
		return
	}
	if !s.opts.WriteClipboard(req.Text) {
		writeError(w, http.StatusServiceUnavailable, "clipboard unavailable")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// --- helpers ---

// readJSON decodes the body (at most limit bytes) into v, answering 400 itself
// when it cannot.
func readJSON(w http.ResponseWriter, r *http.Request, limit int64, v any) bool {
	r.Body = http.MaxBytesReader(w, r.Body, limit)
	if err := json.NewDecoder(r.Body).Decode(v); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return false
	}
	return true
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(v); err != nil {
		log.Printf("shell: write the response: %v", err)
	}
}

func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}
