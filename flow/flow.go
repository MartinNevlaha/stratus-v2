package flow

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"sort"
	"strconv"
	"strings"
)

// Step is one step of a flow. Status is pending, running, done or skipped.
type Step struct {
	Key       StepKey `json:"key"`
	Status    string  `json:"status"`
	StartedAt string  `json:"started_at,omitempty"`
	EndedAt   string  `json:"ended_at,omitempty"`
}

// HistoryEntry records a change of the step list. By is vedenie, stratus or
// používateľ.
type HistoryEntry struct {
	At     string `json:"at"`
	By     string `json:"by"`
	Change string `json:"change"`
	Reason string `json:"reason"`
}

// Task is one task of the plan. Status is pending or done.
type Task struct {
	Index   int    `json:"index"`
	Title   string `json:"title"`
	Status  string `json:"status"`
	Commits string `json:"commits,omitempty"`
	// Difficulty is the effective level. DifficultyBy says where it comes
	// from: "plan", "default" (the plan states none, so normal) or "používateľ".
	Difficulty       Difficulty `json:"difficulty"`
	DifficultyReason string     `json:"difficulty_reason,omitempty"`
	DifficultyBy     string     `json:"difficulty_by"`
}

// Approval records the user's approval of the plan. PlanSHA is the hash of the
// approved plan content; Stale is set when the plan changed afterwards.
type Approval struct {
	At      string `json:"at"`
	By      string `json:"by"`
	Summary string `json:"summary"`
	PlanRel string `json:"plan_rel"`
	PlanSHA string `json:"plan_sha"`
	Tasks   int    `json:"tasks"`
	Stale   bool   `json:"stale,omitempty"`
}

// CoordinatorInfo is the Koordinátor that runs the approved plan: its terminal, its Claude
// session once known, when it started, and why it did not start.
type CoordinatorInfo struct {
	TerminalID string `json:"terminal_id,omitempty"`
	Label      string `json:"label,omitempty"`
	SessionID  string `json:"session_id,omitempty"`
	StartedAt  string `json:"started_at,omitempty"`
	Error      string `json:"error,omitempty"`
	// Nudges is the count of the earlier per-flow reminder cap; only old flows carry it.
	Nudges int `json:"nudges,omitempty"`
}

// Reminders is the state of the reminders a session gets when it stops with plan tasks left:
// how many went out since the last progress (Done is how many tasks were done then) and
// whether the user switched them off.
type Reminders struct {
	Count int  `json:"count,omitempty"`
	Done  int  `json:"done,omitempty"`
	Off   bool `json:"off,omitempty"`
}

// Verify is the state of the verification run when the plan's tasks are all done: Status is
// passed or failed, Failures the failing runs in a row and Tail the end of the last failing
// run's output.
type Verify struct {
	Status   string `json:"status"`
	Failures int    `json:"failures,omitempty"`
	At       string `json:"at,omitempty"`
	Tail     string `json:"tail,omitempty"`
}

// Suggestion is the one lesson Stratus proposes when a flow ends, for the user to add to the
// project's CLAUDE.md or dismiss. Kind is claude_md, rule or hook (where it fits best) and
// Status is open, added or dismissed.
type Suggestion struct {
	Kind   string `json:"kind"`
	Text   string `json:"text"`
	Why    string `json:"why"`
	Status string `json:"status"`
}

