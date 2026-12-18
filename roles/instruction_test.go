package roles

import (
	"strings"
	"testing"

	"github.com/MartinNevlaha/stratus-v2/flow"
)

// wantInstruction is the instruction for the default table, verbatim.
const wantInstruction = `Agenti rolí Stratusu: navrh-a-plan (Návrh a plán), diagnostika (Diagnostika), implementacia (Implementácia) a kontrola (Kontrola). Keď skill Superpowers spúšťa agenta general-purpose, použi namiesto neho agenta roly: implementer je implementacia, kontrola úlohy aj opakovaná kontrola je kontrola, záverečná kontrola je kontrola a jej oprava implementacia.
Pri každom spustení agenta roly zadaj model a effort z tabuľky a do promptu daj jeden riadok pre Stratus:
- „Stratus: task 6“ pre úlohu zo schváleného plánu, pri dávke „Stratus: tasks 3, 4“; stupeň sa vezme z plánu,
- „Stratus: final“ pre záverečnú kontrolu celej vetvy a opravu jej nálezov (náročná),
- „Stratus: difficulty normal“ pre prácu mimo Realizácie, napríklad Diagnostiku príčiny,
- „; raise: dôvod“ na konci riadku, keď treba silnejší model (4. a 5. kolo opráv alebo BLOCKED); stupeň sa zvýši o jeden.
Implementácia beží vo flow so schváleným plánom. Kontrola nezapisuje, Diagnostika zapisuje vo svojej kópii projektu (daj jej v prompte commit, z ktorého má vychádzať) a Návrh a plán do docs/. Push, zlúčenie a nasadenie schvaľuje používateľ.
Tabuľka (rola: jednoduchá | bežná | náročná):
Návrh a plán: fable/low | fable/medium | fable/high
Diagnostika: opus/low | opus/medium | fable/high
Implementácia: sonnet/low | sonnet/medium | sonnet/high
Kontrola: opus/low | opus/medium | opus/high`

func TestRolesInstruction_DefaultTable(t *testing.T) {
	if got := Instruction(Default()); got != wantInstruction {
		t.Fatalf("Instruction(Default()) =\n%s\nwant\n%s", got, wantInstruction)
	}
}

func TestRolesInstruction_ProjectOverride(t *testing.T) {
	project := Table{Agents: map[Role]map[flow.Difficulty]Setting{
		Implement: {flow.Hard: {Model: "sonnet", Effort: "max"}},
	}}
	eff, _ := Effective(Table{}, project)
	got := Instruction(eff)
	if want := "Implementácia: sonnet/low | sonnet/medium | sonnet/max"; !strings.Contains(got, want) {
		t.Errorf("Instruction lacks %q:\n%s", want, got)
	}
}

func TestRolesInstruction_EmptyEffortShowsModelAlone(t *testing.T) {
	tbl := Default()
	tbl.Agents[Review][flow.Simple] = Setting{Model: "haiku"}
	if want := "Kontrola: haiku | opus/medium | opus/high"; !strings.Contains(Instruction(tbl), want) {
		t.Errorf("Instruction lacks %q:\n%s", want, Instruction(tbl))
	}
}

func TestRolesInstruction_NoShouting(t *testing.T) {
	got := Instruction(Default())
	for _, loud := range []string{"MUSÍŠ", "NIKDY", "MUST", "NEVER"} {
		if strings.Contains(got, loud) {
			t.Errorf("instruction contains %q", loud)
		}
	}
}
