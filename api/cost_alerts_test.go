package api

import (
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/MartinNevlaha/stratus-v2/config"
	"github.com/MartinNevlaha/stratus-v2/db"
	"github.com/MartinNevlaha/stratus-v2/flow"
	"github.com/MartinNevlaha/stratus-v2/planusage"
)

// newCostServer is a sessions server with a config, a data dir and a flow tracker.
func newCostServer(t *testing.T, cost config.CostConfig) *Server {
	t.Helper()
	s := newSessionsServer(t)
	cfg := config.Default()
	cfg.Cost = cost
	cfg.DataDir = t.TempDir()
	s.cfg = &cfg
	s.flows = flow.NewTracker(s.db)
	return s
}

func findAlert(alerts []sessionAlert, id string) (sessionAlert, bool) {
	for _, a := range alerts {
		if a.ID == id {
			return a, true
		}
	}
	return sessionAlert{}, false
}

func TestCostAlerts_SessionOverThreshold(t *testing.T) {
	s := newCostServer(t, config.CostConfig{SessionUSD: 10})
	sessions := []db.ClaudeSession{
		{SessionID: "s1", TerminalID: "t1", TerminalLabel: "Vedenie", CostUSD: 12.4},
		{SessionID: "s2", TerminalID: "t2", CostUSD: 10}, // not over: the threshold itself is allowed
		{SessionID: "s3", CostUSD: 11},                   // no tab: "Relácia"
	}
	alerts := s.costAlerts(sessions)
	if len(alerts) != 2 {
		t.Fatalf("alerts = %+v, want two", alerts)
	}
	a, ok := findAlert(alerts, "session_cost:s1")
	if !ok {
		t.Fatalf("alerts = %+v, want session_cost:s1", alerts)
	}
	want := sessionAlert{ID: "session_cost:s1", Kind: "session_cost", Scope: "project", SessionID: "s1", TerminalID: "t1",
		Text: "Vedenie: cena relácie 12,40 $ prekročila prah 10 $."}
	if a != want {
		t.Errorf("alert = %+v, want %+v", a, want)
	}
	if a3, _ := findAlert(alerts, "session_cost:s3"); a3.Text != "Relácia: cena relácie 11,00 $ prekročila prah 10 $." {
		t.Errorf("unlabelled alert text = %q", a3.Text)
	}
}

func TestCostAlerts_ThresholdIsWrittenWithoutNeedlessZeros(t *testing.T) {
	s := newCostServer(t, config.CostConfig{SessionUSD: 7.5})
	alerts := s.costAlerts([]db.ClaudeSession{{SessionID: "s1", TerminalLabel: "Vedenie", CostUSD: 8}})
	if len(alerts) != 1 || alerts[0].Text != "Vedenie: cena relácie 8,00 $ prekročila prah 7,5 $." {
		t.Fatalf("alerts = %+v", alerts)
	}
}