// Flow is the state of one followed flow. Status is running, done or
// abandoned; Outcome is merged, pr, discarded, implemented, replaced, closed
// or empty. Times are RFC3339 strings supplied by the caller.
type Flow struct {
	ID          string `json:"id"`
	Title       string `json:"title"`
	Reason      string `json:"reason"`
	Status      string `json:"status"`
	Outcome     string `json:"outcome,omitempty"`
	LeadSession string `json:"lead_session"`
	// LeadTerminal is the tab the lead (Vedenie) session runs in and LeadTranscript the
	// transcript of its current session; both are empty until the lead's events name them.
	LeadTerminal   string         `json:"lead_terminal,omitempty"`
	LeadTranscript string         `json:"lead_transcript,omitempty"`
	Sessions       []string       `json:"sessions"`
	Steps          []Step         `json:"steps"`
	History        []HistoryEntry `json:"history"`

	DesignPath    string `json:"design_path,omitempty"`
	DesignRel     string `json:"design_rel,omitempty"`
	DesignContent string `json:"design_content,omitempty"`
	PlanPath      string `json:"plan_path,omitempty"`
	PlanRel       string `json:"plan_rel,omitempty"`
	PlanContent   string `json:"plan_content,omitempty"`
	LedgerPath    string `json:"ledger_path,omitempty"`
	LedgerContent string `json:"ledger_content,omitempty"`
	LedgerMTime   int64  `json:"ledger_mtime"`

	Tasks []Task `json:"tasks"`
	// DifficultyOverrides holds the levels the user chose, by plan task number.
	// They are kept on the flow, so re-reading the plan does not lose them.
	DifficultyOverrides map[int]Difficulty `json:"difficulty_overrides,omitempty"`

	Approval *Approval `json:"approval,omitempty"`

	// Worktree is the root of the checkout the flow works in and Branch its
	// git branch; both are empty until a ledger or plan names the checkout.
	Worktree string `json:"worktree,omitempty"`
	Branch   string `json:"branch,omitempty"`

	Coordinator *CoordinatorInfo `json:"coordinator,omitempty"`
	Reminders   *Reminders       `json:"reminders,omitempty"`
	Verify      *Verify          `json:"verify,omitempty"`
	Suggestion  *Suggestion      `json:"suggestion,omitempty"`

	Rulings  []string `json:"rulings"`
	Warnings []string `json:"warnings"`

	CreatedAt string `json:"created_at"`
	UpdatedAt string `json:"updated_at"`
	EndedAt   string `json:"ended_at,omitempty"`
}

const (
	warnNoTasks     = "Plán nemá úlohy v tvare „### Task N: …“."
	warnForeignHead = "Záznam SDD nemá prvý riadok „# SDD ledger — plan: …“."
	warnDupTasks    = "Plán má viac úloh s rovnakým číslom „### Task N“; platí prvá z nich."

	warnNoDifficulty = "Niektoré úlohy nemajú stupeň náročnosti, berú sa ako bežné."

	warnStaleApproval = "Plán sa po schválení zmenil; treba ho schváliť znova."
	warnNoApproval    = "Realizácia beží bez schváleného plánu."
)

// New starts a running flow with the given steps, all pending.
func New(id, title, reason, lead string, steps []StepKey, by, at string) *Flow {
	f := &Flow{
		ID:          id,
		Title:       title,
		Reason:      reason,
		Status:      "running",
		LeadSession: lead,
		Sessions:    []string{},
		Steps:       []Step{},
		History:     []HistoryEntry{},
		Tasks:       []Task{},
		Rulings:     []string{},
		Warnings:    []string{},
		CreatedAt:   at,
		UpdatedAt:   at,
	}
	if lead != "" {
		f.Sessions = append(f.Sessions, lead)
	}
	for _, k := range steps {
		f.Steps = append(f.Steps, Step{Key: k, Status: "pending"})
	}
	f.History = append(f.History, HistoryEntry{At: at, By: by, Change: f.stepsChange()})
	return f
}

func (f *Flow) stepsChange() string {
	labels := make([]string, len(f.Steps))
	for i, s := range f.Steps {
		labels[i] = s.Key.Label()
	}
	return "kroky: " + strings.Join(labels, " → ")
}

// SetSteps replaces the step list. Steps whose key stays keep their status
// and times; new keys start pending.
func (f *Flow) SetSteps(steps []StepKey, reason, by, at string) {
	old := map[StepKey]Step{}
	for _, s := range f.Steps {
		old[s.Key] = s
	}
	next := make([]Step, 0, len(steps))
	for _, k := range steps {
		if s, ok := old[k]; ok {
			next = append(next, s)
		} else {
			next = append(next, Step{Key: k, Status: "pending"})
		}
	}
	f.Steps = next
	f.History = append(f.History, HistoryEntry{At: at, By: by, Change: f.stepsChange(), Reason: reason})
	f.UpdatedAt = at
}

