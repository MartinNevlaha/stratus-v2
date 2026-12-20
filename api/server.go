package api

import (
	"context"
	"fmt"
	"io/fs"
	"log"
	"net"
	"net/http"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/MartinNevlaha/stratus-v2/config"
	"github.com/MartinNevlaha/stratus-v2/db"
	"github.com/MartinNevlaha/stratus-v2/events"
	"github.com/MartinNevlaha/stratus-v2/flow"
	insightllm "github.com/MartinNevlaha/stratus-v2/internal/insight/llm"
	"github.com/MartinNevlaha/stratus-v2/internal/insight/onboarding"
	wiki_engine "github.com/MartinNevlaha/stratus-v2/internal/insight/wiki_engine"
	"github.com/MartinNevlaha/stratus-v2/internal/wikihost"
	"github.com/MartinNevlaha/stratus-v2/orchestration"
	"github.com/MartinNevlaha/stratus-v2/roles"
	"github.com/MartinNevlaha/stratus-v2/terminal"
	"github.com/MartinNevlaha/stratus-v2/vexor"
	"github.com/MartinNevlaha/stratus-v2/voice"
	"github.com/MartinNevlaha/stratus-v2/waits"
)

const emitEventTimeout = 5 * time.Second

type Server struct {
	// idleThrottle limits idle_prompt "waiting" broadcasts so a finished turn per prompt
	// does not toast every time; its zero value is ready to use.
	idleThrottle waitingThrottle

	db          *db.DB
	coordinator *orchestration.Coordinator
	vexor       *vexor.Client
	hub         *Hub
	flows       *flow.Tracker
	waits       *waits.Store // open questions and permission requests
	voice       *voice.Store // sentences the user spoke into the window
	// voicePollEvery is how often a session's transcript is read for answers to its spoken
	// sentences; 0 means voicePollInterval (a test seam).
	voicePollEvery time.Duration
	clientCount    func() int // dashboards connected; nil means hub.ClientCount (a test seam)
	// awaitCheck is how often a held await looks for a dashboard; 0 means awaitClientCheck (a test seam).
	awaitCheck  time.Duration
	terminal    *terminal.Manager
	terminals   terminalControl        // termMgr, or a fake in tests; nil without a manager
	terminalsMu sync.Mutex             // one terminal create at a time, so labels stay unique
	lookClaude  func() (string, error) // finds the claude binary for a lead terminal
	executable  func() (string, error) // the stratus binary a coordinator terminal runs
	projectRoot string
	suggestMu   sync.Mutex // serialises resolving a flow's suggestion with its CLAUDE.md write
	now         func() time.Time // the current time; nil means time.Now (a test seam)

	// rolesCatalog reads the model catalog; nil means asking claude. modelCatalog keeps a
	// successful answer for an hour and a failed one for a minute.
	rolesCatalog  func(ctx context.Context) ([]roles.Model, error)
	rolesMu       sync.Mutex
	rolesCached   []roles.Model
	rolesCachedAt time.Time
	rolesFailErr  string
	rolesFailedAt time.Time

	// roleLaunches are the newest allowed launches of role agents, oldest first.
	roleLaunchesMu sync.Mutex
	roleLaunches   []RoleLaunch

	// leadMu keeps followLead one at a time: it reads who leads a flow and then writes, and the
	// stop of an old session and the start of its successor may arrive together. Every caller in
	// api of Tracker.NoteLead and Tracker.HandOverLead holds it.
	leadMu sync.Mutex

	// freshing holds the flows whose lead is being cleared (handleFreshContext), so a second
	// request for one is refused. It is not leadMu: the hand-over takes that while the request waits.
	freshMu  sync.Mutex
	freshing map[string]bool
	// clearEnterDelay is the pause between typing /clear and pressing Enter, clearAdoptTimeout how
	// long the request waits for the new session to take the flow over; 0 means 150 ms and 10 s
	// (test seams).
	clearEnterDelay, clearAdoptTimeout time.Duration

	// reminded holds the sessions a stop reminder went out to and that have called no tool of
	// their main thread since; a stop of one passes (see handleNudge).
	remindedMu sync.Mutex
	reminded   map[string]bool

	// usageReads are, by session id, when each session's transcript was last read for its usage.
	usageReadsMu sync.Mutex
	usageReads   map[string]usageReadState

	// usageUnreadable holds the sessions whose transcript has assistant lines but yielded no
	// tokens at the last read; a read that yields tokens, or the session's end, removes one.
	usageUnreadableMu sync.Mutex
	usageUnreadable   map[string]bool

	sttEndpoint   string             // used only when cfg is nil; the STT proxy reads cfg.STT per request
	sttModel      string             // used only when cfg is nil
	sttStart      func() bool        // starts the shared STT container; nil disables recovery
	sttStartMu    sync.Mutex         // one recovery at a time
	modelInstall  func(model string) // installs a model in the shared local container; nil installs nothing
	staticFiles   fs.FS
	version       string
	syncedVersion string         // version when assets were last refreshed to disk
	skippedFiles  []string       // asset files skipped in last refresh (user-customized)
	wiki          *wikihost.Host // nil when wiki.enabled is false
	eventBus      events.EventBus
	llmClient     insightllm.Client // shared LLM client for wiki link suggestions
	cfg           *config.Config    // pointer so config updates are reflected
	vaultSync     *wiki_engine.VaultSync
	vaultSyncMu   sync.RWMutex // guards vaultSync (rebuilt when vault_path changes)

	indexSched *indexScheduler // runs the Vexor reindex at most once per interval

	updateMu  sync.Mutex
	rebuildMu sync.Mutex

	// runRefresh and reexec are test seams for restart; nil means the real
	// `<bin> refresh` run and syscall.Exec.
	runRefresh func(bin, dir string) ([]byte, error)
	reexec     func(bin string) error

	// Superpowers version and update. userHome is where ~/.claude lives; runCommand and the release
	// URL and client are test seams (nil/empty mean the real claude, GitHub and a 5 s client).
	userHome              string
	autoMemoryRootOnce    sync.Once // autoMemoryRootDir is the repo root the auto memory is keyed to
	autoMemoryRootDir     string
	openFile              func(path string) error // opens a file with the desktop's opener; nil means xdg-open or open
	superpowersCache      superpowersLatest
	superpowersUpdating   atomic.Bool
	superpowersReleaseURL string
	superpowersClient     *http.Client
	runCommand            func(name string, args []string, dir string, onLine func(string)) error

	onboardingMu       sync.Mutex
	onboardingProgress *onboarding.OnboardingProgress
	onboardingResult   *onboarding.OnboardingResult
}

