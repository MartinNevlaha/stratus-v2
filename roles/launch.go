package roles

import (
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"github.com/MartinNevlaha/stratus-v2/flow"
)

// Marker is what the "Stratus: …" line of a role agent's prompt says: the plan
// tasks the agent works on, or a difficulty, or that it is the final review, and
// optionally why the level was raised.
type Marker struct {
	Tasks      []int
	Difficulty flow.Difficulty
	Final      bool
	Raise      string
}

// ErrNoMarker means the prompt has no "Stratus: …" line.
var ErrNoMarker = errors.New("no Stratus line")

var (
	markerLine = regexp.MustCompile(`(?im)^[ \t]*stratus[ \t]*:(.*)$`)
	raisePart  = regexp.MustCompile(`(?i)(?:^|[;\s])raise\s*:(.*)$`)
	taskPart   = regexp.MustCompile(`(?i)^tasks?\s+(.+)$`)
	levelPart  = regexp.MustCompile(`(?i)^difficulty\s+(.+)$`)
)

// ParseMarker reads the first "Stratus: …" line of prompt. The line holds one of
// "task N", "tasks N, M", "difficulty <level>" or "final", and may end in
// "; raise: <reason>". A prompt without the line gives ErrNoMarker; a line that
// does not parse gives an error that is a Slovak sentence.
func ParseMarker(prompt string) (Marker, error) {
	m := markerLine.FindStringSubmatch(prompt)
	if m == nil {
		return Marker{}, ErrNoMarker
	}
	body := strings.TrimSpace(m[1])
	var out Marker
	if r := raisePart.FindStringSubmatchIndex(body); r != nil {
		out.Raise = strings.TrimSpace(body[r[2]:r[3]])
		if out.Raise == "" {
			return Marker{}, errors.New("Za „raise:“ chýba dôvod zvýšenia stupňa.")
		}
		body = strings.TrimSpace(body[:r[0]])
	}
	kinds := 0
	for _, part := range strings.Split(body, ";") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		kinds++
		switch {
		case strings.EqualFold(part, "final"):
			out.Final = true
		case taskPart.MatchString(part):
			tasks, err := parseTasks(taskPart.FindStringSubmatch(part)[1])
			if err != nil {
				return Marker{}, err
			}
			out.Tasks = tasks
		case levelPart.MatchString(part):
			word := levelPart.FindStringSubmatch(part)[1]
			d, ok := flow.ParseDifficulty(word)
			if !ok {
				return Marker{}, fmt.Errorf("Stupeň „%s“ nepoznám; použi simple, normal alebo hard.", strings.TrimSpace(word))
			}
			out.Difficulty = d
		default:
			return Marker{}, fmt.Errorf("Riadku „Stratus: %s“ nerozumiem; použi „task N“, „difficulty <stupeň>“ alebo „final“.", body)
		}
	}
	switch {
	case kinds == 0:
		return Marker{}, errors.New("Riadok Stratus nehovorí ani úlohu, ani stupeň, ani záverečnú kontrolu.")
	case kinds > 1:
		return Marker{}, errors.New("Riadok Stratus má uvádzať len jedno z úloh, stupňa a záverečnej kontroly.")
	}
	return out, nil
}

// parseTasks reads plan task numbers separated by commas or spaces.
func parseTasks(list string) ([]int, error) {
	var tasks []int
	for _, word := range strings.FieldsFunc(list, func(r rune) bool { return r == ',' || r == ' ' || r == '\t' }) {
		n, err := strconv.Atoi(word)
		if err != nil || n < 1 {
			return nil, fmt.Errorf("Číslo úlohy „%s“ nie je kladné celé číslo.", word)
		}
		dup := false
		for _, have := range tasks {
			dup = dup || have == n
		}
		if !dup {
			tasks = append(tasks, n)
		}
	}
	if len(tasks) == 0 {
		return nil, errors.New("Za „task“ chýba číslo úlohy.")
	}
	return tasks, nil
}

// FlowView is what Check needs to know of the session's flow. Its zero value is
// "no running flow".
type FlowView struct {
	Running, Approved, Stale bool
	Current                  flow.StepKey
	Tasks                    map[int]flow.Difficulty
}

// ViewOf summarizes f for Check; a nil flow is the zero view.
func ViewOf(f *flow.Flow) FlowView {
	if f == nil {
		return FlowView{}
	}
	v := FlowView{Running: f.Status == "running", Tasks: make(map[int]flow.Difficulty, len(f.Tasks))}
	if f.Approval != nil {
		v.Approved, v.Stale = true, f.Approval.Stale
	}
	if c := f.Current(); c != nil {
		v.Current = c.Key
	}
	for _, t := range f.Tasks {
		v.Tasks[t.Index] = t.Difficulty
	}
	return v
}