// StartStep makes k the running step. A missing k is appended and recorded in
// the history. Earlier running steps finish, earlier pending ones are skipped,
// and a later running step (k restarted backwards) finishes. Starting a step
// that already runs changes nothing.
func (f *Flow) StartStep(k StepKey, why, at string) {
	idx := f.indexOf(k)
	if idx >= 0 && f.Steps[idx].Status == "running" {
		return
	}
	if idx < 0 {
		f.Steps = append(f.Steps, Step{Key: k, Status: "pending"})
		idx = len(f.Steps) - 1
		f.History = append(f.History, HistoryEntry{At: at, By: "stratus", Change: f.stepsChange(), Reason: why})
	}
	for i := range f.Steps {
		s := &f.Steps[i]
		switch {
		case i < idx && s.Status == "running":
			s.Status, s.EndedAt = "done", at
		case i < idx && s.Status == "pending":
			s.Status = "skipped"
		case i > idx && s.Status == "running":
			s.Status, s.EndedAt = "done", at
		}
	}
	f.Steps[idx].Status = "running"
	f.Steps[idx].StartedAt = at
	f.Steps[idx].EndedAt = ""
	f.UpdatedAt = at
}

// skillRan applies a run of the step skill named skill, which drives k.
// Clarify and diagnose move the steps only until a plan, implement or finish
// step has started; after that (debugging inside the implementation, say) the
// run is only noted in the history.
func (f *Flow) skillRan(k StepKey, skill, at string) {
	if (k == Clarify || k == Diagnose) && f.planningStarted() {
		change := "Vedenie použilo " + skill
		if cur := f.Current(); cur != nil {
			change += " počas " + stepGenitives[cur.Key]
		}
		f.History = append(f.History, HistoryEntry{At: at, By: "stratus", Change: change})
		f.UpdatedAt = at
		return
	}
	f.StartStep(k, "spustil sa skill superpowers:"+skill, at)
	if k == Implement && (f.Approval == nil || f.Approval.Stale) {
		f.warn(warnNoApproval)
	}
}

// planningStarted reports whether a plan, implement or finish step runs or is done.
func (f *Flow) planningStarted() bool {
	for _, s := range f.Steps {
		if (s.Key == Plan || s.Key == Implement || s.Key == Finish) && (s.Status == "running" || s.Status == "done") {
			return true
		}
	}
	return false
}

func (f *Flow) indexOf(k StepKey) int {
	for i, s := range f.Steps {
		if s.Key == k {
			return i
		}
	}
	return -1
}

// Current is the running step, or nil.
func (f *Flow) Current() *Step {
	for i := range f.Steps {
		if f.Steps[i].Status == "running" {
			return &f.Steps[i]
		}
	}
	return nil
}

// ApplyDesign records the spec file the flow follows.
func (f *Flow) ApplyDesign(path, rel, content string) {
	f.DesignPath, f.DesignRel, f.DesignContent = path, rel, content
}

// ApplyPlan records the plan file and rebuilds the task list from its
// headings, keeping the status and commits of tasks with the same index. A
// task number the plan repeats shows a warning, and so does a task without a
// difficulty level that the user has not set either.
func (f *Flow) ApplyPlan(path, rel, content string) {
	f.PlanPath, f.PlanRel, f.PlanContent = path, rel, content
	old := map[int]Task{}
	for _, t := range f.Tasks {
		old[t.Index] = t
	}
	f.Tasks = []Task{}
	parsed, dups := ParsePlanTasks(content)
	for _, pt := range parsed {
		t := Task{Index: pt.Index, Title: pt.Title, Status: "pending"}
		if o, ok := old[pt.Index]; ok && o.Status == "done" {
			t.Status, t.Commits = o.Status, o.Commits
		}
		switch override, ok := f.DifficultyOverrides[pt.Index]; {
		case ok:
			t.Difficulty, t.DifficultyBy = override, "používateľ"
		case pt.Difficulty != "":
			t.Difficulty, t.DifficultyBy = pt.Difficulty, "plan"
		default:
			t.Difficulty, t.DifficultyBy = Normal, "default"
		}
		if pt.Difficulty != "" {
			t.DifficultyReason = pt.DifficultyReason
		}
		f.Tasks = append(f.Tasks, t)
	}
	if f.hasDefaultDifficulty() {
		f.warn(warnNoDifficulty)
	} else {
		f.unwarn(warnNoDifficulty)
	}
	if f.Approval != nil {
		f.Approval.Stale = planSHA(content) != f.Approval.PlanSHA
		if f.Approval.Stale {
			f.warn(warnStaleApproval)
		} else {
			f.unwarn(warnStaleApproval)
		}
	}
	if len(f.Tasks) == 0 {
		f.warn(warnNoTasks)
	} else {
		f.unwarn(warnNoTasks)
	}
	if len(dups) > 0 {
		f.warn(warnDupTasks)
	} else {
		f.unwarn(warnDupTasks)
	}
	// Keep done tasks only the ledger knew about (above the plan's last task).
	last := 0
	for _, t := range f.Tasks {
		if t.Index > last {
			last = t.Index
		}
	}
	extra := false
	for _, o := range old {
		if o.Status == "done" && o.Index > last {
			f.Tasks = append(f.Tasks, o)
			extra = true
		}
	}
	if extra {
		sort.SliceStable(f.Tasks, func(a, b int) bool { return f.Tasks[a].Index < f.Tasks[b].Index })
	}
}

