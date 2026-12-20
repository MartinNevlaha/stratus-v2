package wikihost

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/MartinNevlaha/stratus-v2/config"
	"github.com/MartinNevlaha/stratus-v2/db"
	"github.com/MartinNevlaha/stratus-v2/internal/insight/ingest"
	"github.com/MartinNevlaha/stratus-v2/internal/insight/llm"
)

// fakeClient is an llm.Client that records requests and returns a fixed answer.
type fakeClient struct {
	mu       sync.Mutex
	answer   string
	requests []llm.CompletionRequest
}

func (f *fakeClient) Complete(_ context.Context, req llm.CompletionRequest) (*llm.CompletionResponse, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.requests = append(f.requests, req)
	return &llm.CompletionResponse{Content: f.answer, InputTokens: 3, OutputTokens: 4}, nil
}
func (f *fakeClient) Provider() string { return "fake" }
func (f *fakeClient) Model() string    { return "fake-model" }

func setupTestDB(t *testing.T) *db.DB {
	t.Helper()
	database, err := db.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("open test database: %v", err)
	}
	t.Cleanup(func() { database.Close() })
	return database
}

func testWikiCfg() config.WikiConfig {
	return config.WikiConfig{Enabled: true, MaxPagesPerIngest: 10, StalenessThreshold: 0.5}
}

func stopWithin(t *testing.T, h *Host, d time.Duration) {
	t.Helper()
	done := make(chan struct{})
	go func() {
		h.Stop()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(d):
		t.Fatal("Stop did not return: a goroutine started by Start is still running")
	}
}

func TestHost_WithoutLLM_ReturnsErrNoLLM(t *testing.T) {
	h := New(setupTestDB(t), testWikiCfg(), nil, t.TempDir(), 0)
	ctx := context.Background()

	if _, err := h.SynthesizeWikiAnswer(ctx, "q", 5, false); !errors.Is(err, ErrNoLLM) {
		t.Errorf("SynthesizeWikiAnswer error = %v, want ErrNoLLM", err)
	}
	if _, err := h.Ingest(ctx, "notes.md", ingest.Options{}); !errors.Is(err, ErrNoLLM) {
		t.Errorf("Ingest error = %v, want ErrNoLLM", err)
	}
	if _, err := h.RunClusterSynthesis(ctx); !errors.Is(err, ErrNoLLM) {
		t.Errorf("RunClusterSynthesis error = %v, want ErrNoLLM", err)
	}
}

func TestHost_SynthesizeWikiAnswer_UsesWikiPages(t *testing.T) {
	database := setupTestDB(t)
	page := &db.WikiPage{
		PageType: "concept", Title: "Quokka habitat", Status: "published",
		Content: "## Habitat\nThe quokka lives on Rottnest Island.",
	}
	if err := database.SaveWikiPage(page); err != nil {
		t.Fatalf("SaveWikiPage: %v", err)
	}
	client := &fakeClient{answer: "Rottnest Island [concept:" + page.ID + "]"}
	h := New(database, testWikiCfg(), client, t.TempDir(), 0)

	res, err := h.SynthesizeWikiAnswer(context.Background(), "quokka", 5, false)
	if err != nil {
		t.Fatalf("SynthesizeWikiAnswer: %v", err)
	}
	if res.Answer != client.answer {
		t.Errorf("answer = %q, want %q", res.Answer, client.answer)
	}
	if len(res.Citations) != 1 || res.Citations[0].SourceID != page.ID {
		t.Errorf("citations = %+v, want one citing %s", res.Citations, page.ID)
	}
	if len(client.requests) != 1 {
		t.Fatalf("LLM requests = %d, want 1", len(client.requests))
	}
	if got := client.requests[0].Messages[0].Content; !strings.Contains(got, "Rottnest Island") {
		t.Errorf("prompt does not carry the wiki page content: %q", got)
	}
}

func TestNewLLMClient_EmptyProviderReturnsNil(t *testing.T) {
	database := setupTestDB(t)
	cases := map[string]config.LLMConfig{
		"empty":         {},
		"model only":    {Model: "m"},
		"provider only": {Provider: "ollama"},
	}
	for name, cfg := range cases {
		client, err := NewLLMClient(cfg, database, 0)
		if err != nil || client != nil {
			t.Errorf("%s: NewLLMClient = (%v, %v), want (nil, nil)", name, client, err)
		}
	}
}

