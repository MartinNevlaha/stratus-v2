package flow

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/MartinNevlaha/stratus-v2/db"
)

// maxFileBytes caps how much of a spec, plan or ledger the tracker reads.
const maxFileBytes = 512 << 10

var (
	// ErrInvalid wraps every rejected input; the message names the field.
	ErrInvalid = errors.New("invalid flow input")
	// ErrNotFound is returned (wrapped) for an unknown flow id.
	ErrNotFound = errors.New("flow not found")
	// ErrConflict is returned (wrapped) when the flow's state forbids the
	// change: approving twice, or editing a task level after approval.
	ErrConflict = errors.New("conflict")
)

// Store keeps flows; *db.DB implements it.
type Store interface {
	SaveFlow(db.FlowRow) error
	GetFlow(string) (db.FlowRow, error)
	ListFlows(string, int) ([]db.FlowRow, error)
	RunningFlowForSession(string) (db.FlowRow, bool, error)
	RunningFlowByRel(string) (db.FlowRow, bool, error)
	AttachFlowSession(string, string) error
	DetachFlowSession(string, string) error
}

// Documenter writes the Wiki page of a flow that has ended.
type Documenter interface{ DocumentFlow(f *Flow) }

// Tracker turns hook observations and Vedenie's calls into stored flow state.
// One mutex serialises every change, so parallel hook events lose no update.
type Tracker struct {
	mu     sync.Mutex
	store  Store
	doc    Documenter
	notify func(*Flow)

	now      func() time.Time
	readFile func(string) ([]byte, error)
	stat     func(string) (os.FileInfo, error)

	// pre holds, per session without a flow, the clarify or diagnose step and
	// the spec that ran before any flow existed. The next flow the session
	// creates takes them.
	pre map[string]preFlow
}

const (
	// maxRunningFlows bounds how many running flows CoordinatorExited looks through.
	maxRunningFlows = 1000
	// preFlowTTL is how long remembered pre-flow work stays valid.
	preFlowTTL = 12 * time.Hour
	// maxPreFlows caps how many sessions the pre-flow memory holds.
	maxPreFlows = 500
)

// preFlow is work a session did before it had a flow. step is empty when only
// a spec was seen.
type preFlow struct {
	step                  StepKey
	designPath, designRel string
	// at is the last thing remembered (for the TTL), stepAt when the step's skill ran.
	at, stepAt time.Time
}

// NewTracker returns a tracker that keeps its flows in s.
func NewTracker(s Store) *Tracker {
	return &Tracker{store: s, now: time.Now, readFile: readCapped, stat: os.Stat, pre: map[string]preFlow{}}
}

// SetDocumenter sets who documents a flow when it ends with a design or plan.
func (t *Tracker) SetDocumenter(d Documenter) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.doc = d
}

// SetNotify sets the function called with every saved change of a flow. It
// and the documenter run with the tracker's lock held and must not call back
// into the tracker's changing methods.
func (t *Tracker) SetNotify(fn func(*Flow)) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.notify = fn
}

// StartInput is Vedenie's request to start a flow.
type StartInput struct {
	Title, Reason, SessionID string
	Steps                    []string
}

// Observation is one hook event a flow may care about. Kind is skill, file
// or bash; relative Paths are taken from Cwd.
type Observation struct {
	SessionID string   `json:"session_id"`
	Cwd       string   `json:"cwd"`
	Kind      string   `json:"kind"`
	Skill     string   `json:"skill"`
	Args      string   `json:"args"`
	Command   string   `json:"command"`
	Paths     []string `json:"paths"`
}

// Start starts a flow for the session. A running flow the session leads and
// Stratus created on its own is adopted: it takes the title, reason and steps,
// keeps its progress and id, and is not documented. Any other running flow the
// session leads ends as replaced: done when all its steps are done or skipped,
// else abandoned. A running flow the session only joined keeps running without
// the session.
func (t *Tracker) Start(in StartInput) (*Flow, error) {
	title, reason := strings.TrimSpace(in.Title), strings.TrimSpace(in.Reason)
	if err := checkText("title", title, 200); err != nil {
		return nil, err
	}
	if err := checkText("reason", reason, 1000); err != nil {
		return nil, err
	}
	if strings.TrimSpace(in.SessionID) == "" {
		return nil, fmt.Errorf("%w: session_id is required", ErrInvalid)
	}
	steps, err := parseSteps(in.Steps)
	if err != nil {
		return nil, err
	}

	t.mu.Lock()
	defer t.mu.Unlock()
	at := t.stamp()
	old, err := t.RunningForSession(in.SessionID)
	if err != nil {
		return nil, fmt.Errorf("start flow: %w", err)
	}
	if old != nil && old.LeadSession == in.SessionID && stratusCreated(old) {
		old.Title, old.Reason = title, reason
		old.History = append(old.History, HistoryEntry{At: at, By: "vedenie", Change: "flow prevzatý"})
		old.SetSteps(steps, reason, "vedenie", at)
		if err := t.save(old, at); err != nil {
			return nil, fmt.Errorf("start flow: adopt %s: %w", old.ID, err)
		}
		t.publish(old, false)
		return old, nil
	}
	if old != nil && old.LeadSession != in.SessionID {
		if err := t.detach(old, in.SessionID); err != nil {
			return nil, fmt.Errorf("start flow: %w", err)
		}
		if err := t.save(old, at); err != nil {
			return nil, fmt.Errorf("start flow: leave %s: %w", old.ID, err)
		}
		t.publish(old, false)
	} else if old != nil {
		status := "abandoned"
		if allStepsDone(old) {
			status = "done"
		}
		old.End(status, "replaced", at)
		if err := t.save(old, at); err != nil {
			return nil, fmt.Errorf("start flow: replace %s: %w", old.ID, err)
		}
		t.publish(old, true)
	}
	id, err := t.freeID("flow-" + Slug(title))
	if err != nil {
		return nil, fmt.Errorf("start flow: %w", err)
	}
	f := New(id, title, reason, in.SessionID, steps, "vedenie", at)
	t.takePre(f, in.SessionID, at)
	if err := t.attach(f, in.SessionID); err != nil {
		return nil, fmt.Errorf("start flow: %w", err)
	}
	if err := t.save(f, at); err != nil {
		return nil, fmt.Errorf("start flow: %w", err)
	}
	t.publish(f, false)
	return f, nil
}