// Launch is one launch of a role agent: its role and the model, effort and
// prompt it is called with.
type Launch struct {
	Role                  Role
	Model, Effort, Prompt string
}

// Verdict is the answer of Check. On a launch that passed the marker checks, Tasks,
// Final, Difficulty (after a raise), From (before it) and Model and Effort (what
// the table expects) say what was found; Raised is the reason of a raise that took
// effect, empty when the level did not change.
type Verdict struct {
	Allow            bool
	Reason           string
	Tasks            []int
	Final            bool
	Difficulty, From flow.Difficulty
	Raised           string
	Model, Effort    string
}

var difficultyOrder = []flow.Difficulty{flow.Simple, flow.Normal, flow.Hard}

func rank(d flow.Difficulty) int {
	for i, o := range difficultyOrder {
		if o == d {
			return i
		}
	}
	return 0
}

// Check decides whether a launch of a role agent may go ahead: its prompt must
// carry a Stratus line, the line must fit the flow, and the model and effort must
// be what the table sets for the role and the difficulty.
func Check(t Table, in Launch, fv FlowView) Verdict {
	deny := func(reason string) Verdict { return Verdict{Reason: reason} }
	label := in.Role.Label()
	m, err := ParseMarker(in.Prompt)
	if err != nil {
		reason := label + ": do promptu pridaj jeden riadok pre Stratus, napríklad „Stratus: task 6“ (úloha zo schváleného plánu), „Stratus: difficulty normal“ (mimo Realizácie) alebo „Stratus: final“ (záverečná kontrola)."
		if !errors.Is(err, ErrNoMarker) {
			reason += " " + err.Error()
		}
		return deny(reason)
	}
	approved := fv.Running && fv.Approved && !fv.Stale
	if in.Role == Implement && !approved {
		return deny("Implementácia beží len vo flow so schváleným plánom. Malú zmenu urob priamo, väčšiu najprv naplánuj a nechaj schváliť cez flow_approve.")
	}
	var d flow.Difficulty
	switch {
	case len(m.Tasks) > 0:
		if !approved {
			return deny("Úlohy z plánu sa dajú uviesť až po schválení plánu.")
		}
		for _, n := range m.Tasks {
			td, ok := fv.Tasks[n]
			if !ok {
				return deny(fmt.Sprintf("Úloha %d v schválenom pláne nie je.", n))
			}
			if rank(td) >= rank(d) {
				d = td
			}
		}
	case m.Final:
		d = flow.Hard
	default:
		if fv.Running && fv.Current == flow.Implement {
			return deny("V Realizácii uveď číslo úlohy („Stratus: task N“); stupeň sa vezme zo schváleného plánu.")
		}
		d = m.Difficulty
	}
	v := Verdict{Tasks: m.Tasks, Final: m.Final, Difficulty: d, From: d}
	if m.Raise != "" && d != flow.Hard {
		v.Difficulty, v.Raised = difficultyOrder[rank(d)+1], m.Raise
	}
	want := t.For(in.Role, v.Difficulty)
	v.Model, v.Effort = want.Model, want.Effort
	if in.Model == want.Model && in.Effort == want.Effort {
		v.Allow = true
		return v
	}
	var b strings.Builder
	dl := v.Difficulty.Label()
	switch {
	case len(m.Tasks) == 1:
		fmt.Fprintf(&b, "%s, úloha %d je %s: ", label, m.Tasks[0], dl)
	case len(m.Tasks) > 1:
		nums := make([]string, len(m.Tasks))
		for i, n := range m.Tasks {
			nums[i] = strconv.Itoa(n)
		}
		fmt.Fprintf(&b, "%s, úlohy %s (najťažšia je %s): ", label, strings.Join(nums, ", "), dl)
	case m.Final:
		fmt.Fprintf(&b, "%s, záverečná kontrola je náročná: ", label)
	default:
		fmt.Fprintf(&b, "%s, stupeň %s: ", label, dl)
	}
	fmt.Fprintf(&b, "model %s", want.Model)
	if want.Effort != "" {
		fmt.Fprintf(&b, ", úroveň %s", want.Effort)
	}
	b.WriteString(".")
	if v.Raised != "" {
		b.WriteString(" Stupeň je zvýšený o jeden.")
	}
	if want.Effort == "" {
		fmt.Fprintf(&b, ` Zavolaj agenta s model: "%s" bez effort.`, want.Model)
	} else {
		fmt.Fprintf(&b, ` Zavolaj agenta s model: "%s" a effort: "%s".`, want.Model, want.Effort)
	}
	v.Reason = b.String()
	return v
}
