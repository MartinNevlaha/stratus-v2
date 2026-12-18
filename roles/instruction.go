package roles

import (
	"fmt"
	"strings"
)

// instructionHead and instructionTail wrap the generated table rows: the agents,
// the launch line and the rules of the roles, as every session reads them.
const instructionHead = `Agenti rolí Stratusu: navrh-a-plan (Návrh a plán), diagnostika (Diagnostika), implementacia (Implementácia) a kontrola (Kontrola). Keď skill Superpowers spúšťa agenta general-purpose, použi namiesto neho agenta roly: implementer je implementacia, kontrola úlohy aj opakovaná kontrola je kontrola, záverečná kontrola je kontrola a jej oprava implementacia.
Pri každom spustení agenta roly zadaj model a effort z tabuľky a do promptu daj jeden riadok pre Stratus:
- „Stratus: task 6“ pre úlohu zo schváleného plánu, pri dávke „Stratus: tasks 3, 4“; stupeň sa vezme z plánu,
- „Stratus: final“ pre záverečnú kontrolu celej vetvy a opravu jej nálezov (náročná),
- „Stratus: difficulty normal“ pre prácu mimo Realizácie, napríklad Diagnostiku príčiny,
- „; raise: dôvod“ na konci riadku, keď treba silnejší model (4. a 5. kolo opráv alebo BLOCKED); stupeň sa zvýši o jeden.
Implementácia beží vo flow so schváleným plánom. Kontrola nezapisuje, Diagnostika zapisuje vo svojej kópii projektu (daj jej v prompte commit, z ktorého má vychádzať) a Návrh a plán do docs/. Push, zlúčenie a nasadenie schvaľuje používateľ.
Tabuľka (rola: jednoduchá | bežná | náročná):`

// LeadNote tells a session other than the Koordinátor who carries out an approved plan.
const LeadNote = "Schválený plán realizuješ sám. Koordinátor v novej záložke beží, len keď si ho používateľ vypýta; vtedy plán realizuje on a výsledok ti pošle správou."

// Instruction is the text every session gets about the role agents: which agents
// exist, the launch line they need and the model and effort of each cell of t.
func Instruction(t Table) string {
	lines := []string{instructionHead}
	for _, r := range AgentRoles {
		cells := make([]string, len(difficulties))
		for i, d := range difficulties {
			s := t.For(r, d)
			cells[i] = s.Model
			if s.Effort != "" {
				cells[i] += "/" + s.Effort
			}
		}
		lines = append(lines, fmt.Sprintf("%s: %s", r.Label(), strings.Join(cells, " | ")))
	}
	return strings.Join(lines, "\n")
}