// ApplyLedger records the SDD ledger, marks the tasks it lists as done and
// takes its rulings. A done task the plan does not list is added.
func (f *Flow) ApplyLedger(path, content string, mtime int64) {
	f.LedgerPath, f.LedgerContent, f.LedgerMTime = path, content, mtime
	l := ParseLedger(content)
	if l.Valid {
		f.unwarn(warnForeignHead)
	} else {
		f.warn(warnForeignHead)
	}
	idxs := make([]int, 0, len(l.Done))
	for n := range l.Done {
		idxs = append(idxs, n)
	}
	sort.Ints(idxs)
	added := false
	for _, n := range idxs {
		i := f.taskIndexOf(n)
		if i < 0 {
			f.Tasks = append(f.Tasks, Task{Index: n, Title: fmt.Sprintf("Úloha %d", n)})
			i = len(f.Tasks) - 1
			added = true
		}
		f.Tasks[i].Status = "done"
		f.Tasks[i].Commits = l.Done[n]
	}
	if added {
		sort.SliceStable(f.Tasks, func(a, b int) bool { return f.Tasks[a].Index < f.Tasks[b].Index })
	}
	f.Rulings = l.Rulings
	if f.Rulings == nil {
		f.Rulings = []string{}
	}
}

// Approve records the user's approval of the current plan. It needs a plan with
// tasks (ErrInvalid otherwise) and conflicts with an approval that still holds
// (ErrConflict); a stale approval can be given again.
func (f *Flow) Approve(summary, at string) error {
	if f.PlanContent == "" || len(f.Tasks) == 0 {
		return fmt.Errorf("%w: approve: the flow has no plan with tasks (pass plan_path; task headings are `### Task N: <title>`)", ErrInvalid)
	}
	if f.Approval != nil && !f.Approval.Stale {
		return fmt.Errorf("%w: approve: the plan is already approved", ErrConflict)
	}
	f.Approval = &Approval{At: at, By: "používateľ", Summary: summary, PlanRel: f.PlanRel,
		PlanSHA: planSHA(f.PlanContent), Tasks: len(f.Tasks)}
	f.unwarn(warnStaleApproval)
	f.unwarn(warnNoApproval)
	f.History = append(f.History, HistoryEntry{At: at, By: "používateľ", Change: "plán schválený", Reason: summary})
	f.UpdatedAt = at
	return nil
}

// SetDifficulty sets the level of the task with plan number index (Task.Index)
// and remembers it, so re-reading the plan keeps it. An approved plan, unless
// stale, conflicts (ErrConflict); an index no task has is ErrInvalid.
func (f *Flow) SetDifficulty(index int, d Difficulty, at string) error {
	if f.Approval != nil && !f.Approval.Stale {
		return fmt.Errorf("%w: set difficulty: the plan is already approved", ErrConflict)
	}
	i := f.taskIndexOf(index)
	if i < 0 {
		return fmt.Errorf("%w: set difficulty: the plan has no task %d", ErrInvalid, index)
	}
	t := &f.Tasks[i]
	change := fmt.Sprintf("stupeň úlohy %d: %s → %s", index, t.Difficulty.Label(), d.Label())
	if f.DifficultyOverrides == nil {
		f.DifficultyOverrides = map[int]Difficulty{}
	}
	f.DifficultyOverrides[index] = d
	t.Difficulty, t.DifficultyBy = d, "používateľ"
	if f.hasDefaultDifficulty() {
		f.warn(warnNoDifficulty)
	} else {
		f.unwarn(warnNoDifficulty)
	}
	f.History = append(f.History, HistoryEntry{At: at, By: "používateľ", Change: change})
	f.UpdatedAt = at
	return nil
}

// RecordRaise notes in the history that Vedenie raised the level of a launch;
// change says what was raised and reason why.
func (f *Flow) RecordRaise(change, reason, at string) {
	f.History = append(f.History, HistoryEntry{At: at, By: "vedenie", Change: change, Reason: reason})
	f.UpdatedAt = at
}

