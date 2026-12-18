// Package waits keeps the things Claude is waiting on the user for: open
// questions (the AskUserQuestion tool), permission requests and release commands
// (rule 3). A hook holds a question or a release command while the user answers
// it in the dashboard; the store is the
// in-memory meeting point between the hook (Await) and the dashboard (List,
// Answer, Decide, Release). Nothing is persisted.
package waits

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/MartinNevlaha/stratus-v2/release"
)

const (
	KindQuestion   = "question"
	KindPermission = "permission"
	KindRelease    = "release"

	StateHeld     = "held"
	StateTerminal = "terminal"

	askUserQuestionTool = "AskUserQuestion"

	maxQuestions    = 4
	maxAnswerRunes  = 2000
	maxDetailRunes  = 300
	idRandomBytes   = 2
	idCollisionTrys = 100

	// maxReleaseCommand is the most of a release command a wait keeps, the cap of the
	// permission path; a longer one keeps that much and truncatedMarker.
	maxReleaseCommand = 64 << 10
	truncatedMarker   = "… (skrátené)"
)

var (
	// ErrNotFound means no open wait has the given id.
	ErrNotFound = errors.New("wait not found")
	// ErrNotHeld means the wait is not held by a hook any more (it is shown in
	// the terminal, or already answered).
	ErrNotHeld = errors.New("wait is not held")
	// ErrInvalid means the questions, answers or decision do not have the required
	// shape, or do not fit the kind of the wait.
	ErrInvalid = errors.New("invalid wait")
)

// Option is one choice of a question, as Claude Code sends it.
type Option struct {
	Label       string `json:"label"`
	Description string `json:"description"`
	Preview     string `json:"preview,omitempty"`
}

// Question is one AskUserQuestion question, field names as Claude Code sends them.
type Question struct {
	Question    string   `json:"question"`
	Header      string   `json:"header"`
	Options     []Option `json:"options"`
	MultiSelect bool     `json:"multiSelect"`
}

// Wait is something Claude waits on the user for.
type Wait struct {
	ID         string     `json:"id"`
	Kind       string     `json:"kind"`
	SessionID  string     `json:"session_id"`
	AgentID    string     `json:"agent_id,omitempty"`
	TerminalID string     `json:"terminal_id,omitempty"`
	FlowID     string     `json:"flow_id,omitempty"`
	FlowTitle  string     `json:"flow_title,omitempty"`
	ToolName   string     `json:"tool_name,omitempty"`
	Detail     string     `json:"detail,omitempty"`
	State      string     `json:"state"`
	CreatedAt  string     `json:"created_at"`
	Questions  []Question `json:"questions,omitempty"`
	// ReleaseKind is the release.Kind of a permission request whose Bash command
	// releases, or the kind a "flow" decision on a release wait grants.
	ReleaseKind string `json:"release_kind,omitempty"`
	// ReleaseKinds are all release kinds of a release wait's command, in order.
	ReleaseKinds []string `json:"release_kinds,omitempty"`
	// Command is the shell command a release wait holds, cut at 64 KiB.
	Command string `json:"command,omitempty"`
	// CommandTruncated marks a Command that was cut; it ends with the marker „… (skrátené)“.
	CommandTruncated bool `json:"command_truncated,omitempty"`
	// ReleaseSegments are the parts of a release wait's command that release, in order.
	ReleaseSegments []string `json:"release_segments,omitempty"`
}

// Result is what Await hands to the hook: the answers, the decision on a
// release command, or a release meaning the question is shown in the terminal
// after all. TimedOut marks a release because the wait time ran out.
type Result struct {
	Answers  map[string]string `json:"answers,omitempty"`
	Decision string            `json:"decision,omitempty"`
	Released bool              `json:"released"`
	TimedOut bool              `json:"timed_out,omitempty"`
}

type entry struct {
	wait     Wait
	seq      uint64
	ch       chan Result // buffered 1; receives the one transition out of "held and unanswered"
	answered bool
	answers  map[string]string // set with answered
	decision string            // set with answered (release waits)
}