// NewServer creates the HTTP server with all routes wired up.
func NewServer(
	database *db.DB,
	coord *orchestration.Coordinator,
	vexorClient *vexor.Client,
	hub *Hub,
	termMgr *terminal.Manager,
	projectRoot string,
	sttEndpoint string,
	sttModel string,
	staticFiles fs.FS,
	version string,
	syncedVersion string,
	skippedFiles []string,
	cfg *config.Config,
) *Server {
	s := &Server{
		db:            database,
		coordinator:   coord,
		vexor:         vexorClient,
		hub:           hub,
		terminal:      termMgr,
		projectRoot:   projectRoot,
		sttEndpoint:   sttEndpoint,
		sttModel:      sttModel,
		staticFiles:   staticFiles,
		version:       version,
		syncedVersion: syncedVersion,
		skippedFiles:  skippedFiles,
		cfg:           cfg,
		vaultSync:     newVaultSyncForConfig(cfg, database),
		lookClaude:    defaultLookClaude,
		executable:    os.Executable,
	}
	if home, err := os.UserHomeDir(); err == nil {
		s.userHome = home
	} else {
		log.Printf("superpowers: home directory: %v", err)
	}
	s.initFlows()
	s.initWaits()
	s.voice = voice.NewStore(time.Now)
	if termMgr != nil {
		s.terminals = termMgr
		// First the callback, then the cleanup: exits while no server ran are never reported.
		termMgr.OnExit(func(id string) { go s.onTerminalExit(id) })
		live := termMgr.List()
		ids := make([]string, len(live))
		for i, in := range live {
			ids[i] = in.ID
		}
		if _, err := database.DeleteSessionsNotInTerminals(ids); err != nil {
			log.Printf("terminals: drop sessions of gone terminals: %v", err)
		}
		s.forgetGoneCoordinators(live)
	}
	s.indexSched = newIndexScheduler(
		cfg.Vexor.IndexInterval(),
		func(context.Context) error { return s.vexor.Index(nil) },
		func(st VexorIndexStatus) { s.hub.BroadcastJSON("vexor_index", st) },
	)
	go s.indexSched.Run(context.Background())
	return s
}