// HandOverLead makes sessionID, a new session in the lead's tab, the lead of the flow: the
// transcript is the new session's and the old session stays among the flow's sessions. The
// plan approval is kept. It reports false, changing nothing, when sessionID already leads.
func (f *Flow) HandOverLead(sessionID, transcript, at string) bool {
	if f.LeadSession == sessionID {
		return false
	}
	f.LeadSession = sessionID
	f.LeadTranscript = transcript
	f.History = append(f.History, HistoryEntry{At: at, By: "stratus", Change: "Vedenie pokračuje v novej relácii."})
	f.UpdatedAt = at
	return true
}

// SetCoordinator replaces the coordinator info with c. The old nudge count stays. A new terminal is noted as started at at, and a new error as a failed start.
func (f *Flow) SetCoordinator(c CoordinatorInfo, at string) {
	prev := f.Coordinator
	if prev != nil {
		c.Nudges = prev.Nudges
	}
	switch {
	case c.Error != "" && (prev == nil || prev.Error != c.Error):
		f.History = append(f.History, HistoryEntry{At: at, By: "stratus", Change: "Koordinátor sa nespustil: " + c.Error})
	case c.Error == "" && c.TerminalID != "" && (prev == nil || prev.TerminalID != c.TerminalID):
		if c.StartedAt == "" {
			c.StartedAt = at
		}
		f.History = append(f.History, HistoryEntry{At: at, By: "stratus", Change: "Koordinátor spustený v záložke „" + c.Label + "“"})
	}
	f.Coordinator = &c
	f.UpdatedAt = at
}

// CoordinatorExited forgets the tab of the coordinator, whose terminal has gone, and notes it.
// Its start, session, nudges and error stay.
func (f *Flow) CoordinatorExited(at string) {
	label := f.Coordinator.Label
	f.Coordinator.TerminalID, f.Coordinator.Label = "", ""
	f.History = append(f.History, HistoryEntry{At: at, By: "stratus",
		Change: "Koordinátor skončil: záložka „" + label + "“ sa zavrela."})
	f.UpdatedAt = at
}

// MaxNudges is how many reminders in a row a flow sends without progress.
const MaxNudges = 3

// Remind decides whether the session of who (Vedeniu, Koordinátorovi) that stops now gets a
// reminder: the flow has a ledger, reminders are not off, some plan task is not complete and
// fewer than MaxNudges reminders went out since the last progress (a task newly done restarts
// the count). On yes it counts the reminder, notes it in the history and returns the text.
func (f *Flow) Remind(who, at string) (string, bool) {
	if f.LedgerPath == "" || (f.Reminders != nil && f.Reminders.Off) {
		return "", false
	}
	var open []string
	for _, t := range f.Tasks {
		if t.Status != "done" {
			open = append(open, strconv.Itoa(t.Index))
		}
	}
	if len(open) == 0 {
		return "", false
	}
	if f.Reminders == nil {
		f.Reminders = &Reminders{}
	}
	done := f.DoneTasks()
	if done > f.Reminders.Done {
		f.Reminders.Count = 0
	}
	if f.Reminders.Count >= MaxNudges {
		return "", false
	}
	f.Reminders.Count++
	f.Reminders.Done = done
	f.History = append(f.History, HistoryEntry{At: at, By: "stratus",
		Change: fmt.Sprintf("Pripomienka %s (%d/%d)", who, f.Reminders.Count, MaxNudges)})
	f.UpdatedAt = at
	return "Realizácia ešte nie je hotová: chýbajú úlohy " + strings.Join(open, ", ") +
		". Pokračuj podľa záznamu SDD. Otvorené body rozhodni sám a rozhodnutie zapíš do záznamu; cez AskUserQuestion sa pýtaj len pred nevratným krokom, zlúčením, pushom alebo nasadením." +
		" Ak ťa používateľ požiadal prestať, skonči bez ďalšej práce.", true
}

// Limits of the verification run.
const (
	// MaxVerifyFailures is how many failing runs in a row block a stop; then the stop passes.
	MaxVerifyFailures = 3
	// MaxVerifyTail is how many characters of a failing run's output the flow keeps.
	MaxVerifyTail = 2000
)

