// Package flow is the pure-Go model of the flow Stratus follows from Superpowers
// skills and files: the step catalogue and tolerant readers of Superpowers
// specs, plans and ledgers. Only the Tracker does I/O: it reads the files
// hooks report and keeps flows in a Store.
package flow

import "strings"

// StepKey names one step of the flow.
type StepKey string

const (
	Clarify   StepKey = "clarify"
	Diagnose  StepKey = "diagnose"
	Plan      StepKey = "plan"
	Implement StepKey = "implement"
	Finish    StepKey = "finish"
)

// VerifiedSuperpowers lists the Superpowers versions Stratus is verified with.
var VerifiedSuperpowers = []string{"7.0.2", "7.1.0"}

var stepLabels = map[StepKey]string{
	Clarify:   "Ujasnenie",
	Diagnose:  "Príčina",
	Plan:      "Plán",
	Implement: "Realizácia",
	Finish:    "Zlúčenie",
}

// stepGenitives are the labels in the genitive, as in „počas Realizácie“.
var stepGenitives = map[StepKey]string{
	Clarify:   "Ujasnenia",
	Diagnose:  "Príčiny",
	Plan:      "Plánu",
	Implement: "Realizácie",
	Finish:    "Zlúčenia",
}

var skillSteps = map[string]StepKey{
	"brainstorming":                  Clarify,
	"systematic-debugging":           Diagnose,
	"writing-plans":                  Plan,
	"subagent-driven-development":    Implement,
	"executing-plans":                Implement,
	"finishing-a-development-branch": Finish,
}

// StepForSkill maps a Superpowers skill, prefixed ("superpowers:<name>") or
// bare, to the step it drives.
func StepForSkill(skill string) (StepKey, bool) {
	k, ok := skillSteps[strings.TrimPrefix(skill, "superpowers:")]
	return k, ok
}

// ParseStep converts a stored step key back to a StepKey.
func ParseStep(s string) (StepKey, bool) {
	k := StepKey(s)
	_, ok := stepLabels[k]
	return k, ok
}

// Label is the Slovak name of the step shown in the UI.
func (k StepKey) Label() string {
	return stepLabels[k]
}

// Difficulty is how demanding a plan task is. It picks the model for the task.
type Difficulty string

const (
	Simple Difficulty = "simple"
	Normal Difficulty = "normal"
	Hard   Difficulty = "hard"
)

var difficultyLabels = map[Difficulty]string{
	Simple: "jednoduchá",
	Normal: "bežná",
	Hard:   "náročná",
}

// difficultyWords maps the words a plan may use, lower case and without
// diacritics, to the level.
var difficultyWords = map[string]Difficulty{
	"jednoducha": Simple, "simple": Simple, "easy": Simple,
	"bezna": Normal, "normal": Normal, "standard": Normal, "medium": Normal,
	"narocna": Hard, "hard": Hard, "complex": Hard, "difficult": Hard,
}

// diacriticFolder drops the diacritics of the Slovak (and Czech) letters.
var diacriticFolder = strings.NewReplacer(
	"á", "a", "ä", "a", "č", "c", "ď", "d", "é", "e", "ě", "e", "í", "i",
	"ĺ", "l", "ľ", "l", "ň", "n", "ó", "o", "ô", "o", "ŕ", "r", "ř", "r",
	"š", "s", "ť", "t", "ú", "u", "ů", "u", "ý", "y", "ž", "z",
)

// ParseDifficulty reads a level word of a plan, ignoring case and diacritics.
func ParseDifficulty(word string) (Difficulty, bool) {
	d, ok := difficultyWords[diacriticFolder.Replace(strings.ToLower(strings.TrimSpace(word)))]
	return d, ok
}

// Label is the Slovak name of the level shown in the UI.
func (d Difficulty) Label() string {
	return difficultyLabels[d]
}
