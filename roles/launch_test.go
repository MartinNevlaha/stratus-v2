package roles

import (
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/MartinNevlaha/stratus-v2/flow"
)

func TestParseMarker(t *testing.T) {
	cases := []struct {
		name   string
		prompt string
		want   Marker
	}{
		{"tasks", "Urob to.\nStratus: tasks 3,4\nDíky", Marker{Tasks: []int{3, 4}}},
		{"task with raise", "stratus: TASK 6 ; raise: BLOCKED twice", Marker{Tasks: []int{6}, Raise: "BLOCKED twice"}},
		{"difficulty word", "Stratus: difficulty náročná", Marker{Difficulty: flow.Hard}},
		{"difficulty key", "  Stratus: difficulty normal  ", Marker{Difficulty: flow.Normal}},
		{"final", "Stratus: final", Marker{Final: true}},
		{"tasks with spaces", "Stratus: tasks 3, 4 5", Marker{Tasks: []int{3, 4, 5}}},
		{"duplicate task", "Stratus: tasks 3,3", Marker{Tasks: []int{3}}},
		{"first line wins", "Stratus: task 1\nStratus: task 2", Marker{Tasks: []int{1}}},
		{"final with raise", "Stratus: final; raise: flaky", Marker{Final: true, Raise: "flaky"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, err := ParseMarker(c.prompt)
			if err != nil {
				t.Fatalf("ParseMarker(%q): %v", c.prompt, err)
			}
			if !reflect.DeepEqual(got, c.want) {
				t.Errorf("ParseMarker(%q) = %+v, want %+v", c.prompt, got, c.want)
			}
		})
	}
}

func TestParseMarker_NoLine(t *testing.T) {
	for _, p := range []string{"", "no marker here", "see the Stratus: task 6 note", "Stratus task 6"} {
		if _, err := ParseMarker(p); !errors.Is(err, ErrNoMarker) {
			t.Errorf("ParseMarker(%q) err = %v, want ErrNoMarker", p, err)
		}
	}
}

func TestParseMarker_Errors(t *testing.T) {
	for _, p := range []string{
		"Stratus: task six",
		"Stratus: task 0",
		"Stratus: task",
		"Stratus: tasks 3,x",
		"Stratus: difficulty enormous",
		"Stratus: difficulty",
		"Stratus: raise: why",
		"Stratus: task 6; raise:",
		"Stratus: task 6; raise:   ",
		"Stratus: task 6; final",
		"Stratus: final; difficulty hard",
		"Stratus:",
		"Stratus: banana",
	} {
		_, err := ParseMarker(p)
		if err == nil || errors.Is(err, ErrNoMarker) {
			t.Errorf("ParseMarker(%q) err = %v, want a parse error", p, err)
		}
	}
}

// approved is a running flow with an approved plan of tasks 3 (simple), 4 (hard)
// and 6 (hard), on the step current.
func approved(current flow.StepKey) FlowView {
	return FlowView{Running: true, Approved: true, Current: current,
		Tasks: map[int]flow.Difficulty{3: flow.Simple, 4: flow.Hard, 6: flow.Hard}}
}

const noMarkerReason = "Implementácia: do promptu pridaj jeden riadok pre Stratus, napríklad „Stratus: task 6“ (úloha zo schváleného plánu), „Stratus: difficulty normal“ (mimo Realizácie) alebo „Stratus: final“ (záverečná kontrola)."

func TestCheck_NoMarkerDenies(t *testing.T) {
	v := Check(Default(), Launch{Role: Implement, Model: "sonnet", Effort: "high", Prompt: "do it"}, approved(flow.Implement))
	if v.Allow || v.Reason != noMarkerReason {
		t.Errorf("verdict = %+v", v)
	}
}

func TestCheck_BadMarkerAppendsDetail(t *testing.T) {
	v := Check(Default(), Launch{Role: Implement, Prompt: "Stratus: task six"}, approved(flow.Implement))
	if v.Allow || !strings.HasPrefix(v.Reason, noMarkerReason+" ") || len(v.Reason) <= len(noMarkerReason)+1 {
		t.Errorf("reason = %q", v.Reason)
	}
}

