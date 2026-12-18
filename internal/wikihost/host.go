// Package wikihost runs the wiki runtime on its own: the LLM-backed ingest,
// synthesis and cluster jobs, the Obsidian inbox watcher and the startup
// staleness check. It is switched by wiki.enabled.
package wikihost

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/MartinNevlaha/stratus-v2/config"
	"github.com/MartinNevlaha/stratus-v2/db"
	"github.com/MartinNevlaha/stratus-v2/internal/insight/ingest"
	"github.com/MartinNevlaha/stratus-v2/internal/insight/llm"
	"github.com/MartinNevlaha/stratus-v2/internal/insight/wiki_engine"
)

// ErrNoLLM is returned by the Host calls that need a language model when none
// is configured.
var ErrNoLLM = errors.New("no LLM configured (set llm.provider and llm.model in .stratus.json)")

// maintenanceInterval is how often the Host runs a wiki ingest followed by a
// wiki maintenance cycle.
const maintenanceInterval = time.Hour

// NewLLMClient builds the wiki's LLM client from the top-level llm config and
// wraps it with the daily token budget. It returns nil, nil when cfg.Provider
// or cfg.Model is empty: the wiki then runs without LLM jobs.
func NewLLMClient(cfg config.LLMConfig, database *db.DB, dailyBudget int) (llm.Client, error) {
	if cfg.Provider == "" || cfg.Model == "" {
		return nil, nil
	}
	llmCfg := llm.Config{
		Provider:             cfg.Provider,
		Model:                cfg.Model,
		APIKey:               cfg.APIKey,
		BaseURL:              cfg.BaseURL,
		Timeout:              cfg.Timeout,
		MaxTokens:            cfg.MaxTokens,
		Temperature:          cfg.Temperature,
		MaxRetries:           cfg.MaxRetries,
		Concurrency:          cfg.Concurrency,
		MinRequestIntervalMs: cfg.MinRequestIntervalMs,
		Effort:               cfg.Effort,
	}.WithEnv()
	client, err := llm.NewClient(llmCfg)
	if err != nil {
		return nil, fmt.Errorf("create wiki LLM client: %w", err)
	}
	return llm.NewBudgetedClient(client, database, dailyBudget), nil
}

// Host owns the wiki subsystems and the goroutines that drive them.
type Host struct {
	database    *db.DB
	cfg         config.WikiConfig
	client      llm.Client
	projectRoot string
	// maintenanceEvery is maintenanceInterval; tests shorten it.
	maintenanceEvery time.Duration

	engine   *wiki_engine.WikiEngine
	synth    *wiki_engine.Synthesizer
	cluster  *wiki_engine.ClusterSynthesizer
	ingester *ingest.Ingester

	mu     sync.Mutex
	cancel context.CancelFunc
	wg     sync.WaitGroup
}

// New builds the wiki subsystems. client may be nil: the Host then runs only
// the startup staleness check and its LLM calls return ErrNoLLM. contextTokens
// is the model context window (llm.context_tokens; 0 = unknown): the text fed
// to answers, link suggestions and cluster topics grows with it.
func New(database *db.DB, cfg config.WikiConfig, client llm.Client, projectRoot string, contextTokens int) *Host {
	h := &Host{database: database, cfg: cfg, client: client, projectRoot: projectRoot, maintenanceEvery: maintenanceInterval}

	store := wiki_engine.NewDBWikiStore(database)
	cfgFn := func() config.WikiConfig { return h.cfg }
	// A nil llm.Client converts to a nil wiki_engine.LLMClient.
	h.engine = wiki_engine.NewWikiEngine(store, client, cfgFn)
	h.synth = wiki_engine.NewSynthesizer(store, client).WithContextTokens(contextTokens)
	suggester := wiki_engine.NewLinkSuggester(store, client).WithContextTokens(contextTokens)
	h.cluster = wiki_engine.NewClusterSynthesizer(store, client, wiki_engine.ClusterConfig{
		MinSources:      cfg.ClusterMinSources,
		MaxContextChars: llm.ScaleToContext(wiki_engine.DefaultClusterContextChars, contextTokens),
	})
	h.ingester = ingest.New(store, h.engine, cfgFn, suggester)
	return h
}

// Start runs the startup staleness check and the hourly job: a wiki ingest
// (only with an LLM client) followed by a wiki maintenance cycle, which never
// calls the LLM. With a client it also starts the cluster ticker and the
// inbox watcher. Call Stop once to end them all.
func (h *Host) Start(ctx context.Context) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.cancel != nil {
		return
	}
	ctx, h.cancel = context.WithCancel(ctx)

	h.goRun(func() { h.checkStartupStaleness(ctx) })
	h.goRun(func() { h.runMaintenanceLoop(ctx) })

	if h.client == nil {
		slog.Info("wikihost: started without an LLM, only wiki maintenance runs")
		return
	}
	h.startClusterTicker(ctx)
	h.startInboxWatcher(ctx)
	slog.Info("wikihost: started")
}