// SetSteps replaces the steps of a running flow on Vedenie's behalf.
func (t *Tracker) SetSteps(id string, steps []string, reason string) (*Flow, error) {
	keys, err := parseSteps(steps)
	if err != nil {
		return nil, err
	}
	reason = strings.TrimSpace(reason)
	if err := checkText("reason", reason, 1000); err != nil {
		return nil, err
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	f, err := t.Get(id)
	if err != nil {
		return nil, fmt.Errorf("set steps: %w", err)
	}
	if f.Status != "running" {
		return nil, fmt.Errorf("%w: flow %s has already ended", ErrInvalid, id)
	}
	at := t.stamp()
	f.SetSteps(keys, reason, "vedenie", at)
	if err := t.save(f, at); err != nil {
		return nil, fmt.Errorf("set steps: %w", err)
	}
	t.publish(f, false)
	return f, nil
}

// Approve records the user's approval of the flow's plan. Only a running flow
// can be approved; summary must be 1 to 500 characters. planPath, unless "", is
// the absolute path of the plan file, read first: a plan written through Bash
// sends no file event, and the approval would fail after the user agreed.
func (t *Tracker) Approve(id, summary, planPath string) (*Flow, error) {
	summary = strings.TrimSpace(summary)
	if err := checkText("summary", summary, 500); err != nil {
		return nil, err
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	f, err := t.Get(id)
	if err != nil {
		return nil, fmt.Errorf("approve plan: %w", err)
	}
	if f.Status != "running" {
		return nil, fmt.Errorf("%w: flow %s has already ended", ErrInvalid, id)
	}
	if planPath != "" {
		kind, rel := ClassifyPath(planPath)
		if kind != PathPlan || !filepath.IsAbs(planPath) {
			return nil, fmt.Errorf("%w: plan_path must be the absolute path of a docs/superpowers/plans/*.md file", ErrInvalid)
		}
		if _, err := t.stat(planPath); errors.Is(err, fs.ErrNotExist) {
			return nil, fmt.Errorf("%w: plan_path: no file %s", ErrInvalid, rel)
		}
		if err := t.applyFiles(f, []string{planPath}); err != nil {
			return nil, fmt.Errorf("approve plan of flow %s: %w", id, err)
		}
	}
	at := t.stamp()
	if err := f.Approve(summary, at); err != nil {
		return nil, fmt.Errorf("approve plan of flow %s: %w", id, err)
	}
	if err := t.save(f, at); err != nil {
		return nil, fmt.Errorf("approve plan: %w", err)
	}
	t.publish(f, false)
	return f, nil
}

// NoteLead records the tab and the transcript of the flow's lead session. Only non-empty
// values that differ from the stored ones are written; without a change nothing is saved or
// announced, and the history gets no entry. An ended flow is an error. Callers in api must
// hold Server.leadMu.
func (t *Tracker) NoteLead(flowID, terminalID, transcript string) (*Flow, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	f, err := t.Get(flowID)
	if err != nil {
		return nil, fmt.Errorf("note lead: %w", err)
	}
	if f.Status != "running" {
		return nil, fmt.Errorf("%w: flow %s has already ended", ErrInvalid, flowID)
	}
	changed := false
	if terminalID != "" && f.LeadTerminal != terminalID {
		f.LeadTerminal, changed = terminalID, true
	}
	if transcript != "" && f.LeadTranscript != transcript {
		f.LeadTranscript, changed = transcript, true
	}
	if !changed {
		return f, nil
	}
	if err := t.save(f, t.stamp()); err != nil {
		return nil, fmt.Errorf("note lead: %w", err)
	}
	t.publish(f, false)
	return f, nil
}

// HandOverLead makes a new session in the lead's tab the lead of a running flow (see
// Flow.HandOverLead): the session joins the flow and the plan approval stays. The same
// session again changes nothing, so a repeated event is harmless. Callers in api must hold
// Server.leadMu.
func (t *Tracker) HandOverLead(flowID, sessionID, transcript string) (*Flow, error) {
	if sessionID == "" {
		return nil, fmt.Errorf("%w: hand over lead: session id is required", ErrInvalid)
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	f, err := t.Get(flowID)
	if err != nil {
		return nil, fmt.Errorf("hand over lead: %w", err)
	}
	if f.Status != "running" {
		return nil, fmt.Errorf("%w: flow %s has already ended", ErrInvalid, flowID)
	}
	at := t.stamp()
	if !f.HandOverLead(sessionID, transcript, at) {
		return f, nil
	}
	if err := t.attach(f, sessionID); err != nil {
		return nil, fmt.Errorf("hand over lead: %w", err)
	}
	if err := t.save(f, at); err != nil {
		return nil, fmt.Errorf("hand over lead: %w", err)
	}
	t.publish(f, false)
	return f, nil
}

// RunningLedFrom returns the running flow whose lead runs in the tab, the most recently
// updated one when several do, or nil.
func (t *Tracker) RunningLedFrom(terminalID string) (*Flow, error) {
	if terminalID == "" {
		return nil, nil
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	rows, err := t.store.ListFlows("running", maxRunningFlows)
	if err != nil {
		return nil, fmt.Errorf("running flow led from %s: %w", terminalID, err)
	}
	for _, r := range rows {
		f, err := decodeRow(r)
		if err != nil {
			return nil, fmt.Errorf("running flow led from %s: %w", terminalID, err)
		}
		if f.LeadTerminal == terminalID {
			return f, nil
		}
	}
	return nil, nil
}

// SetCoordinator records the Koordinátor of a running flow (see Flow.SetCoordinator).
func (t *Tracker) SetCoordinator(id string, c CoordinatorInfo) (*Flow, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	f, err := t.Get(id)
	if err != nil {
		return nil, fmt.Errorf("set coordinator: %w", err)
	}
	if f.Status != "running" {
		return nil, fmt.Errorf("%w: flow %s has already ended", ErrInvalid, id)
	}
	at := t.stamp()
	f.SetCoordinator(c, at)
	if err := t.save(f, at); err != nil {
		return nil, fmt.Errorf("set coordinator: %w", err)
	}
	t.publish(f, false)
	return f, nil
}

// AttachCoordinatorSession joins the coordinator's Claude session to a running flow, so the
// session's own agents find the flow, and records it as the coordinator's session. The rest of
// the coordinator info stays.
func (t *Tracker) AttachCoordinatorSession(id, sessionID string) (*Flow, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	f, err := t.Get(id)
	if err != nil {
		return nil, fmt.Errorf("attach coordinator session: %w", err)
	}
	if f.Status != "running" {
		return nil, fmt.Errorf("%w: flow %s has already ended", ErrInvalid, id)
	}
	if err := t.attach(f, sessionID); err != nil {
		return nil, fmt.Errorf("attach coordinator session: %w", err)
	}
	if f.Coordinator == nil {
		f.Coordinator = &CoordinatorInfo{}
	}
	f.Coordinator.SessionID = sessionID
	at := t.stamp()
	if err := t.save(f, at); err != nil {
		return nil, fmt.Errorf("attach coordinator session: %w", err)
	}
	t.publish(f, false)
	return f, nil
}

// Remind decides whether the session of who (Vedeniu or Koordinátorovi) of the flow, which
// stops, gets a reminder (see Flow.Remind). A flow that has ended gets none.
func (t *Tracker) Remind(id, who string) (reason string, ok bool, err error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	f, err := t.Get(id)
	if err != nil {
		return "", false, fmt.Errorf("remind: %w", err)
	}
	if f.Status != "running" {
		return "", false, nil
	}
	at := t.stamp()
	// Ledger lines are often appended by a shell command no event reported; read the file
	// again so a session that has just finished is not reminded. A ledger that is gone
	// means the work is wrapped up: no reminder.
	seen := f.LedgerMTime
	if err := t.followLedger(f, at); err != nil {
		return "", false, fmt.Errorf("remind: %w", err)
	}
	gone := false
	if f.LedgerPath != "" {
		_, statErr := t.stat(f.LedgerPath)
		gone = errors.Is(statErr, fs.ErrNotExist)
	}
	if !gone {
		reason, ok = f.Remind(who, at)
	}
	if !ok && !gone && f.LedgerMTime == seen {
		return "", false, nil
	}
	if err := t.save(f, at); err != nil {
		return "", false, fmt.Errorf("remind: %w", err)
	}
	t.publish(f, false)
	return reason, ok, nil
}

// SetRemindersOff switches the reminders at a stop of a running flow off or on.
func (t *Tracker) SetRemindersOff(id string, off bool) (*Flow, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	f, err := t.Get(id)
	if err != nil {
		return nil, fmt.Errorf("set reminders: %w", err)
	}
	if f.Status != "running" {
		return nil, fmt.Errorf("%w: flow %s has already ended", ErrConflict, id)
	}
	at := t.stamp()
	f.SetRemindersOff(off, at)
	if err := t.save(f, at); err != nil {
		return nil, fmt.Errorf("set reminders: %w", err)
	}
	t.publish(f, false)
	return f, nil
}

// SetSuggestion stores the lesson proposed for the flow, also for an ended one. A flow that has
// a suggestion keeps it, whatever its status.
func (t *Tracker) SetSuggestion(id string, s Suggestion) (*Flow, error) {
	switch s.Kind {
	case "claude_md", "rule", "hook":
	default:
		return nil, fmt.Errorf("%w: suggestion kind %q is not claude_md, rule or hook", ErrInvalid, s.Kind)
	}
	if s.Status != "open" {
		return nil, fmt.Errorf("%w: a new suggestion is open, not %q", ErrInvalid, s.Status)
	}
	s.Text = strings.TrimSpace(s.Text)
	if s.Text == "" {
		return nil, fmt.Errorf("%w: suggestion text is empty", ErrInvalid)
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	f, err := t.Get(id)
	if err != nil {
		return nil, fmt.Errorf("set suggestion: %w", err)
	}
	if f.Suggestion != nil {
		return f, nil
	}
	at := t.stamp()
	f.Suggestion = &s
	if err := t.save(f, at); err != nil {
		return nil, fmt.Errorf("set suggestion: %w", err)
	}
	t.publish(f, false)
	return f, nil
}

// ResolveSuggestion marks the open suggestion of the flow added or dismissed. A flow without an
// open suggestion conflicts (ErrConflict).
func (t *Tracker) ResolveSuggestion(id, status string) (*Flow, error) {
	if status != "added" && status != "dismissed" {
		return nil, fmt.Errorf("%w: a suggestion is resolved as added or dismissed, not %q", ErrInvalid, status)
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	f, err := t.Get(id)
	if err != nil {
		return nil, fmt.Errorf("resolve suggestion: %w", err)
	}
	if f.Suggestion == nil || f.Suggestion.Status != "open" {
		return nil, fmt.Errorf("%w: flow %s has no open suggestion", ErrConflict, id)
	}
	f.Suggestion.Status = status
	if err := t.save(f, t.stamp()); err != nil {
		return nil, fmt.Errorf("resolve suggestion: %w", err)
	}
	t.publish(f, false)
	return f, nil
}

// RecordVerify stores the result of a verify run of the running flow: ok, or the tail of the
// output of a failing run.
func (t *Tracker) RecordVerify(id string, ok bool, tail string) (*Flow, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	f, err := t.Get(id)
	if err != nil {
		return nil, fmt.Errorf("record verify: %w", err)
	}
	if f.Status != "running" {
		return nil, fmt.Errorf("%w: flow %s has already ended", ErrConflict, id)
	}
	at := t.stamp()
	f.RecordVerify(ok, tail, at)
	if err := t.save(f, at); err != nil {
		return nil, fmt.Errorf("record verify: %w", err)
	}
	t.publish(f, false)
	return f, nil
}

// CoordinatorExited forgets the coordinator tab of the running flow whose coordinator ran in
// terminalID, which has gone, so the flow can start another. It returns that flow, or nil when
// no running flow had its coordinator there.
func (t *Tracker) CoordinatorExited(terminalID string) (*Flow, error) {
	if terminalID == "" {
		return nil, nil
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	rows, err := t.store.ListFlows("running", maxRunningFlows)
	if err != nil {
		return nil, fmt.Errorf("coordinator exited: %w", err)
	}
	for _, r := range rows {
		f, err := decodeRow(r)
		if err != nil {
			return nil, fmt.Errorf("coordinator exited: %w", err)
		}
		if f.Coordinator == nil || f.Coordinator.TerminalID != terminalID {
			continue
		}
		at := t.stamp()
		f.CoordinatorExited(at)
		if err := t.save(f, at); err != nil {
			return nil, fmt.Errorf("coordinator exited: %w", err)
		}
		t.publish(f, false)
		return f, nil
	}
	return nil, nil
}

// SetWorktree records the worktree the coordinator prepared for a running flow: dir must be
// an absolute path and branch a branch name.
func (t *Tracker) SetWorktree(id, dir, branch string) (*Flow, error) {
	if !filepath.IsAbs(dir) {
		return nil, fmt.Errorf("%w: worktree must be an absolute path, got %q", ErrInvalid, dir)
	}
	branch = strings.TrimSpace(branch)
	if err := checkText("branch", branch, 200); err != nil {
		return nil, err
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	f, err := t.Get(id)
	if err != nil {
		return nil, fmt.Errorf("set worktree: %w", err)
	}
	if f.Status != "running" {
		return nil, fmt.Errorf("%w: flow %s has already ended", ErrInvalid, id)
	}
	at := t.stamp()
	f.SetWorktree(dir, branch, at)
	if err := t.save(f, at); err != nil {
		return nil, fmt.Errorf("set worktree: %w", err)
	}
	t.publish(f, false)
	return f, nil
}

// difficultyKeys are the levels the API accepts; the Slovak words belong to
// plans and the UI, not to the API.
var difficultyKeys = map[string]Difficulty{"simple": Simple, "normal": Normal, "hard": Hard}

// SetDifficulty sets the level of the task with plan number index in a running
// flow. difficulty must be simple, normal or hard.
func (t *Tracker) SetDifficulty(id string, index int, difficulty string) (*Flow, error) {
	d, ok := difficultyKeys[difficulty]
	if !ok {
		return nil, fmt.Errorf("%w: difficulty: unknown level %q (known: simple, normal, hard)", ErrInvalid, difficulty)
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	f, err := t.Get(id)
	if err != nil {
		return nil, fmt.Errorf("set difficulty: %w", err)
	}
	if f.Status != "running" {
		return nil, fmt.Errorf("%w: flow %s has already ended", ErrInvalid, id)
	}
	at := t.stamp()
	if err := f.SetDifficulty(index, d, at); err != nil {
		return nil, fmt.Errorf("set difficulty of flow %s: %w", id, err)
	}
	if err := t.save(f, at); err != nil {
		return nil, fmt.Errorf("set difficulty: %w", err)
	}
	t.publish(f, false)
	return f, nil
}

// RecordRaise notes in the history of the session's running flow that Vedenie
// raised the level of a role agent launch. A session without a running flow has
// nothing to note, and that is not an error.
func (t *Tracker) RecordRaise(sessionID string, change, reason string) error {
	t.mu.Lock()
	defer t.mu.Unlock()
	f, err := t.RunningForSession(sessionID)
	if err != nil {
		return fmt.Errorf("record raise: %w", err)
	}
	if f == nil {
		return nil
	}
	at := t.stamp()
	f.RecordRaise(change, reason, at)
	if err := t.save(f, at); err != nil {
		return fmt.Errorf("record raise: %w", err)
	}
	t.publish(f, false)
	return nil
}

// Observe applies a hook event to the flow it concerns and returns that flow,
// or nil when the event concerns no flow.
func (t *Tracker) Observe(o Observation) (*Flow, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	at := t.stamp()
	paths := make([]string, 0, len(o.Paths))
	for _, p := range o.Paths {
		if p == "" {
			continue
		}
		if !filepath.IsAbs(p) && o.Cwd != "" {
			p = filepath.Join(o.Cwd, p)
		}
		paths = append(paths, p)
	}

	f, stored, err := t.resolve(o, paths, at)
	if err != nil {
		return nil, fmt.Errorf("observe: %w", err)
	}
	if f == nil {
		return nil, nil
	}
	if o.Kind == "skill" {
		if k, ok := StepForSkill(o.Skill); ok {
			f.skillRan(k, strings.TrimPrefix(o.Skill, "superpowers:"), at)
		}
	}
	if o.Kind == "file" || o.Kind == "bash" {
		if err := t.applyFiles(f, paths); err != nil {
			return nil, fmt.Errorf("observe flow %s: %w", f.ID, err)
		}
	}
	if err := t.followLedger(f, at); err != nil {
		return nil, fmt.Errorf("observe flow %s: %w", f.ID, err)
	}
	if o.Kind == "bash" {
		if out := FinishOutcome(o.Command); out != "" {
			if i := f.indexOf(Finish); i >= 0 && f.Steps[i].Status == "running" {
				f.End("done", out, at)
			}
		}
	}

	// A flow read from the store re-encodes to the same JSON when nothing
	// changed; then there is nothing to save or announce.
	if stored != "" {
		if b, err := json.Marshal(f); err == nil && string(b) == stored {
			return f, nil
		}
	}
	if err := t.save(f, at); err != nil {
		return nil, fmt.Errorf("observe: %w", err)
	}
	t.publish(f, f.Status != "running")
	return f, nil
}

// Close ends a running flow on the user's request.
func (t *Tracker) Close(id string) (*Flow, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	f, err := t.Get(id)
	if err != nil {
		return nil, fmt.Errorf("close flow: %w", err)
	}
	if f.Status != "running" {
		return nil, fmt.Errorf("%w: flow %s has already ended", ErrInvalid, id)
	}
	at := t.stamp()
	f.History = append(f.History, HistoryEntry{At: at, By: "používateľ", Change: "flow ukončený"})
	f.End("done", "closed", at)
	if err := t.save(f, at); err != nil {
		return nil, fmt.Errorf("close flow: %w", err)
	}
	t.publish(f, true)
	return f, nil
}

// Get returns the flow with the given id, or a wrapped ErrNotFound.
func (t *Tracker) Get(id string) (*Flow, error) {
	row, err := t.store.GetFlow(id)
	if errors.Is(err, db.ErrFlowNotFound) {
		return nil, fmt.Errorf("flow %s: %w", id, ErrNotFound)
	}
	if err != nil {
		return nil, fmt.Errorf("get flow %s: %w", id, err)
	}
	return decodeRow(row)
}

// List returns flows newest first; status "all" or "" lists every status.
func (t *Tracker) List(status string, limit int) ([]*Flow, error) {
	if status == "all" {
		status = ""
	}
	rows, err := t.store.ListFlows(status, limit)
	if err != nil {
		return nil, fmt.Errorf("list flows: %w", err)
	}
	out := make([]*Flow, 0, len(rows))
	for _, r := range rows {
		f, err := decodeRow(r)
		if err != nil {
			return nil, fmt.Errorf("list flows: %w", err)
		}
		out = append(out, f)
	}
	return out, nil
}

// RunningForSession returns the session's running flow, or nil.
func (t *Tracker) RunningForSession(sessionID string) (*Flow, error) {
	row, ok, err := t.store.RunningFlowForSession(sessionID)
	if err != nil {
		return nil, fmt.Errorf("running flow for session: %w", err)
	}
	if !ok {
		return nil, nil
	}
	return decodeRow(row)
}

// resolve finds the running flow an observation concerns: the session's;
// else one whose spec or plan the event names, which the session joins; else
// a new flow for a Plan or Implement step skill (writing-plans,
// subagent-driven-development, executing-plans). Clarifying, debugging and
// finishing a branch need no flow of their own. stored is the flow's saved
// JSON, "" when new.
func (t *Tracker) resolve(o Observation, paths []string, at string) (*Flow, string, error) {
	if o.SessionID != "" {
		row, ok, err := t.store.RunningFlowForSession(o.SessionID)
		if err != nil {
			return nil, "", fmt.Errorf("running flow for session: %w", err)
		}
		if ok {
			f, err := decodeRow(row)
			return f, row.StateJSON, err
		}
	}
	rels, err := t.relsOf(o, paths)
	if err != nil {
		return nil, "", err
	}
	for _, rel := range rels {
		row, ok, err := t.store.RunningFlowByRel(rel)
		if err != nil {
			return nil, "", fmt.Errorf("running flow by path: %w", err)
		}
		if !ok {
			continue
		}
		f, err := decodeRow(row)
		if err != nil {
			return nil, "", err
		}
		if err := t.attach(f, o.SessionID); err != nil {
			return nil, "", err
		}
		delete(t.pre, o.SessionID) // the flow now owns what the session does; nothing is left to carry over
		return f, row.StateJSON, nil
	}

	step, ok := StepForSkill(o.Skill)
	if o.Kind != "skill" || !ok || (step != Plan && step != Implement) {
		t.remember(o, step, ok, paths)
		return nil, "", nil
	}
	name := strings.TrimPrefix(o.Skill, "superpowers:")
	title := t.autoTitle(o.Args, o.Cwd)
	if title == "" {
		title = "Flow " + step.Label()
	}
	id, err := t.freeID("flow-" + Slug(title))
	if err != nil {
		return nil, "", err
	}
	f := New(id, title, "Stratus založil flow, lebo sa spustil skill superpowers:"+name+".",
		o.SessionID, []StepKey{step}, "stratus", at)
	if step == Plan {
		t.applySpecFromArgs(f, o)
	}
	t.takePre(f, o.SessionID, at)
	if err := t.attach(f, o.SessionID); err != nil {
		return nil, "", err
	}
	return f, "", nil
}

// applySpecFromArgs takes as the design the first spec the skill's arguments
// name, when that file can be read. Relative paths are taken from the event's
// cwd.
func (t *Tracker) applySpecFromArgs(f *Flow, o Observation) {
	for _, tok := range strings.Fields(o.Args) {
		p := strings.Trim(tok, "\"'`()<>,;")
		kind, rel := ClassifyPath(p)
		if kind != PathDesign {
			continue
		}
		if !filepath.IsAbs(p) && o.Cwd != "" {
			p = filepath.Join(o.Cwd, p)
		}
		b, err := t.readFile(p)
		if err != nil {
			continue // not a file this server can read: no design, as in autoTitle
		}
		f.ApplyDesign(p, rel, string(b))
		return
	}
}

// remember keeps what a session without a flow did that no flow follows yet: a
// clarify or diagnose skill, or a written spec. The next flow the session
// creates takes it (takePre). Entries older than preFlowTTL expire; beyond
// maxPreFlows sessions the oldest is dropped.
func (t *Tracker) remember(o Observation, step StepKey, isStep bool, paths []string) {
	if o.SessionID == "" {
		return
	}
	var p preFlow
	switch {
	case o.Kind == "skill" && isStep && (step == Clarify || step == Diagnose):
		p.step = step
	case o.Kind == "file" || o.Kind == "bash":
		for _, path := range paths {
			if kind, rel := ClassifyPath(path); kind == PathDesign {
				p.designPath, p.designRel = path, rel
			}
		}
	}
	if p.step == "" && p.designPath == "" {
		return
	}
	now := t.now()
	if t.pre == nil {
		t.pre = map[string]preFlow{}
	}
	for s, e := range t.pre {
		if now.Sub(e.at) > preFlowTTL {
			delete(t.pre, s)
		}
	}
	e, known := t.pre[o.SessionID]
	if p.step != "" {
		if p.step != e.step {
			e.stepAt = now
		}
		e.step = p.step
	}
	if p.designPath != "" {
		e.designPath, e.designRel = p.designPath, p.designRel
	}
	e.at = now
	if !known && len(t.pre) >= maxPreFlows {
		oldest, first := "", true
		var oldestAt time.Time
		for s, x := range t.pre {
			if first || x.at.Before(oldestAt) {
				oldest, oldestAt, first = s, x.at, false
			}
		}
		delete(t.pre, oldest)
	}
	t.pre[o.SessionID] = e
}

// takePre gives the new flow f what its session did before it existed and
// forgets it: the remembered step is noted in the history and, when f has it,
// runs from the time its skill started (the skill usually goes on after the
// flow starts; the next step ends it), and the remembered spec is f's design
// unless f has one. Expired memory
// is dropped untouched. It never fails: this work is optional, so a spec that
// cannot be read is left out.
func (t *Tracker) takePre(f *Flow, sessionID, at string) {
	e, ok := t.pre[sessionID]
	if !ok {
		return
	}
	delete(t.pre, sessionID)
	if t.now().Sub(e.at) > preFlowTTL {
		return
	}
	if i := f.indexOf(e.step); e.step != "" {
		if i >= 0 {
			f.Steps[i].Status, f.Steps[i].StartedAt, f.Steps[i].EndedAt = "running", e.stepAt.UTC().Format(time.RFC3339), ""
		}
		f.History = append(f.History, HistoryEntry{At: at, By: "stratus", Change: "Krok „" + e.step.Label() + "“ začal pred založením flow"})
	}
	if e.designPath != "" && f.DesignRel == "" {
		// Optional work: a spec that cannot be read is left out, as in autoTitle.
		if b, err := t.readFile(e.designPath); err == nil {
			f.ApplyDesign(e.designPath, e.designRel, string(b))
		}
	}
}

// autoTitle names a flow Stratus creates from a skill's arguments: their first
// line, cut to 80 runes. When the arguments are one Markdown file that can be
// read (relative to cwd), the title is its first "# " heading, else its base
// name without .md.
func (t *Tracker) autoTitle(args, cwd string) string {
	title := firstLine(args, 80)
	p := strings.TrimSpace(args)
	if !strings.HasSuffix(p, ".md") || strings.ContainsAny(p, " \t\r\n") {
		return title
	}
	if !filepath.IsAbs(p) && cwd != "" {
		p = filepath.Join(cwd, p)
	}
	b, err := t.readFile(p)
	if err != nil {
		return title // not a file this server can read: keep the arguments
	}
	for _, line := range strings.Split(normalizeNewlines(string(b)), "\n") {
		if h, ok := strings.CutPrefix(line, "# "); ok && strings.TrimSpace(h) != "" {
			return firstLine(h, 80)
		}
	}
	return firstLine(strings.TrimSuffix(filepath.Base(p), ".md"), 80)
}

// relsOf lists the repo-relative spec and plan paths an event names: written
// files, the plan named by a written ledger, and paths in skill arguments.
func (t *Tracker) relsOf(o Observation, paths []string) ([]string, error) {
	var rels []string
	for _, p := range paths {
		kind, rel := ClassifyPath(p)
		if kind == PathLedger {
			b, err := t.readFile(p)
			if errors.Is(err, fs.ErrNotExist) {
				continue
			}
			if err != nil {
				return nil, fmt.Errorf("read ledger: %w", err)
			}
			_, rel = ClassifyPath(ParseLedger(string(b)).PlanPath)
		}
		if rel != "" {
			rels = append(rels, rel)
		}
	}
	return append(rels, RefsIn(o.Args)...), nil
}

// applyFiles reads the specs, plans and ledgers an event wrote into f. A
// missing file (the write may have been a delete) is skipped.
func (t *Tracker) applyFiles(f *Flow, paths []string) error {
	for _, p := range paths {
		kind, rel := ClassifyPath(p)
		if kind == PathNone {
			continue
		}
		// While a coordinator runs, the ledger it follows is the one in its worktree.
		foreign := t.outsideCoordinatorWorktree(f, p, rel)
		if kind == PathLedger && foreign {
			continue
		}
		var mtime int64
		if kind == PathLedger {
			fi, err := t.stat(p)
			if errors.Is(err, fs.ErrNotExist) {
				continue
			}
			if err != nil {
				return fmt.Errorf("stat ledger: %w", err)
			}
			mtime = fi.ModTime().UnixNano()
		}
		b, err := t.readFile(p)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return fmt.Errorf("read flow file: %w", err)
		}
		switch kind {
		case PathDesign:
			f.ApplyDesign(p, rel, string(b))
		case PathPlan:
			f.ApplyPlan(p, rel, string(b))
			if f.LedgerPath == "" && !foreign {
				setWorktree(f, p, rel)
			}
		case PathLedger:
			f.ApplyLedger(p, string(b), mtime)
			setWorktree(f, p, rel)
		}
	}
	return nil
}

// setWorktree records the checkout of a plan or ledger file: its path minus
// the repo-relative rel, and the branch checked out there. A path with no
// root part (relative, no cwd) tells nothing.
func setWorktree(f *Flow, path, rel string) {
	root := checkoutOf(path, rel)
	if root == "" {
		return
	}
	f.Worktree, f.Branch = root, GitBranch(root)
}

// checkoutOf is the checkout a plan or ledger file is in: its path minus the repo-relative
// rel, or "" for a path with no root part.
func checkoutOf(path, rel string) string {
	return filepath.FromSlash(strings.TrimRight(strings.TrimSuffix(strings.ReplaceAll(path, `\`, "/"), rel), "/"))
}

// outsideCoordinatorWorktree reports whether the plan or ledger file at path lies outside the
// worktree of the flow's running coordinator. Such a file must not move the flow's checkout,
// branch or ledger: the main checkout and the worktree would take turns otherwise. The paths
// are compared as files, because the recorded worktree and Claude Code's paths may be spelled
// differently.
func (t *Tracker) outsideCoordinatorWorktree(f *Flow, path, rel string) bool {
	if f.Coordinator == nil || f.Coordinator.TerminalID == "" || f.Worktree == "" {
		return false
	}
	root := checkoutOf(path, rel)
	if root == "" || filepath.Clean(root) == filepath.Clean(f.Worktree) {
		return false
	}
	a, errA := t.stat(root)
	b, errB := t.stat(f.Worktree)
	return errA != nil || errB != nil || !os.SameFile(a, b)
}

// followLedger catches ledger changes between the ledger's own events: a
// changed mtime re-reads it; a deleted ledger finishes implement. The flow
// keeps running: finishing the branch ends it.
func (t *Tracker) followLedger(f *Flow, at string) error {
	if f.LedgerPath == "" {
		return nil
	}
	fi, err := t.stat(f.LedgerPath)
	if errors.Is(err, fs.ErrNotExist) {
		if f.LedgerContent != "" {
			f.LedgerGone(at)
		}
		return nil
	}
	if err != nil {
		return fmt.Errorf("stat ledger: %w", err)
	}
	mtime := fi.ModTime().UnixNano()
	if mtime == f.LedgerMTime {
		return nil
	}
	b, err := t.readFile(f.LedgerPath)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("read ledger: %w", err)
	}
	f.ApplyLedger(f.LedgerPath, string(b), mtime)
	return nil
}

// attach adds the session to the flow once and links it in the store.
func (t *Tracker) attach(f *Flow, sessionID string) error {
	if sessionID == "" {
		return nil
	}
	known := false
	for _, s := range f.Sessions {
		known = known || s == sessionID
	}
	if !known {
		f.Sessions = append(f.Sessions, sessionID)
	}
	if err := t.store.AttachFlowSession(f.ID, sessionID); err != nil {
		return fmt.Errorf("attach session: %w", err)
	}
	return nil
}

// detach removes the session from the flow and unlinks it in the store.
func (t *Tracker) detach(f *Flow, sessionID string) error {
	kept := []string{}
	for _, s := range f.Sessions {
		if s != sessionID {
			kept = append(kept, s)
		}
	}
	f.Sessions = kept
	if err := t.store.DetachFlowSession(f.ID, sessionID); err != nil {
		return fmt.Errorf("detach session: %w", err)
	}
	return nil
}

// save stores f with UpdatedAt at; the row's columns mirror the state.
func (t *Tracker) save(f *Flow, at string) error {
	f.UpdatedAt = at
	b, err := json.Marshal(f)
	if err != nil {
		return fmt.Errorf("encode flow %s: %w", f.ID, err)
	}
	err = t.store.SaveFlow(db.FlowRow{ID: f.ID, Status: f.Status, LeadSession: f.LeadSession,
		PlanRel: f.PlanRel, DesignRel: f.DesignRel, StateJSON: string(b), CreatedAt: f.CreatedAt, UpdatedAt: f.UpdatedAt})
	if err != nil {
		return fmt.Errorf("store flow %s: %w", f.ID, err)
	}
	return nil
}

// publish announces a saved change; a flow that ended with it is documented
// when it has a design or a plan.
func (t *Tracker) publish(f *Flow, ended bool) {
	if t.notify != nil {
		t.notify(f)
	}
	if ended && t.doc != nil && (f.DesignContent != "" || f.PlanContent != "") {
		t.doc.DocumentFlow(f)
	}
}

// freeID returns base, or base-2, base-3, … when a flow of any status has it.
func (t *Tracker) freeID(base string) (string, error) {
	id := base
	for n := 2; ; n++ {
		_, err := t.store.GetFlow(id)
		if errors.Is(err, db.ErrFlowNotFound) {
			return id, nil
		}
		if err != nil {
			return "", fmt.Errorf("check flow id %s: %w", id, err)
		}
		id = fmt.Sprintf("%s-%d", base, n)
	}
}

func (t *Tracker) stamp() string {
	return t.now().UTC().Format(time.RFC3339)
}

func decodeRow(r db.FlowRow) (*Flow, error) {
	f := &Flow{}
	if err := json.Unmarshal([]byte(r.StateJSON), f); err != nil {
		return nil, fmt.Errorf("decode flow %s: %w", r.ID, err)
	}
	return f, nil
}

func checkText(field, v string, max int) error {
	if n := utf8.RuneCountInString(v); n < 1 || n > max {
		return fmt.Errorf("%w: %s must be 1 to %d characters, got %d", ErrInvalid, field, max, n)
	}
	return nil
}

func parseSteps(steps []string) ([]StepKey, error) {
	if len(steps) < 1 || len(steps) > 5 {
		return nil, fmt.Errorf("%w: steps must list 1 to 5 steps, got %d", ErrInvalid, len(steps))
	}
	keys := make([]StepKey, 0, len(steps))
	seen := map[StepKey]bool{}
	for _, s := range steps {
		k, ok := ParseStep(s)
		if !ok {
			return nil, fmt.Errorf("%w: steps: unknown step %q (known: clarify, diagnose, plan, implement, finish)", ErrInvalid, s)
		}
		if seen[k] {
			return nil, fmt.Errorf("%w: steps: %q is listed twice", ErrInvalid, s)
		}
		seen[k] = true
		keys = append(keys, k)
	}
	return keys, nil
}

// stratusCreated reports whether Stratus started f on its own and Vedenie has
// not taken it over yet: the first history entry is by stratus and none is by
// vedenie.
func stratusCreated(f *Flow) bool {
	if len(f.History) == 0 || f.History[0].By != "stratus" {
		return false
	}
	for _, h := range f.History {
		if h.By == "vedenie" {
			return false
		}
	}
	return true
}

// allStepsDone reports whether every step is done or skipped, and one is done.
func allStepsDone(f *Flow) bool {
	done := false
	for _, s := range f.Steps {
		switch s.Status {
		case "done":
			done = true
		case "skipped":
		default:
			return false
		}
	}
	return done
}

// firstLine is the first non-blank line of s, cut to max runes.
func firstLine(s string, max int) string {
	line, _, _ := strings.Cut(strings.TrimSpace(s), "\n")
	line = strings.TrimSpace(line)
	if r := []rune(line); len(r) > max {
		line = strings.TrimSpace(string(r[:max]))
	}
	return line
}

// readCapped reads at most maxFileBytes of the file.
func readCapped(path string) ([]byte, error) {
	fh, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("read capped: %w", err)
	}
	defer fh.Close()
	b, err := io.ReadAll(io.LimitReader(fh, maxFileBytes))
	if err != nil {
		return nil, fmt.Errorf("read capped %s: %w", path, err)
	}
	return b, nil
}
