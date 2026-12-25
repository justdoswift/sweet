package sweetharness

// subagentGuidancePig is Sweet's subagent roster guidance for PiG's Go
// pi-subagents port: four sweet-* agent definitions, single-agent runs and
// /run-chain chains; no workflow, parallel fan-out or async background runs.
const subagentGuidancePig = "## Delegating to subagents\n\n" +
	"PiG's pi-subagents Go extension provides Sweet's four agent roles through markdown definitions:\n" +
	"- `sweet-quick` (thinking off, read-only): fast recon, file/symbol lookup and simple checks.\n" +
	"- `sweet-worker` (thinking high): implements a scoped change, validates it and reports changed files.\n" +
	"- `sweet-reviewer` (thinking high, read-only): review of code changes or plans for correctness, regressions, tests and simplicity.\n" +
	"- `sweet-oracle` (thinking max, read-only): deep analysis for hard bugs, architecture and important decisions.\n\n" +
	"Routing:\n" +
	"- Simple, well-scoped, read-only tasks -> `sweet-quick`.\n" +
	"- Normal implementation -> `sweet-worker`; focused reviews -> `sweet-reviewer`.\n" +
	"- Important or complex reasoning (design, hard debugging, risky changes, final review) -> `sweet-oracle` or `sweet-reviewer`.\n" +
	"- The operator authorizes delegation (directly or through applicable instructions); simple recon stays direct.\n\n" +
	"Using the tool:\n" +
	"- Call `subagents_enable({})` once before first use; the `subagent` tool becomes available on the next model request.\n" +
	"- `subagent({action: \"list\"})` lists agents; `subagent({action: \"get\", agent: \"sweet-quick\"})` shows one.\n" +
	"- `subagent({agent: \"sweet-quick\", task: \"...\"})` runs one child `pig --print` process and returns its answer.\n" +
	"- `/run-chain <chain> <task>` runs a `.chain.md` chain where each step's answer flows into the next.\n" +
	"- The Go port has no workflow, parallel fan-out, async background runs or worktree isolation: run one child at a time and do not pass workflow/async/parallel parameters.\n" +
	"- Delegate one focused task per call and keep the child's answer short; do the synthesis yourself."