func TestCheck_ImplementNeedsApprovedFlow(t *testing.T) {
	const want = "Implementácia beží len vo flow so schváleným plánom. Malú zmenu urob priamo, väčšiu najprv naplánuj a nechaj schváliť cez flow_approve."
	stale := approved(flow.Implement)
	stale.Stale = true
	unapproved := approved(flow.Implement)
	unapproved.Approved = false
	for name, fv := range map[string]FlowView{"no flow": {}, "unapproved": unapproved, "stale": stale} {
		v := Check(Default(), Launch{Role: Implement, Model: "sonnet", Effort: "high", Prompt: "Stratus: task 6"}, fv)
		if v.Allow || v.Reason != want {
			t.Errorf("%s: verdict = %+v", name, v)
		}
	}
}

func TestCheck_SpecExample(t *testing.T) {
	v := Check(Default(), Launch{Role: Implement, Model: "sonnet", Effort: "medium", Prompt: "Stratus: task 6"}, approved(flow.Implement))
	const want = `Implementácia, úloha 6 je náročná: model sonnet, úroveň high. Zavolaj agenta s model: "sonnet" a effort: "high".`
	if v.Allow || v.Reason != want {
		t.Fatalf("verdict = %+v", v)
	}
	if v.Difficulty != flow.Hard || v.Model != "sonnet" || v.Effort != "high" || !reflect.DeepEqual(v.Tasks, []int{6}) {
		t.Errorf("verdict fields = %+v", v)
	}
}

func TestCheck_MatchingLaunchAllows(t *testing.T) {
	v := Check(Default(), Launch{Role: Implement, Model: "sonnet", Effort: "high", Prompt: "Stratus: task 6"}, approved(flow.Implement))
	if !v.Allow || v.Reason != "" || v.Difficulty != flow.Hard || v.From != flow.Hard || v.Raised != "" {
		t.Errorf("verdict = %+v", v)
	}
}

func TestCheck_StaleApprovalDeniesTaskLine(t *testing.T) {
	const want = "Úlohy z plánu sa dajú uviesť až po schválení plánu."
	stale := approved(flow.Plan)
	stale.Stale = true
	unapproved := approved(flow.Plan)
	unapproved.Approved = false
	for name, fv := range map[string]FlowView{"no flow": {}, "unapproved": unapproved, "stale": stale} {
		v := Check(Default(), Launch{Role: Review, Model: "opus", Effort: "high", Prompt: "Stratus: task 6"}, fv)
		if v.Allow || v.Reason != want {
			t.Errorf("%s: verdict = %+v", name, v)
		}
	}
}

func TestCheck_UnknownTaskDenies(t *testing.T) {
	v := Check(Default(), Launch{Role: Review, Model: "opus", Effort: "high", Prompt: "Stratus: tasks 3, 9"}, approved(flow.Implement))
	if v.Allow || v.Reason != "Úloha 9 v schválenom pláne nie je." {
		t.Errorf("verdict = %+v", v)
	}
}

func TestCheck_BatchTakesHardest(t *testing.T) {
	v := Check(Default(), Launch{Role: Implement, Model: "sonnet", Effort: "low", Prompt: "Stratus: tasks 3,4"}, approved(flow.Implement))
	const want = `Implementácia, úlohy 3, 4 (najťažšia je náročná): model sonnet, úroveň high. Zavolaj agenta s model: "sonnet" a effort: "high".`
	if v.Allow || v.Difficulty != flow.Hard || v.Reason != want {
		t.Errorf("verdict = %+v", v)
	}
}

func TestCheck_DifficultyLineInRealizaciaDenies(t *testing.T) {
	const want = "V Realizácii uveď číslo úlohy („Stratus: task N“); stupeň sa vezme zo schváleného plánu."
	v := Check(Default(), Launch{Role: Review, Model: "opus", Effort: "high", Prompt: "Stratus: difficulty hard"}, approved(flow.Implement))
	if v.Allow || v.Reason != want {
		t.Errorf("verdict = %+v", v)
	}
}

func TestCheck_ReviewWithDifficultyOutsideRealizacia(t *testing.T) {
	v := Check(Default(), Launch{Role: Review, Model: "opus", Effort: "high", Prompt: "Stratus: difficulty hard"}, FlowView{})
	if !v.Allow || v.Difficulty != flow.Hard {
		t.Errorf("verdict = %+v", v)
	}
}

