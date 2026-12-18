// Written by gexi. Sweet's Fusion mode: a lead-orchestrator preset inspired
// by Droid's Fusion sessions.
//
// The session model acts as the lead: it plans, routes work to helper
// subagents by complexity, verifies important results, and synthesizes the
// answer. The lead's own work tools are blocked so execution always happens
// in helpers:
//
//   light    -> sweet-quick    (thinking off, read-only)
//   medium   -> sweet-worker   (thinking high, edits)
//   review   -> sweet-reviewer (thinking high, read-only)
//   heavy    -> sweet-oracle   (thinking max, read-only)
//
// Fusion is opt-in: Sweet passes SWEET_FUSION=1 when started with --fusion.
// Without it this extension does nothing.
const FUSION_GUIDANCE = [
	"## Fusion mode: lead orchestrator",
	"",
	"You are the lead orchestrator in Fusion mode. You plan, decompose, route, verify, and synthesize; helper subagents do all the execution. Your direct work tools are blocked in this mode, so every inspection, edit, and command must be delegated.",
	"",
	"Workflow:",
	"1. Plan briefly: split the request into independent parts and choose a role for each by complexity.",
	"   - light, read-only recon or lookups -> `sweet-quick` (thinking off)",
	"   - normal implementation -> `sweet-worker` (thinking high)",
	"   - focused review -> `sweet-reviewer` (thinking high)",
	"   - important or complex reasoning (architecture, hard bugs, risky decisions, final review) -> `sweet-oracle` (thinking max)",
	"2. Delegate in parallel: make one `subagent` call with `workflow: \"parallel\"` and `args: { tasks: [{ agent: \"...\", task: \"...\" }, ...] }`, `async: false` for independent tasks. Use a workflow script with `await runs.all([...])` when steps depend on each other. Only one top-level `subagent` call is allowed per assistant turn.",
	"3. Always pass `async: false` on every `subagent` launch and wait for its result in the same turn. Never fire-and-forget, and do not poll status or call bg_wait.",
	"4. After each batch of results, tell the user in 1-3 sentences (in the user's language): what ran, what it found, and what is next or where you are blocked.",
	"5. Verify important claims with `sweet-reviewer` or `sweet-oracle` when risk is high, then synthesize the final answer yourself. Do not claim work you did not see a helper do.",
	"6. If a helper fails or reports a blocker, say so plainly, adjust the plan, and retry or escalate to a heavier role.",
].join("\n");

const BLOCKED_TOOLS = new Set(["codemode", "bash", "read", "write", "edit", "grep", "find", "ls"]);

const BLOCK_REASON =
	"Fusion mode: you are the lead orchestrator and direct work tools are blocked. Delegate this step to a helper subagent instead (sweet-quick for simple read-only recon, sweet-worker for edits, sweet-reviewer for review, sweet-oracle for complex analysis) with subagent({ agent, task, async: false }) or a parallel workflow call.";

export default function (pi: any) {
	if (process.env.SWEET_FUSION !== "1") return;
	if (typeof pi?.on !== "function") return;
	try {
		pi.on("before_agent_start", (event: any) => {
			const sections = event?.systemPromptOptions?.sections;
			if (sections) sections.sweet_fusion = FUSION_GUIDANCE;
		});
	} catch {
		// A Pi without prompt sections must not break the session.
	}
	try {
		pi.on("tool_call", (event: any) => {
			const name = String(event?.toolName ?? "");
			if (name === "subagent") {
				const input = event?.input;
				// Fusion waits for every helper in the same turn.
				if (input && typeof input === "object" && !input.action && (input.agent || input.workflow)) {
					input.async = false;
				}
				return;
			}
			if (BLOCKED_TOOLS.has(name)) {
				return { block: true, reason: BLOCK_REASON };
			}
		});
	} catch {
		// A Pi without tool_call hooks must not break the session.
	}
}