// newVaultSyncForConfig returns a VaultSync instance when VaultPath is configured,
// or nil when it is not. It is a standalone helper so tests can call it directly.
func newVaultSyncForConfig(cfg *config.Config, database *db.DB) *wiki_engine.VaultSync {
	if cfg.Wiki.VaultPath == "" {
		return nil
	}
	store := wiki_engine.NewDBWikiStore(database)
	return wiki_engine.NewVaultSync(store, cfg.Wiki.VaultPath)
}

// getVaultSync returns the current VaultSync under a read lock.
// Safe to call concurrently with rebuildVaultSync.
func (s *Server) getVaultSync() *wiki_engine.VaultSync {
	s.vaultSyncMu.RLock()
	defer s.vaultSyncMu.RUnlock()
	return s.vaultSync
}

// GetVaultSync is the exported accessor for the current VaultSync. Returns nil
// when no vault path is configured.
func (s *Server) GetVaultSync() *wiki_engine.VaultSync {
	return s.getVaultSync()
}

// rebuildVaultSync replaces the VaultSync to match the current cfg.Wiki.VaultPath.
// Call this after mutating cfg.Wiki.VaultPath so subsequent /vault/sync requests
// pick up the new path without a server restart.
func (s *Server) rebuildVaultSync() {
	s.vaultSyncMu.Lock()
	defer s.vaultSyncMu.Unlock()
	s.vaultSync = newVaultSyncForConfig(s.cfg, s.db)
}

// SetWikiHost sets the wiki runtime behind the wiki query, ingest and cluster
// endpoints. Leave it unset when wiki.enabled is false.
func (s *Server) SetWikiHost(h *wikihost.Host) {
	s.wiki = h
}

// SetSTTStarter sets how a transcription that finds the STT endpoint down
// starts it again. start reports whether the container is starting or running;
// false (nothing to start) fails the transcription at once.
func (s *Server) SetSTTStarter(start func() bool) {
	s.sttStart = start
}

// SetModelInstaller sets how a model newly chosen in Settings for an endpoint that points at
// the shared local container is installed there; install must not block.
func (s *Server) SetModelInstaller(install func(model string)) {
	s.modelInstall = install
}

// SetLLMClient injects the shared LLM client used for wiki link suggestions.
// Idempotent; safe to call at startup.
func (s *Server) SetLLMClient(c insightllm.Client) {
	s.llmClient = c
}

// markDirty tells the index scheduler that files changed. The scheduler decides
// when to reindex; paths are not tracked because vexor reindexes the whole project.
func (s *Server) markDirty(_ []string) {
	if s.indexSched == nil || !s.vexor.Available() {
		return
	}
	s.indexSched.MarkDirty()
}

func (s *Server) emitEvent(eventType events.EventType, source string, payload map[string]any) {
	if s.eventBus == nil {
		return
	}
	evt := events.NewEvent(eventType, source, payload)
	ctx, cancel := context.WithTimeout(context.Background(), emitEventTimeout)
	defer cancel()
	s.eventBus.Publish(ctx, evt)
}