func TestNewLLMClient_ConfiguredProviderReturnsBudgetedClient(t *testing.T) {
	client, err := NewLLMClient(config.LLMConfig{Provider: "ollama", Model: "llama3"}, setupTestDB(t), 1000)
	if err != nil {
		t.Fatalf("NewLLMClient: %v", err)
	}
	if _, ok := client.(*llm.BudgetedClient); !ok {
		t.Fatalf("client type = %T, want *llm.BudgetedClient", client)
	}
	if client.Provider() != "ollama" || client.Model() != "llama3" {
		t.Errorf("client = %s/%s, want ollama/llama3", client.Provider(), client.Model())
	}
}

func TestNewLLMClient_UnknownProviderReturnsError(t *testing.T) {
	client, err := NewLLMClient(config.LLMConfig{Provider: "nope", Model: "m"}, setupTestDB(t), 0)
	if err == nil || client != nil {
		t.Fatalf("NewLLMClient = (%v, %v), want (nil, error)", client, err)
	}
}

func TestHost_RunMaintenanceCycle_IngestsThenScoresPages(t *testing.T) {
	database := setupTestDB(t)
	page := &db.WikiPage{PageType: "summary", Title: "Auth", Content: "c", Status: "published"}
	if err := database.SaveWikiPage(page); err != nil {
		t.Fatalf("SaveWikiPage: %v", err)
	}
	h := New(database, testWikiCfg(), &fakeClient{}, t.TempDir(), 0)

	h.runMaintenanceCycle(context.Background())

	idx, _, err := database.ListWikiPages(db.WikiPageFilters{PageType: "index", Limit: 1})
	if err != nil {
		t.Fatalf("ListWikiPages: %v", err)
	}
	if len(idx) != 1 {
		t.Fatalf("index pages = %d, want 1 (the cycle must run the wiki ingest)", len(idx))
	}
}

func TestHost_StartStop_WithoutLLM_RunsOnlyTheStalenessCheck(t *testing.T) {
	dir := t.TempDir()
	sha := initGitRepo(t, dir)
	database := setupTestDB(t)
	h := New(database, testWikiCfg(), nil, dir, 0)

	h.Start(context.Background())
	// The check runs in the background: wait for its baseline before Stop
	// cancels it.
	var stored string
	deadline := time.Now().Add(5 * time.Second)
	for stored == "" && time.Now().Before(deadline) {
		var err error
		if stored, err = database.GetWikiState("wiki_last_head_sha"); err != nil {
			t.Fatalf("GetWikiState: %v", err)
		}
		time.Sleep(10 * time.Millisecond)
	}
	stopWithin(t, h, 10*time.Second)

	if stored != sha {
		t.Errorf("stored SHA = %q, want %q (Start must run the staleness check without an LLM)", stored, sha)
	}
}

func TestHost_StartStop_WithLLM_StopsEveryGoroutine(t *testing.T) {
	cfg := testWikiCfg()
	cfg.ClusterSynthesisEnabled = true
	cfg.ClusterIntervalMinutes = 10
	cfg.VaultPath = t.TempDir()
	cfg.InboxWatcherEnabled = true
	h := New(setupTestDB(t), cfg, &fakeClient{}, t.TempDir(), 0)

	h.Start(context.Background())
	stopWithin(t, h, 10*time.Second)
}

func TestHost_Stop_WithoutStart_IsSafe(t *testing.T) {
	h := New(setupTestDB(t), testWikiCfg(), nil, t.TempDir(), 0)
	stopWithin(t, h, time.Second)
}

func TestHost_Stop_CalledTwice_IsSafe(t *testing.T) {
	h := New(setupTestDB(t), testWikiCfg(), &fakeClient{}, t.TempDir(), 0)
	h.Start(context.Background())
	stopWithin(t, h, 10*time.Second)
	stopWithin(t, h, time.Second)
}

// seedStalePage saves a published page whose stored staleness (0.9) differs
// from what RunMaintenance computes for it (0.4: version 1 and no incoming
// links), so a maintenance run is observable.
func seedStalePage(t *testing.T, database *db.DB) *db.WikiPage {
	t.Helper()
	page := &db.WikiPage{PageType: "summary", Title: "Auth", Content: "c", Status: "published", StalenessScore: 0.9}
	if err := database.SaveWikiPage(page); err != nil {
		t.Fatalf("SaveWikiPage: %v", err)
	}
	return page
}