// Store is the set of open waits. It is safe for concurrent use.
type Store struct {
	now      func() time.Time
	mu       sync.Mutex
	entries  map[string]*entry
	seq      uint64
	onChange func()
	awaiting atomic.Int32 // Awaits that have registered with an entry; tests wait on it
}

// NewStore returns an empty store. now supplies the clock for ids and CreatedAt.
func NewStore(now func() time.Time) *Store {
	return &Store{now: now, entries: make(map[string]*entry)}
}

// SetOnChange registers fn, called (outside the store's lock) after every
// change visible in List.
func (s *Store) SetOnChange(fn func()) {
	s.mu.Lock()
	s.onChange = fn
	s.mu.Unlock()
}

// notify calls the callback captured under the lock; call it after unlocking.
func notify(fn func()) {
	if fn != nil {
		fn()
	}
}

// OpenQuestion registers a question wait: held when hold is true, else shown
// in the terminal. It needs 1-4 questions with non-empty, unique texts.
func (s *Store) OpenQuestion(sessionID, agentID, terminalID string, qs []Question, hold bool) (Wait, error) {
	if len(qs) < 1 || len(qs) > maxQuestions {
		return Wait{}, fmt.Errorf("open question: need 1-%d questions, got %d: %w", maxQuestions, len(qs), ErrInvalid)
	}
	seen := make(map[string]bool, len(qs))
	for i, q := range qs {
		if strings.TrimSpace(q.Question) == "" {
			return Wait{}, fmt.Errorf("open question: question %d has no text: %w", i, ErrInvalid)
		}
		if seen[q.Question] {
			return Wait{}, fmt.Errorf("open question: duplicate question text %q: %w", q.Question, ErrInvalid)
		}
		seen[q.Question] = true
	}
	state := StateTerminal
	if hold {
		state = StateHeld
	}
	w := Wait{
		Kind:       KindQuestion,
		SessionID:  sessionID,
		AgentID:    agentID,
		TerminalID: terminalID,
		ToolName:   askUserQuestionTool,
		State:      state,
		Questions:  cloneQuestions(qs),
	}
	return s.add(w), nil
}

// OpenPermission registers a permission request. Those are always answered in
// the terminal, so the wait starts (and stays) terminal.
func (s *Store) OpenPermission(sessionID, agentID, terminalID, toolName, detail string) Wait {
	return s.add(Wait{
		Kind:       KindPermission,
		SessionID:  sessionID,
		AgentID:    agentID,
		TerminalID: terminalID,
		ToolName:   toolName,
		Detail:     truncateRunes(detail, maxDetailRunes),
		State:      StateTerminal,
	})
}

// OpenRelease registers a release command held for the user's decision in the
// window: once, flow (until the flow ends) or deny. kinds are the release kinds of
// the command; kind is the one a "flow" decision grants; segments are the parts of the
// command that release. The command and each segment are kept up to 64 KiB.
func (s *Store) OpenRelease(sessionID, agentID, terminalID string, kind release.Kind, kinds []release.Kind, command string, segments []string) Wait {
	cmd, cut := capCommand(command)
	segs := make([]string, len(segments))
	for i, seg := range segments {
		segs[i], _ = capCommand(seg)
	}
	return s.add(Wait{
		Kind:             KindRelease,
		SessionID:        sessionID,
		AgentID:          agentID,
		TerminalID:       terminalID,
		ReleaseKind:      string(kind),
		ReleaseKinds:     kindNames(kinds),
		Command:          cmd,
		CommandTruncated: cut,
		ReleaseSegments:  segs,
		State:            StateHeld,
	})
}

// capCommand keeps the first maxReleaseCommand bytes of a longer command, cut between
// characters, and adds truncatedMarker; it reports whether it cut.
func capCommand(command string) (string, bool) {
	if len(command) <= maxReleaseCommand {
		return command, false
	}
	n := maxReleaseCommand
	for n > 0 && !utf8.RuneStart(command[n]) {
		n--
	}
	return command[:n] + truncatedMarker, true
}