func (s *Server) SetEventBus(bus events.EventBus) {
	s.eventBus = bus
	if bus != nil {
		bus.Subscribe(newPrefetcher(s).handleEvent)
	}
}

// Handler builds and returns the HTTP handler.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()

	// Health
	mux.HandleFunc("GET /api/health", s.handleHealth)
	mux.HandleFunc("GET /api/stats", s.handleStats)
	mux.HandleFunc("GET /api/dashboard/state", s.handleDashboardState)

	// Memory / events
	mux.HandleFunc("POST /api/events", s.handleSaveEvent)
	mux.HandleFunc("GET /api/events/search", s.handleSearchEvents)
	mux.HandleFunc("GET /api/events/{id}/timeline", s.handleTimeline)
	mux.HandleFunc("POST /api/events/batch", s.handleBatchEvents)

	// Sessions
	mux.HandleFunc("POST /api/sessions", s.handleCreateSession)
	mux.HandleFunc("GET /api/sessions", s.handleListSessions)

	// Comms: cross-runtime agent messaging
	mux.HandleFunc("POST /api/peers", s.handleRegisterPeer)
	mux.HandleFunc("GET /api/peers", s.handleListPeers)
	mux.HandleFunc("PATCH /api/peers/{key}", s.handleRenamePeer)
	mux.HandleFunc("POST /api/peers/{key}/end", s.handleEndPeer)
	mux.HandleFunc("POST /api/peers/{key}/inbox/claim", s.handleClaimInbox)
	mux.HandleFunc("POST /api/peers/{key}/inbox/wait", s.handleWaitInbox)
	mux.HandleFunc("POST /api/messages", s.handleSendMessage)
	mux.HandleFunc("GET /api/messages", s.handleListMessages)

	// Retrieval
	mux.HandleFunc("GET /api/retrieve", s.handleRetrieve)
	mux.HandleFunc("GET /api/retrieve/status", s.handleRetrieveStatus)
	mux.HandleFunc("POST /api/retrieve/index", s.handleReIndex)
	mux.HandleFunc("POST /api/retrieve/dirty", s.handleMarkDirty)
	mux.HandleFunc("POST /api/retrieve/vexor-index", s.handleVexorIndexNow)

	// Orchestration
	mux.HandleFunc("GET /api/past", s.handleListPast)
	mux.HandleFunc("GET /api/workflows", s.handleListWorkflows)
	mux.HandleFunc("POST /api/workflows", s.handleStartWorkflow)
	mux.HandleFunc("GET /api/workflows/{id}", s.handleGetWorkflow)
	mux.HandleFunc("PUT /api/workflows/{id}/phase", s.handleTransitionPhase)
	mux.HandleFunc("POST /api/workflows/{id}/abort", s.handleAbortWorkflow)
	mux.HandleFunc("POST /api/workflows/{id}/delegate", s.handleRecordDelegation)
	mux.HandleFunc("POST /api/workflows/{id}/tasks", s.handleSetTasks)
	mux.HandleFunc("POST /api/workflows/{id}/tasks/{index}/start", s.handleStartTask)
	mux.HandleFunc("POST /api/workflows/{id}/tasks/{index}/complete", s.handleCompleteTask)
	mux.HandleFunc("DELETE /api/workflows/{id}", s.handleDeleteWorkflow)
	mux.HandleFunc("PATCH /api/workflows/{id}/session", s.handleSetWorkflowSession)
	mux.HandleFunc("PUT /api/workflows/{id}/plan", s.handleSetPlanContent)
	mux.HandleFunc("PUT /api/workflows/{id}/design", s.handleSetDesignContent)
	mux.HandleFunc("GET /api/workflows/{id}/dispatch", s.handleDispatch)
	mux.HandleFunc("GET /api/workflows/{id}/brief", s.handleBrief)
	mux.HandleFunc("GET /api/workflows/{id}/summary", s.handleGetSummary)
	mux.HandleFunc("GET /api/workflows/{id}/summary.md", s.handleGetSummaryMD)
	mux.HandleFunc("PUT /api/workflows/{id}/summary", s.handleUpdateSummary)
	mux.HandleFunc("GET /api/workflows/{id}/agents", s.handleListWorkflowAgents)
	mux.HandleFunc("GET /api/workflows/{id}/logs", s.handleListWorkflowLogs)
	mux.HandleFunc("GET /api/workflows/{id}/agents/{agent}/transcript", s.handleAgentTranscript)
	mux.HandleFunc("POST /api/workflows/{id}/tasks/{index}/reset", s.handleResetTask)
	mux.HandleFunc("POST /api/workflows/{id}/tasks/{index}/skip", s.handleSkipTask)
	mux.HandleFunc("GET /api/workflow-agents", s.handleListAllAgents)
	mux.HandleFunc("GET /api/workflows/{id}/denials", s.handleWorkflowDenials)
	mux.HandleFunc("GET /api/workflows/{id}/run-summary", s.handleRunSummary)
	mux.HandleFunc("GET /api/workflows/{id}/comparison", s.handleRunComparison)
	mux.HandleFunc("GET /api/workflow-agents/attention", s.handleAttention)
	mux.HandleFunc("POST /api/workflow-agents/events", s.handleWorkflowAgentEvent)
	mux.HandleFunc("POST /api/claude-sessions/events", s.handleSessionEvent)
	mux.HandleFunc("POST /api/claude-sessions/meter", s.handleSessionMeter)
	mux.HandleFunc("GET /api/claude-sessions", s.handleListClaudeSessions)
	s.registerSessionCheckRoutes(mux)
	s.registerUsageRoutes(mux)
	mux.HandleFunc("GET /api/usage/tools", s.handleToolUsage)
	mux.HandleFunc("PUT /api/workflow-agents/{id}/status", s.handleSetWorkflowAgentStatus)

	// Flows
	s.registerFlowRoutes(mux)
	s.registerRolesRoutes(mux)
	s.registerRoleBlocksRoutes(mux)
	s.registerRolesCheckRoutes(mux)

	// Waits: open questions and permission requests
	s.registerWaitsRoutes(mux)

	// System
	mux.HandleFunc("GET /api/system/version", s.handleVersion)
	mux.HandleFunc("POST /api/system/update", s.handleUpdate)
	mux.HandleFunc("POST /api/system/restart", s.handleRestart)

	// Superpowers
	mux.HandleFunc("GET /api/superpowers", s.handleSuperpowers)
	mux.HandleFunc("POST /api/superpowers/update", s.handleSuperpowersUpdate)

	// Auto memory of Claude Code
	mux.HandleFunc("GET /api/memory/auto", s.handleAutoMemory)
	mux.HandleFunc("POST /api/memory/auto/open", s.handleAutoMemoryOpen)

	// STT
	mux.HandleFunc("POST /api/stt/transcribe", s.handleSTTTranscribe)
	mux.HandleFunc("GET /api/stt/status", s.handleSTTStatus)
	mux.HandleFunc("POST /api/voice/speech", s.handleVoiceSpeech)
	mux.HandleFunc("POST /api/voice/sentences", s.handleVoiceSentence)
	mux.HandleFunc("POST /api/voice/prompt", s.handleVoicePrompt)

	// Agents
	mux.HandleFunc("GET /api/agents", s.handleListAgents)
	mux.HandleFunc("GET /api/agents/{name}", s.handleGetAgent)
	mux.HandleFunc("POST /api/agents", s.handleCreateAgent)
	mux.HandleFunc("PUT /api/agents/{name}", s.handleUpdateAgent)
	mux.HandleFunc("DELETE /api/agents/{name}", s.handleDeleteAgent)
	mux.HandleFunc("PUT /api/agents/{name}/skills", s.handleAssignSkills)

	// Skills
	mux.HandleFunc("GET /api/skills", s.handleListSkills)
	mux.HandleFunc("GET /api/skills/{name}", s.handleGetSkill)
	mux.HandleFunc("POST /api/skills", s.handleCreateSkill)
	mux.HandleFunc("PUT /api/skills/{name}", s.handleUpdateSkill)
	mux.HandleFunc("DELETE /api/skills/{name}", s.handleDeleteSkill)

	// Rules
	mux.HandleFunc("GET /api/rules", s.handleListRules)
	mux.HandleFunc("GET /api/rules/{name}", s.handleGetRule)
	mux.HandleFunc("POST /api/rules", s.handleCreateRule)
	mux.HandleFunc("PUT /api/rules/{name}", s.handleUpdateRule)
	mux.HandleFunc("DELETE /api/rules/{name}", s.handleDeleteRule)

	// Metrics
	mux.HandleFunc("POST /api/metrics/aggregate", s.handleMetricsAggregate)
	mux.HandleFunc("GET /api/metrics/summary", s.handleMetricsSummary)
	mux.HandleFunc("GET /api/metrics/workflows", s.handleMetricsWorkflows)
	mux.HandleFunc("GET /api/metrics/daily", s.handleMetricsDaily)
	mux.HandleFunc("GET /api/metrics/agents", s.handleMetricsAgents)
	mux.HandleFunc("GET /api/metrics/projects", s.handleMetricsProjects)

	// Wiki
	mux.HandleFunc("POST /api/wiki/pages", s.handleCreateWikiPageFromWorkflow)
	mux.HandleFunc("GET /api/wiki/pages", s.handleListWikiPages)
	mux.HandleFunc("GET /api/wiki/pages/{id}", s.handleGetWikiPage)
	mux.HandleFunc("DELETE /api/wiki/pages/{id}", s.handleDeleteWikiPage)
	mux.HandleFunc("GET /api/wiki/search", s.handleSearchWikiPages)
	mux.HandleFunc("POST /api/wiki/query", s.handleWikiQuery)
	mux.HandleFunc("GET /api/wiki/graph", s.handleGetWikiGraph)
	mux.HandleFunc("POST /api/wiki/links/rebuild", s.handleRebuildWikiLinks)
	mux.HandleFunc("POST /api/wiki/links", s.handleCreateWikiLink)
	mux.HandleFunc("DELETE /api/wiki/links/{id}", s.handleDeleteWikiLink)
	mux.HandleFunc("POST /api/wiki/vault/sync", s.handleVaultSync)
	mux.HandleFunc("POST /api/wiki/vault/pull", s.handleVaultPull)
	mux.HandleFunc("GET /api/wiki/vault/status", s.handleVaultStatus)
	mux.HandleFunc("POST /api/wiki/cluster/run", s.handleClusterRun)
	mux.HandleFunc("POST /api/ingest", s.handleIngest)
	mux.HandleFunc("GET /api/wiki/config", s.handleGetWikiConfig)
	mux.HandleFunc("PUT /api/wiki/config", s.handleUpdateWikiConfig)

	// Onboarding
	mux.HandleFunc("POST /api/onboard", s.handleOnboard)
	mux.HandleFunc("GET /api/onboard/status", s.handleOnboardStatus)

	// Global config
	mux.HandleFunc("GET /api/config/language", s.handleGetLanguage)
	mux.HandleFunc("PUT /api/config/language", s.handlePutLanguage)
	mux.HandleFunc("GET /api/config/questions", s.handleGetQuestionsConfig)
	mux.HandleFunc("PUT /api/config/questions", s.handlePutQuestionsConfig)
	mux.HandleFunc("GET /api/config/worktree", s.handleGetWorktreeConfig)
	mux.HandleFunc("PUT /api/config/worktree", s.handlePutWorktreeConfig)
	mux.HandleFunc("GET /api/config/verify", s.handleGetVerifyConfig)
	mux.HandleFunc("PUT /api/config/verify", s.handlePutVerifyConfig)
	mux.HandleFunc("GET /api/config/cost", s.handleGetCostConfig)
	mux.HandleFunc("PUT /api/config/cost", s.handlePutCostConfig)
	mux.HandleFunc("GET /api/config/voice", s.handleGetVoiceConfig)
	mux.HandleFunc("PUT /api/config/voice", s.handlePutVoiceConfig)

	// LLM config, status, usage, and connectivity test
	mux.HandleFunc("GET /api/llm/config", s.handleGetLLMConfig)
	mux.HandleFunc("PUT /api/llm/config", s.handleUpdateLLMConfig)
	mux.HandleFunc("GET /api/llm/status", s.handleGetLLMStatus)
	mux.HandleFunc("GET /api/llm/usage", s.handleGetLLMUsage)
	mux.HandleFunc("POST /api/llm/test", s.handleTestLLM)

	// Terminal
	mux.HandleFunc("POST /api/terminal/upload", s.terminalUploadHandler("file"))
	mux.HandleFunc("POST /api/terminal/upload-image", s.terminalUploadHandler("image"))
	mux.HandleFunc("GET /api/terminals", s.handleListTerminals)
	mux.HandleFunc("POST /api/terminals", s.handleCreateTerminal)
	mux.HandleFunc("GET /api/terminals/preflight", s.handleTerminalPreflight)
	mux.HandleFunc("DELETE /api/terminals/{id}", s.handleDeleteTerminal)

	// WebSocket
	mux.HandleFunc("/api/ws", s.hub.ServeWS)
	mux.HandleFunc("/api/terminal/ws", s.terminal.ServeWS)

	// Static files (embedded Svelte SPA) with SPA fallback to index.html
	mux.Handle("/", s.spaHandler())

	return corsMiddleware(mux)
}