// VerifyDue says whether a stop is to run the verify command: the flow has a ledger, every plan
// task is done, and the command has not passed yet nor failed MaxVerifyFailures times in a row.
func (f *Flow) VerifyDue() bool {
	if f.LedgerPath == "" || len(f.Tasks) == 0 || f.DoneTasks() != len(f.Tasks) {
		return false
	}
	return f.Verify == nil || (f.Verify.Status == "failed" && f.Verify.Failures < MaxVerifyFailures)
}

// RecordVerify stores the result of a verify run and notes it in the history. A pass clears the
// failures; a failure counts and keeps the last MaxVerifyTail characters of the output.
func (f *Flow) RecordVerify(ok bool, tail, at string) {
	if ok {
		f.Verify = &Verify{Status: "passed", At: at}
		f.History = append(f.History, HistoryEntry{At: at, By: "stratus", Change: "Overenie prešlo."})
		f.UpdatedAt = at
		return
	}
	failures := 1
	if f.Verify != nil && f.Verify.Status == "failed" {
		failures = f.Verify.Failures + 1
	}
	if r := []rune(tail); len(r) > MaxVerifyTail {
		tail = string(r[len(r)-MaxVerifyTail:])
	}
	f.Verify = &Verify{Status: "failed", Failures: failures, At: at, Tail: tail}
	f.History = append(f.History, HistoryEntry{At: at, By: "stratus",
		Change: fmt.Sprintf("Overenie zlyhalo (%d/%d).", failures, MaxVerifyFailures)})
	f.UpdatedAt = at
}

// SetRemindersOff switches the reminders at a stop off or on and notes it as the user's choice.
func (f *Flow) SetRemindersOff(off bool, at string) {
	if f.Reminders == nil {
		f.Reminders = &Reminders{}
	}
	f.Reminders.Off = off
	change := "Pripomienky zapnuté."
	if off {
		change = "Pripomienky vypnuté."
	}
	f.History = append(f.History, HistoryEntry{At: at, By: "user", Change: change})
	f.UpdatedAt = at
}

// SetWorktree records the checkout the coordinator prepared for the flow.
func (f *Flow) SetWorktree(dir, branch, at string) {
	f.Worktree, f.Branch = dir, branch
	f.History = append(f.History, HistoryEntry{At: at, By: "stratus",
		Change: "Worktree pripravený: " + dir + " (vetva " + branch + ")"})
	f.UpdatedAt = at
}

// planSHA is the hex sha256 of plan content.
func planSHA(content string) string {
	sum := sha256.Sum256([]byte(content))
	return hex.EncodeToString(sum[:])
}

// hasDefaultDifficulty reports whether a task fell back to the default level.
func (f *Flow) hasDefaultDifficulty() bool {
	for _, t := range f.Tasks {
		if t.DifficultyBy == "default" {
			return true
		}
	}
	return false
}

func (f *Flow) taskIndexOf(n int) int {
	for i, t := range f.Tasks {
		if t.Index == n {
			return i
		}
	}
	return -1
}

func (f *Flow) warn(w string) {
	for _, x := range f.Warnings {
		if x == w {
			return
		}
	}
	f.Warnings = append(f.Warnings, w)
}

func (f *Flow) unwarn(w string) {
	kept := []string{}
	for _, x := range f.Warnings {
		if x != w {
			kept = append(kept, x)
		}
	}
	f.Warnings = kept
}

// LedgerGone finishes the running implement step: the executor deletes its
// workspace after a clean final review.
func (f *Flow) LedgerGone(at string) {
	if i := f.indexOf(Implement); i >= 0 && f.Steps[i].Status == "running" {
		f.Steps[i].Status, f.Steps[i].EndedAt = "done", at
		f.UpdatedAt = at
	}
}

// End closes the flow. Pending steps are skipped; running steps finish when
// status is "done" and stay running when the flow is abandoned, which shows
// where it stopped. It does nothing once the flow has ended.
func (f *Flow) End(status, outcome, at string) {
	if f.Status != "running" {
		return
	}
	for i := range f.Steps {
		s := &f.Steps[i]
		switch {
		case s.Status == "pending":
			s.Status = "skipped"
		case s.Status == "running" && status == "done":
			s.Status, s.EndedAt = "done", at
		}
	}
	f.Status, f.Outcome, f.EndedAt, f.UpdatedAt = status, outcome, at, at
}

// DoneTasks counts the tasks marked done.
func (f *Flow) DoneTasks() int {
	n := 0
	for _, t := range f.Tasks {
		if t.Status == "done" {
			n++
		}
	}
	return n
}