func (s *Store) add(w Wait) Wait {
	s.mu.Lock()
	now := s.now().UTC()
	w.ID = s.newID(now)
	w.CreatedAt = now.Format(time.RFC3339)
	s.seq++
	s.entries[w.ID] = &entry{wait: w, seq: s.seq, ch: make(chan Result, 1)}
	fn := s.onChange
	out := cloneWait(w)
	s.mu.Unlock()
	notify(fn)
	return out
}

// newID returns w-<unix ms>-<4 hex>, unused in the store. Caller holds s.mu.
func (s *Store) newID(now time.Time) string {
	var id string
	for i := 0; i < idCollisionTrys; i++ {
		var b [idRandomBytes]byte
		// crypto/rand.Read never returns an error (documented since Go 1.24).
		_, _ = rand.Read(b[:])
		id = fmt.Sprintf("w-%d-%s", now.UnixMilli(), hex.EncodeToString(b[:]))
		if _, taken := s.entries[id]; !taken {
			break
		}
	}
	return id
}

// Annotate records which flow a wait belongs to.
func (s *Store) Annotate(id, flowID, flowTitle string) {
	s.mu.Lock()
	e, ok := s.entries[id]
	if ok {
		e.wait.FlowID = flowID
		e.wait.FlowTitle = flowTitle
	}
	fn := s.onChange
	visible := ok && !e.answered
	s.mu.Unlock()
	if visible {
		notify(fn)
	}
}

// kindNames turns release kinds into the strings a Wait carries.
func kindNames(kinds []release.Kind) []string {
	names := make([]string, len(kinds))
	for i, k := range kinds {
		names[i] = string(k)
	}
	return names
}

// AnnotateRelease records that a wait (a permission request) is about a release command
// of the given kinds; kind is the one a flow grant from the wait would cover, empty when
// the flow has granted them all.
func (s *Store) AnnotateRelease(id string, kind release.Kind, kinds []release.Kind) {
	s.mu.Lock()
	e, ok := s.entries[id]
	if ok {
		e.wait.ReleaseKind = string(kind)
		e.wait.ReleaseKinds = kindNames(kinds)
	}
	fn := s.onChange
	visible := ok && !e.answered
	s.mu.Unlock()
	if visible {
		notify(fn)
	}
}

// Get returns the open wait with the given id; answered waits are not open.
func (s *Store) Get(id string) (Wait, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	e, ok := s.entries[id]
	if !ok || e.answered {
		return Wait{}, false
	}
	return cloneWait(e.wait), true
}

// Answer delivers the user's answers to a held wait. Every question text must
// be answered exactly once with a non-empty value of at most 2000 runes.
func (s *Store) Answer(id string, answers map[string]string) error {
	s.mu.Lock()
	e, ok := s.entries[id]
	if !ok {
		s.mu.Unlock()
		return fmt.Errorf("answer wait %s: %w", id, ErrNotFound)
	}
	if e.wait.Kind == KindRelease {
		s.mu.Unlock()
		return fmt.Errorf("answer wait %s: a release wait takes a decision, not answers: %w", id, ErrInvalid)
	}
	if e.wait.State != StateHeld || e.answered {
		s.mu.Unlock()
		return fmt.Errorf("answer wait %s: %w", id, ErrNotHeld)
	}
	if err := validateAnswers(e.wait.Questions, answers); err != nil {
		s.mu.Unlock()
		return fmt.Errorf("answer wait %s: %w", id, err)
	}
	copied := make(map[string]string, len(answers))
	for k, v := range answers {
		copied[k] = v
	}
	e.answered = true
	e.answers = copied
	e.ch <- Result{Answers: copied}
	fn := s.onChange
	s.mu.Unlock()
	notify(fn)
	return nil
}