func TestCheck_DifficultyLineWrongModel(t *testing.T) {
	v := Check(Default(), Launch{Role: Review, Model: "opus", Effort: "low", Prompt: "Stratus: difficulty hard"}, FlowView{})
	const want = `Kontrola, stupeň náročná: model opus, úroveň high. Zavolaj agenta s model: "opus" a effort: "high".`
	if v.Allow || v.Reason != want {
		t.Errorf("verdict = %+v", v)
	}
}

func TestCheck_FinalIsHard(t *testing.T) {
	v := Check(Default(), Launch{Role: Review, Model: "opus", Effort: "low", Prompt: "Stratus: final"}, approved(flow.Implement))
	const want = `Kontrola, záverečná kontrola je náročná: model opus, úroveň high. Zavolaj agenta s model: "opus" a effort: "high".`
	if v.Allow || v.Difficulty != flow.Hard || v.Reason != want {
		t.Errorf("verdict = %+v", v)
	}
	if v := Check(Default(), Launch{Role: Review, Model: "opus", Effort: "high", Prompt: "Stratus: final"}, FlowView{}); !v.Allow || !v.Final {
		t.Errorf("final without a flow = %+v", v)
	}
}

func TestCheck_RaiseGoesOneLevelUp(t *testing.T) {
	prompt := "Stratus: task 3; raise: BLOCKED twice"
	v := Check(Default(), Launch{Role: Implement, Model: "sonnet", Effort: "low", Prompt: prompt}, approved(flow.Implement))
	const want = `Implementácia, úloha 3 je bežná: model sonnet, úroveň medium. Stupeň je zvýšený o jeden. Zavolaj agenta s model: "sonnet" a effort: "medium".`
	if v.Allow || v.Reason != want || v.From != flow.Simple || v.Difficulty != flow.Normal || v.Raised != "BLOCKED twice" {
		t.Fatalf("verdict = %+v", v)
	}
	v = Check(Default(), Launch{Role: Implement, Model: "sonnet", Effort: "medium", Prompt: prompt}, approved(flow.Implement))
	if !v.Allow || v.Raised != "BLOCKED twice" || v.From != flow.Simple || v.Difficulty != flow.Normal {
		t.Errorf("matching raised launch = %+v", v)
	}
}

func TestCheck_RaiseCapsAtHard(t *testing.T) {
	v := Check(Default(), Launch{Role: Implement, Model: "sonnet", Effort: "high", Prompt: "Stratus: task 6; raise: still failing"}, approved(flow.Implement))
	if !v.Allow || v.Difficulty != flow.Hard || v.From != flow.Hard || v.Raised != "" {
		t.Errorf("verdict = %+v", v)
	}
}

func TestCheck_EmptyEffortReason(t *testing.T) {
	tbl := Default()
	tbl.Agents[Review][flow.Hard] = Setting{Model: "haiku"}
	v := Check(tbl, Launch{Role: Review, Model: "opus", Effort: "high", Prompt: "Stratus: final"}, FlowView{})
	const want = `Kontrola, záverečná kontrola je náročná: model haiku. Zavolaj agenta s model: "haiku" bez effort.`
	if v.Allow || v.Reason != want {
		t.Errorf("verdict = %+v", v)
	}
}

func TestViewOf(t *testing.T) {
	if got := ViewOf(nil); !reflect.DeepEqual(got, FlowView{}) {
		t.Errorf("ViewOf(nil) = %+v", got)
	}
	f := &flow.Flow{
		Status:   "running",
		Steps:    []flow.Step{{Key: flow.Plan, Status: "done"}, {Key: flow.Implement, Status: "running"}},
		Tasks:    []flow.Task{{Index: 3, Difficulty: flow.Simple}, {Index: 4, Difficulty: flow.Hard}},
		Approval: &flow.Approval{Stale: true},
	}
	want := FlowView{Running: true, Approved: true, Stale: true, Current: flow.Implement,
		Tasks: map[int]flow.Difficulty{3: flow.Simple, 4: flow.Hard}}
	if got := ViewOf(f); !reflect.DeepEqual(got, want) {
		t.Errorf("ViewOf = %+v, want %+v", got, want)
	}
	f.Status, f.Approval, f.Steps = "done", nil, nil
	if got := ViewOf(f); got.Running || got.Approved || got.Current != "" {
		t.Errorf("ended flow view = %+v", got)
	}
}