func TestCostAlerts_FlowSumsEachSessionOnce(t *testing.T) {
	s := newCostServer(t, config.CostConfig{FlowUSD: 30})
	f, err := s.flows.Start(flow.StartInput{Title: "Košík", Reason: "test", SessionID: "live", Steps: []string{"plan", "implement"}})
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	if _, _, err := s.db.ApplySessionEvent(db.SessionEvent{Event: db.SessionEventPrompt, SessionID: "live"}, now); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.db.SetSessionMeter(db.SessionMeter{SessionID: "live", CostUSD: 20}, now); err != nil {
		t.Fatal(err)
	}
	// The same session's older kept figure must not count again; the ended one counts once.
	for id, cost := range map[string]float64{"live": 15, "ended": 11.2} {
		if err := s.db.UpsertSessionUsage(db.SessionUsageRow{SessionID: id, CostUSD: cost}, now); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.flows.AttachCoordinatorSession(f.ID, "ended"); err != nil {
		t.Fatal(err)
	}

	alerts := s.costAlerts(nil)
	a, ok := findAlert(alerts, "flow_cost:"+f.ID)
	if !ok {
		t.Fatalf("alerts = %+v, want flow_cost:%s", alerts, f.ID)
	}
	if a.Text != "Flow „Košík“: cena 31,20 $ prekročila prah 30 $." || a.Scope != "project" || a.FlowID != f.ID || a.Kind != "flow_cost" {
		t.Errorf("alert = %+v", a)
	}
}

func TestCostAlerts_FiveHourIsAccountScoped(t *testing.T) {
	s := newCostServer(t, config.CostConfig{FiveHourPercent: 80})
	resets := float64(time.Now().Add(2 * time.Hour).Unix())
	save := func(pct, resetsAt float64) {
		t.Helper()
		if err := planusage.Save(s.cfg.DataDir, planusage.Usage{FiveHour: &planusage.Window{UsedPercentage: pct, ResetsAt: resetsAt}, UpdatedAt: time.Now()}); err != nil {
			t.Fatal(err)
		}
	}

	save(82, resets)
	alerts := s.costAlerts(nil)
	id := "five_hour:" + strconv.FormatInt(int64(resets), 10)
	a, ok := findAlert(alerts, id)
	if !ok || len(alerts) != 1 {
		t.Fatalf("alerts = %+v, want only %s", alerts, id)
	}
	if a.Scope != "account" || a.Kind != "five_hour" || a.Text != "5-hodinové okno predplatného je na 82 % (prah 80 %)." {
		t.Errorf("alert = %+v", a)
	}

	save(79, resets)
	if got := s.costAlerts(nil); len(got) != 0 {
		t.Errorf("below the threshold: alerts = %+v, want none", got)
	}
	save(95, float64(time.Now().Add(-time.Minute).Unix())) // a window that already reset says nothing
	if got := s.costAlerts(nil); len(got) != 0 {
		t.Errorf("a window that already reset: alerts = %+v, want none", got)
	}
}

func TestCostAlerts_ZeroThresholdsGiveNone(t *testing.T) {
	s := newCostServer(t, config.CostConfig{})
	if _, err := s.flows.Start(flow.StartInput{Title: "Košík", Reason: "test", SessionID: "s1", Steps: []string{"plan"}}); err != nil {
		t.Fatal(err)
	}
	if err := planusage.Save(s.cfg.DataDir, planusage.Usage{FiveHour: &planusage.Window{UsedPercentage: 99, ResetsAt: float64(time.Now().Add(time.Hour).Unix())}, UpdatedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	alerts := s.costAlerts([]db.ClaudeSession{{SessionID: "s1", CostUSD: 500}})
	if alerts == nil || len(alerts) != 0 {
		t.Fatalf("alerts = %#v, want an empty non-nil slice", alerts)
	}
}

func TestListClaudeSessions_AlertsIsAlwaysAnArray(t *testing.T) {
	s := newSessionsServer(t) // no config at all
	w := httptest.NewRecorder()
	s.handleListClaudeSessions(w, httptest.NewRequest(http.MethodGet, "/api/claude-sessions", nil))
	if got := strings.TrimSpace(w.Body.String()); got != `{"sessions":[],"alerts":[]}` {
		t.Fatalf("body = %s", got)
	}
}

func TestListClaudeSessions_ReturnsAlertsOfSessionsOverTheThreshold(t *testing.T) {
	s := newCostServer(t, config.CostConfig{SessionUSD: 10})
	postSessionEvent(s, `{"event":"prompt","session_id":"s1"}`)
	postSessionMeter(s, `{"session_id":"s1","cost_usd":12.4}`)

	w := httptest.NewRecorder()
	s.handleListClaudeSessions(w, httptest.NewRequest(http.MethodGet, "/api/claude-sessions", nil))
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"id":"session_cost:s1"`) || !strings.Contains(w.Body.String(), `"sessions":[{`) {
		t.Fatalf("response = %d %s", w.Code, w.Body.String())
	}
}
