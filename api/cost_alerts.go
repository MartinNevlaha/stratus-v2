package api

import (
	"fmt"
	"log"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/MartinNevlaha/stratus-v2/db"
	"github.com/MartinNevlaha/stratus-v2/planusage"
)

// Scopes of a sessionAlert: "project" belongs to this project's server, "account" to the
// subscription every project shares, so the window notifies it once and not per project.
const (
	alertScopeProject = "project"
	alertScopeAccount = "account"
)

// sessionAlert is one cost warning GET /api/claude-sessions returns beside the sessions.
type sessionAlert struct {
	ID         string `json:"id"`
	Kind       string `json:"kind"` // session_cost | flow_cost | five_hour
	Scope      string `json:"scope"`
	Text       string `json:"text"`
	SessionID  string `json:"session_id,omitempty"`
	TerminalID string `json:"terminal_id,omitempty"`
	FlowID     string `json:"flow_id,omitempty"`
}

// costAlerts returns the warnings for the configured thresholds (0 = off): a session over its
// threshold, a running flow whose sessions together cost more than theirs, and a five-hour
// window of the subscription that reached its percentage. It never returns nil; a figure it
// cannot read is logged and skipped.
func (s *Server) costAlerts(sessions []db.ClaudeSession) []sessionAlert {
	alerts := []sessionAlert{}
	if s.cfg == nil {
		return alerts
	}
	cfg := s.costConfig()

	if cfg.SessionUSD > 0 {
		for _, se := range sessions {
			if se.CostUSD <= cfg.SessionUSD {
				continue
			}
			label := se.TerminalLabel
			if label == "" {
				label = "Relácia"
			}
			alerts = append(alerts, sessionAlert{
				ID: "session_cost:" + se.SessionID, Kind: "session_cost", Scope: alertScopeProject,
				SessionID: se.SessionID, TerminalID: se.TerminalID,
				Text: fmt.Sprintf("%s: cena relácie %s prekročila prah %s.", label, moneyText(se.CostUSD), thresholdText(cfg.SessionUSD)),
			})
		}
	}

	if cfg.FlowUSD > 0 && s.flows != nil {
		running, err := s.flows.List("running", 0)
		if err != nil {
			log.Printf("cost alerts: list running flows: %v", err)
		}
		for _, f := range running {
			total, err := s.flowCost(f.Sessions)
			if err != nil {
				log.Printf("cost alerts: cost of flow %s: %v", f.ID, err)
				continue
			}
			if total <= cfg.FlowUSD {
				continue
			}
			alerts = append(alerts, sessionAlert{
				ID: "flow_cost:" + f.ID, Kind: "flow_cost", Scope: alertScopeProject, FlowID: f.ID,
				Text: fmt.Sprintf("Flow „%s“: cena %s prekročila prah %s.", f.Title, moneyText(total), thresholdText(cfg.FlowUSD)),
			})
		}
	}

	if cfg.FiveHourPercent > 0 && s.cfg.DataDir != "" {
		u, err := planusage.Load(s.cfg.DataDir)
		if err != nil {
			log.Printf("cost alerts: %v", err)
		} else if w := u.FiveHour; w != nil && w.ResetsAt > float64(time.Now().Unix()) && w.UsedPercentage >= float64(cfg.FiveHourPercent) {
			alerts = append(alerts, sessionAlert{
				ID: "five_hour:" + strconv.FormatInt(int64(w.ResetsAt), 10), Kind: "five_hour", Scope: alertScopeAccount,
				Text: fmt.Sprintf("5-hodinové okno predplatného je na %.0f %% (prah %d %%).", math.Round(w.UsedPercentage), cfg.FiveHourPercent),
			})
		}
	}
	return alerts
}

// flowCost sums the cost of the flow's sessions, each counted once.
func (s *Server) flowCost(sessionIDs []string) (float64, error) {
	seen := make(map[string]bool, len(sessionIDs))
	unique := make([]string, 0, len(sessionIDs))
	for _, id := range sessionIDs {
		if !seen[id] {
			seen[id] = true
			unique = append(unique, id)
		}
	}
	costs, err := s.db.SessionCosts(unique)
	if err != nil {
		return 0, fmt.Errorf("sum flow cost: %w", err)
	}
	var total float64
	for _, c := range costs {
		total += c
	}
	return total, nil
}

// moneyText writes an amount as "12,40 $".
func moneyText(v float64) string {
	return strings.Replace(strconv.FormatFloat(v, 'f', 2, 64), ".", ",", 1) + " $"
}

// thresholdText writes a threshold without needless zeros: "10 $", "7,5 $".
func thresholdText(v float64) string {
	return strings.Replace(strconv.FormatFloat(v, 'f', -1, 64), ".", ",", 1) + " $"
}