func TestHost_RunMaintenanceCycle_WithoutLLM_RunsMaintenanceOnly(t *testing.T) {
	database := setupTestDB(t)
	page := seedStalePage(t, database)
	h := New(database, testWikiCfg(), nil, t.TempDir(), 0)

	h.runMaintenanceCycle(context.Background())

	got, err := database.GetWikiPage(page.ID)
	if err != nil {
		t.Fatalf("GetWikiPage: %v", err)
	}
	if got.StalenessScore < 0.39 || got.StalenessScore > 0.41 {
		t.Errorf("staleness = %.2f, want 0.40 (maintenance must recompute it without an LLM)", got.StalenessScore)
	}
	idx, _, err := database.ListWikiPages(db.WikiPageFilters{PageType: "index", Limit: 1})
	if err != nil {
		t.Fatalf("ListWikiPages: %v", err)
	}
	if len(idx) != 0 {
		t.Errorf("index pages = %d, want 0 (ingest must not run without an LLM)", len(idx))
	}
}

func TestHost_Start_WithoutLLM_RunsHourlyMaintenance(t *testing.T) {
	database := setupTestDB(t)
	page := seedStalePage(t, database)
	h := New(database, testWikiCfg(), nil, t.TempDir(), 0)
	h.maintenanceEvery = 20 * time.Millisecond

	h.Start(context.Background())
	defer stopWithin(t, h, 10*time.Second)

	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		got, err := database.GetWikiPage(page.ID)
		if err != nil {
			t.Fatalf("GetWikiPage: %v", err)
		}
		if got.StalenessScore < 0.41 {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("maintenance did not run after Start without an LLM")
}

func TestHost_ContextTokens_WidenWikiAnswerSources(t *testing.T) {
	database := setupTestDB(t)
	long := "## Detail\n" + strings.Repeat("quokka facts ", 4000) // ~52 000 chars
	page := &db.WikiPage{PageType: "concept", Title: "Quokka", Status: "published", Content: long}
	if err := database.SaveWikiPage(page); err != nil {
		t.Fatalf("SaveWikiPage: %v", err)
	}
	for _, tc := range []struct {
		window   int
		wantFull bool
	}{{0, false}, {1048576, true}} {
		client := &fakeClient{answer: "ok"}
		h := New(database, testWikiCfg(), client, t.TempDir(), tc.window)
		if _, err := h.SynthesizeWikiAnswer(context.Background(), "quokka", 5, false); err != nil {
			t.Fatalf("window %d: SynthesizeWikiAnswer: %v", tc.window, err)
		}
		prompt := client.requests[0].Messages[0].Content
		if got := strings.Contains(prompt, long); got != tc.wantFull {
			t.Errorf("window %d: prompt carries the whole page = %v, want %v (prompt %d chars)", tc.window, got, tc.wantFull, len(prompt))
		}
	}
}

func TestHost_ContextTokens_WidenClusterSources(t *testing.T) {
	body := strings.Repeat("rottnest ", 2500) // ~22 500 chars per raw page
	for _, tc := range []struct {
		window  int
		minSize int
		maxSize int
	}{{0, 0, 16500}, {1048576, 5 * len(body), 1 << 30}} {
		database := setupTestDB(t)
		for i := 0; i < 5; i++ {
			p := &db.WikiPage{PageType: "raw", Title: "raw " + string(rune('a'+i)), Status: "published", Tags: []string{"island"}, Content: body}
			if err := database.SaveWikiPage(p); err != nil {
				t.Fatalf("SaveWikiPage: %v", err)
			}
		}
		client := &fakeClient{answer: "# Island\n\nSynthesis."}
		h := New(database, testWikiCfg(), client, t.TempDir(), tc.window)
		if _, err := h.RunClusterSynthesis(context.Background()); err != nil {
			t.Fatalf("window %d: RunClusterSynthesis: %v", tc.window, err)
		}
		if len(client.requests) == 0 {
			t.Fatalf("window %d: cluster synthesis sent no LLM request", tc.window)
		}
		n := len(client.requests[0].Messages[0].Content)
		if n < tc.minSize || n > tc.maxSize {
			t.Errorf("window %d: cluster prompt = %d chars, want %d..%d", tc.window, n, tc.minSize, tc.maxSize)
		}
	}
}