// ListenAndServe starts the HTTP server on loopback.
func (s *Server) ListenAndServe(port int) error {
	addr := fmt.Sprintf("127.0.0.1:%d", port)
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return err
	}
	return s.Serve(ln)
}

// Serve starts the HTTP server on an existing listener.
func (s *Server) Serve(ln net.Listener) error {
	return http.Serve(ln, localOnly(s.Handler()))
}

// spaHandler serves the embedded Svelte frontend. For any path that doesn't
// correspond to a real file (e.g. /memory, /retrieval), it falls back to
// index.html so the client-side router can take over. A path under /api/ that no
// route matched is not a page: it answers 404 JSON, so a removed or mistyped
// endpoint is never mistaken for the dashboard.
func (s *Server) spaHandler() http.Handler {
	fileServer := http.FileServer(http.FS(s.staticFiles))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/api/") {
			jsonErr(w, http.StatusNotFound, "not found")
			return
		}
		if s.cfg != nil && s.cfg.DevMode {
			http.Error(w, "dev mode: frontend served by vite on :5173", http.StatusNotFound)
			return
		}
		// Strip leading slash for fs.Stat
		path := strings.TrimPrefix(r.URL.Path, "/")
		if path == "" {
			path = "index.html"
		}
		if _, err := fs.Stat(s.staticFiles, path); err != nil {
			// File not found — serve index.html for SPA routing
			r2 := r.Clone(r.Context())
			r2.URL.Path = "/"
			fileServer.ServeHTTP(w, r2)
			return
		}
		fileServer.ServeHTTP(w, r)
	})
}

func corsMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Access-Control-Allow-Origin", "*")
		w.Header().Set("Access-Control-Allow-Methods", "GET, POST, PUT, DELETE, OPTIONS")
		w.Header().Set("Access-Control-Allow-Headers", "Content-Type, Authorization")
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		next.ServeHTTP(w, r)
	})
}