// Decide delivers the user's decision on a held release wait: once, flow or deny.
func (s *Store) Decide(id, decision string) error {
	s.mu.Lock()
	e, ok := s.entries[id]
	if !ok {
		s.mu.Unlock()
		return fmt.Errorf("decide wait %s: %w", id, ErrNotFound)
	}
	if e.wait.Kind != KindRelease {
		s.mu.Unlock()
		return fmt.Errorf("decide wait %s: a %s wait takes no decision: %w", id, e.wait.Kind, ErrInvalid)
	}
	if e.wait.State != StateHeld || e.answered {
		s.mu.Unlock()
		return fmt.Errorf("decide wait %s: %w", id, ErrNotHeld)
	}
	if decision != "once" && decision != "flow" && decision != "deny" {
		s.mu.Unlock()
		return fmt.Errorf("decide wait %s: unknown decision %q (known: once, flow, deny): %w", id, decision, ErrInvalid)
	}
	e.answered = true
	e.decision = decision
	e.ch <- Result{Decision: decision}
	fn := s.onChange
	s.mu.Unlock()
	notify(fn)
	return nil
}

func validateAnswers(qs []Question, answers map[string]string) error {
	if len(answers) != len(qs) {
		return fmt.Errorf("want %d answers, got %d: %w", len(qs), len(answers), ErrInvalid)
	}
	for _, q := range qs {
		v, ok := answers[q.Question]
		if !ok {
			return fmt.Errorf("no answer for question %q: %w", q.Question, ErrInvalid)
		}
		if strings.TrimSpace(v) == "" {
			return fmt.Errorf("empty answer for question %q: %w", q.Question, ErrInvalid)
		}
		if utf8.RuneCountInString(v) > maxAnswerRunes {
			return fmt.Errorf("answer for question %q is longer than %d characters: %w", q.Question, maxAnswerRunes, ErrInvalid)
		}
	}
	return nil
}

// Release turns a held wait into a terminal one (the terminal shows the
// question) and wakes its Await. Releasing a terminal or answered wait is a no-op.
func (s *Store) Release(id string) error {
	s.mu.Lock()
	e, ok := s.entries[id]
	if !ok {
		s.mu.Unlock()
		return fmt.Errorf("release wait %s: %w", id, ErrNotFound)
	}
	if e.wait.State != StateHeld || e.answered {
		s.mu.Unlock()
		return nil
	}
	e.wait.State = StateTerminal
	e.ch <- Result{Released: true}
	fn := s.onChange
	s.mu.Unlock()
	notify(fn)
	return nil
}

// Await blocks until the wait is answered, released or closed, ctx is done, or
// timeout passes. A timeout releases the wait to the terminal; ctx done does
// too (the hook is gone) and returns an error wrapping ctx.Err(). Answers are
// handed out once: afterwards the wait is gone.
func (s *Store) Await(ctx context.Context, id string, timeout time.Duration) (Result, error) {
	s.mu.Lock()
	e, ok := s.entries[id]
	if !ok {
		s.mu.Unlock()
		return Result{}, fmt.Errorf("await wait %s: %w", id, ErrNotFound)
	}
	if e.answered {
		res := s.takeAnswers(e)
		s.mu.Unlock()
		return res, nil
	}
	if e.wait.State == StateTerminal {
		s.mu.Unlock()
		return Result{Released: true}, nil
	}
	s.awaiting.Add(1) // under the lock: a close after this point finds the Await registered
	s.mu.Unlock()

	timer := time.NewTimer(timeout)
	defer timer.Stop()

	select {
	case res := <-e.ch:
		return s.finish(e, res), nil
	case <-timer.C:
		return s.giveUp(e, nil)
	case <-ctx.Done():
		return s.giveUp(e, ctx.Err())
	}
}

