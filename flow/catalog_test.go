package flow

import "testing"

func TestStepForSkill_MapsEveryCatalogSkill(t *testing.T) {
	cases := map[string]StepKey{
		"brainstorming":                  Clarify,
		"systematic-debugging":           Diagnose,
		"writing-plans":                  Plan,
		"subagent-driven-development":    Implement,
		"executing-plans":                Implement,
		"finishing-a-development-branch": Finish,
	}
	for name, want := range cases {
		for _, skill := range []string{name, "superpowers:" + name} {
			got, ok := StepForSkill(skill)
			if !ok || got != want {
				t.Errorf("StepForSkill(%q) = %q, %v; want %q, true", skill, got, ok, want)
			}
		}
	}
	if k, ok := StepForSkill("superpowers:test-driven-development"); ok {
		t.Errorf("test-driven-development must not map to a step, got %q", k)
	}
}

func TestStepLabel_Slovak(t *testing.T) {
	cases := map[StepKey]string{
		Clarify:   "Ujasnenie",
		Diagnose:  "Príčina",
		Plan:      "Plán",
		Implement: "Realizácia",
		Finish:    "Zlúčenie",
	}
	for k, want := range cases {
		if got := k.Label(); got != want {
			t.Errorf("%q.Label() = %q; want %q", k, got, want)
		}
	}
}

func TestParseStep_KnownAndUnknown(t *testing.T) {
	if k, ok := ParseStep("implement"); !ok || k != Implement {
		t.Errorf("ParseStep(implement) = %q, %v", k, ok)
	}
	if _, ok := ParseStep("verify"); ok {
		t.Error("ParseStep(verify) should be false")
	}
}

func TestStepGenitives_CoverEveryStep(t *testing.T) {
	for k := range stepLabels {
		if stepGenitives[k] == "" {
			t.Errorf("step %q has no genitive label", k)
		}
	}
}
