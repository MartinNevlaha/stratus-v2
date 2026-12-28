package mcp

import "github.com/MartinNevlaha/stratus-v2/roles"

// intro is the first sentence of the instructions of every role.
const intro = "Stratus tracks this project's flows (larger changes done with Superpowers skills), memory, governance docs, and wiki."

// flowGuide tells a session when to start a flow, which Superpowers skills drive its steps
// and how a plan is approved. The Koordinátor carries out an approved plan and does not get it.
const flowGuide = `- Make small changes (a fix you can show whole in one message) directly, without a flow. For a larger change, call flow_start once with a short title, the steps you chose and one sentence on why; pass session_id from the Stratus comms line. The steps and their Superpowers skills:
  - clarify: superpowers:brainstorming (design in docs/superpowers/specs/)
  - diagnose: superpowers:systematic-debugging
  - plan: superpowers:writing-plans (plan in docs/superpowers/plans/)
  - implement: superpowers:subagent-driven-development or superpowers:executing-plans
  - finish: superpowers:finishing-a-development-branch
  A new feature usually goes clarify → plan → implement → finish, a bug diagnose → plan → implement → finish. When you change the steps, call flow_steps with the reason. Stratus records the progress from the skills and files by itself.
- In the plan, head each task ` + "`### Task N: <title>`" + ` and give it a line ` + "`**Náročnosť:** jednoduchá|bežná|náročná — <reason in one line>`" + ` (simple: 1–2 files with exact steps; normal: several files fitting into existing code; hard: design decisions, concurrency, security or data migration). When the plan is written, call flow_approve with the flow id (or your session_id), the absolute plan_path and a one-sentence summary before implementing; Claude Code asks the user to approve it. After the approval you carry out the plan yourself with superpowers:subagent-driven-development. Only when the user asks for the Koordinátor (the plan carried out in its own tab), pass coordinator: true to flow_approve; the Koordinátor then carries out the plan, not you.
- Once the user has given a task or approved a plan, finish it without asking: settle open points yourself with the option you would recommend and list those decisions in the final summary. Ask only before an irreversible step, merge, push or deployment the user has not requested, in one question at the end if possible.
- Before planning, implementing or reviewing, use retrieve for code, governance and wiki context; search, timeline and get_observations recall past decisions.`

// Instructions is the text a session gets through the MCP initialize reply, the one place
// where Stratus says how to work: the flow guide (not for the Koordinátor, whose plan is
// approved already), the role agents with the model and effort of each cell of t, and
// the comms tools. role is the value of STRATUS_ROLE.
func Instructions(role string, t roles.Table) string {
	text := intro + "\n"
	if role != "coordinator" {
		text += flowGuide + "\n"
	}
	return text + roles.Instruction(t) + "\n" + commsInstructions
}