// Stop ends every goroutine Start began and waits for them to return.
func (h *Host) Stop() {
	h.mu.Lock()
	cancel := h.cancel
	h.cancel = nil
	h.mu.Unlock()
	if cancel == nil {
		return
	}
	cancel()
	h.wg.Wait()
	slog.Info("wikihost: stopped")
}

func (h *Host) goRun(fn func()) {
	h.wg.Add(1)
	go func() {
		defer h.wg.Done()
		fn()
	}()
}

// runMaintenanceLoop runs one ingest and maintenance cycle per
// maintenanceInterval until ctx is cancelled.
func (h *Host) runMaintenanceLoop(ctx context.Context) {
	t := time.NewTicker(h.maintenanceEvery)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			h.runMaintenanceCycle(ctx)
		}
	}
}

// runMaintenanceCycle is one tick of the hourly job: a wiki ingest (only with
// an LLM client), then a wiki maintenance cycle. Failures are logged and do
// not stop the loop.
func (h *Host) runMaintenanceCycle(ctx context.Context) {
	if h.client != nil {
		if result, err := h.engine.RunIngest(ctx); err != nil {
			slog.Error("wikihost: wiki ingest failed", "error", err)
		} else if result != nil {
			slog.Info("wikihost: wiki ingest complete", "created", result.PagesCreated, "updated", result.PagesUpdated)
		}
	}

	if result, err := h.engine.RunMaintenance(ctx); err != nil {
		slog.Error("wikihost: wiki maintenance failed", "error", err)
	} else if result != nil {
		slog.Info("wikihost: wiki maintenance complete", "scored", result.PagesScored, "stale", result.PagesMarkedStale)
	}
}

// startClusterTicker runs the cluster synthesis periodically if configured.
func (h *Host) startClusterTicker(ctx context.Context) {
	if !h.cfg.ClusterSynthesisEnabled {
		return
	}
	interval := time.Duration(h.cfg.ClusterIntervalMinutes) * time.Minute
	if interval < 5*time.Minute {
		interval = 6 * time.Hour
	}
	h.goRun(func() {
		t := time.NewTicker(interval)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				if _, err := h.cluster.SynthesizeClusters(ctx); err != nil {
					slog.Warn("wikihost: cluster synthesis tick failed", "err", err)
				}
			}
		}
	})
}

// startInboxWatcher runs the Obsidian-inbox file watcher if config allows. It
// is a best-effort subsystem; errors are logged and do not fail Start.
func (h *Host) startInboxWatcher(ctx context.Context) {
	if h.cfg.VaultPath == "" || !h.cfg.InboxWatcherEnabled {
		return
	}
	w := wiki_engine.NewInboxWatcher(wiki_engine.InboxWatcherConfig{
		VaultPath: h.cfg.VaultPath,
		InboxDir:  h.cfg.InboxDir,
		Ingester:  h.ingester,
	})
	h.goRun(func() {
		if err := w.Run(ctx); err != nil && !errors.Is(err, context.Canceled) {
			slog.Warn("wikihost: inbox watcher stopped", "err", err)
		}
	})
}

// SynthesizeWikiAnswer answers a natural-language query from existing wiki
// pages. It returns ErrNoLLM when no LLM is configured.
func (h *Host) SynthesizeWikiAnswer(ctx context.Context, query string, maxSources int, persist bool) (*wiki_engine.SynthesisResult, error) {
	if h.client == nil {
		return nil, ErrNoLLM
	}
	result, err := h.synth.SynthesizeAnswer(ctx, query, maxSources, persist)
	if err != nil {
		return nil, fmt.Errorf("synthesize wiki answer: %w", err)
	}
	return result, nil
}

// Ingest runs a single ingest pass for a file path or URL. It returns ErrNoLLM
// when no LLM is configured.
func (h *Host) Ingest(ctx context.Context, source string, opts ingest.Options) (*ingest.Result, error) {
	if h.client == nil {
		return nil, ErrNoLLM
	}
	return h.ingester.Ingest(ctx, source, opts)
}

// RunClusterSynthesis runs the cluster job on demand. It returns ErrNoLLM when
// no LLM is configured.
func (h *Host) RunClusterSynthesis(ctx context.Context) (*wiki_engine.ClusterResult, error) {
	if h.client == nil {
		return nil, ErrNoLLM
	}
	return h.cluster.SynthesizeClusters(ctx)
}