// finish drops an answered wait once its answers were handed out.
func (s *Store) finish(e *entry, res Result) Result {
	if res.Released {
		return res
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.entries[e.wait.ID] == e {
		delete(s.entries, e.wait.ID)
	}
	return res
}

// takeAnswers reads an answered entry's answers or decision and removes it. Caller holds s.mu.
func (s *Store) takeAnswers(e *entry) Result {
	delete(s.entries, e.wait.ID)
	return Result{Answers: e.answers, Decision: e.decision}
}

// giveUp ends an Await that timed out (cause nil) or lost its caller (cause
// ctx.Err()): a still-held wait goes to the terminal. An answer that arrived in
// the meantime wins a timeout and stays readable after a lost caller.
func (s *Store) giveUp(e *entry, cause error) (Result, error) {
	s.mu.Lock()
	if e.answered {
		if cause != nil {
			s.mu.Unlock()
			return Result{}, fmt.Errorf("await wait %s: %w", e.wait.ID, cause)
		}
		res := s.takeAnswers(e)
		s.mu.Unlock()
		return res, nil
	}
	var fn func()
	if s.entries[e.wait.ID] == e && e.wait.State == StateHeld {
		e.wait.State = StateTerminal
		fn = s.onChange
	}
	s.mu.Unlock()
	notify(fn)
	if cause != nil {
		return Result{}, fmt.Errorf("await wait %s: %w", e.wait.ID, cause)
	}
	return Result{Released: true, TimedOut: true}, nil
}

// CloseTool closes the waits of one (session, agent) after a tool call ended:
// its permissions whatever the tool, its questions only for AskUserQuestion.
func (s *Store) CloseTool(sessionID, agentID, toolName string) {
	s.closeWhere(func(w Wait) bool {
		if w.SessionID != sessionID || w.AgentID != agentID {
			return false
		}
		return w.Kind == KindPermission || (w.Kind == KindQuestion && toolName == askUserQuestionTool)
	})
}

// CloseTurn closes the session's waits that belong to the main agent.
func (s *Store) CloseTurn(sessionID string) {
	s.closeWhere(func(w Wait) bool { return w.SessionID == sessionID && w.AgentID == "" })
}

// CloseSession closes all of the session's waits.
func (s *Store) CloseSession(sessionID string) {
	s.closeWhere(func(w Wait) bool { return w.SessionID == sessionID })
}

// CloseTerminal closes all waits opened from one terminal. An empty id closes nothing.
func (s *Store) CloseTerminal(terminalID string) {
	if terminalID == "" {
		return
	}
	s.closeWhere(func(w Wait) bool { return w.TerminalID == terminalID })
}

// CloseAgent closes the waits of one subagent of a session. The main agent (empty
// agentID) is not a subagent: its waits end with its turn.
func (s *Store) CloseAgent(sessionID, agentID string) {
	if agentID == "" {
		return
	}
	s.closeWhere(func(w Wait) bool { return w.SessionID == sessionID && w.AgentID == agentID })
}

// closeWhere removes the matching waits and wakes their Awaits with a release.
func (s *Store) closeWhere(match func(Wait) bool) {
	s.mu.Lock()
	changed := false
	for id, e := range s.entries {
		if !match(e.wait) {
			continue
		}
		if !e.answered {
			changed = true
			if e.wait.State == StateHeld {
				e.ch <- Result{Released: true}
			}
		}
		delete(s.entries, id)
	}
	fn := s.onChange
	s.mu.Unlock()
	if changed {
		notify(fn)
	}
}

// List returns the open waits, oldest first. Answered waits are not open.
func (s *Store) List() []Wait {
	s.mu.Lock()
	es := make([]*entry, 0, len(s.entries))
	for _, e := range s.entries {
		if !e.answered {
			es = append(es, e)
		}
	}
	sort.Slice(es, func(i, j int) bool { return es[i].seq < es[j].seq })
	out := make([]Wait, len(es))
	for i, e := range es {
		out[i] = cloneWait(e.wait)
	}
	s.mu.Unlock()
	return out
}

func truncateRunes(s string, max int) string {
	if utf8.RuneCountInString(s) <= max {
		return s
	}
	return string([]rune(s)[:max])
}

func cloneQuestions(qs []Question) []Question {
	if qs == nil {
		return nil
	}
	out := make([]Question, len(qs))
	for i, q := range qs {
		out[i] = q
		out[i].Options = append([]Option(nil), q.Options...)
	}
	return out
}

func cloneWait(w Wait) Wait {
	w.Questions = cloneQuestions(w.Questions)
	w.ReleaseKinds = append([]string(nil), w.ReleaseKinds...)
	w.ReleaseSegments = append([]string(nil), w.ReleaseSegments...)
	return w
}
