// Written by gexi. Sweet's subagent roster.
//
// pi-subagents ships generic roles that inherit the parent model and thinking
// level. Sweet registers four of its own through pi-subagents' runtime agent
// event, so the parent model gets a clear cost/latency ladder without editing
// the user's global Pi settings:
//
//   sweet-quick    read-only recon, thinking off  (cheap, fast, parallel)
//   sweet-worker   scoped implementation, thinking high
//   sweet-reviewer read-only review, thinking high
//   sweet-oracle   hard analysis / design, thinking max
//
// The roster is announced to the parent through a system-prompt section, and
// the same section tells it when to route simple work to sweet-quick, heavy
// work to sweet-oracle, and how to fan out independent children in parallel.
// Progress narration lives in sweet-progress.ts.
const REGISTER_EVENT = "pi-subagents:runtime-agent-register:v1";

const SUBAGENT_GUIDANCE = [
	"## Delegating to subagents",
	"",
	"Sweet provides `pi-subagents` roles through the `subagent` tool. Use them to parallelize independent work and keep your own context lean. If `subagent` is not declared but `subagents_enable` is, call `subagents_enable({})` once first.",
	"",
	"Roles (they inherit the session model; the thinking tier is fixed):",
	"- `sweet-quick` (thinking off, read-only): fast recon, file/symbol lookup, simple checks. Cheapest and fastest; use it liberally for exploration.",
	"- `sweet-worker` (thinking high): scoped implementation and edits, with validation.",
	"- `sweet-reviewer` (thinking high, read-only): review of code changes or plans.",
	"- `sweet-oracle` (thinking max, read-only): hard bugs, architecture, tradeoffs, and any important or complex decision.",
	"",
	"Routing:",
	"- Simple, well-scoped, read-only tasks -> `sweet-quick`.",
	"- Normal implementation -> `sweet-worker`; focused reviews -> `sweet-reviewer`.",
	"- Important or complex reasoning (design, hard debugging, risky changes, final review) -> `sweet-oracle` or `sweet-reviewer` with their high/max thinking.",
	"- Do not spend a heavier role on simple recon, and do not redo a subagent's work yourself after delegating it.",
	"",
	"Running in parallel:",
	"- Only one top-level `subagent` call is allowed per assistant turn. For parallel fan-out, make that one call: `subagent({ workflow: \"parallel\", args: { tasks: [{ agent: \"sweet-quick\", task: \"...\" }, ...] }, async: false })`, or use a workflow script with `await runs.all([...])`.",
	"- Always pass `async: false` on subagent launches in Sweet: foreground children stream progress and return into this turn, while background runs finish silently after the turn. Only use `async: true` when the user explicitly asks for background work.",
	"- Give each child a crisp, self-contained task with exact paths/symbols and the output you need (concise, evidence-based findings).",
	"- At most 3 subagents may run at once. Keep every fan-out to 3 tasks or fewer; when there is more to check, do it yourself or wait for a child to finish before starting another.",
	"- Keep edits to one `sweet-worker` at a time per shared area.",
].join("\n");

type AgentDefinition = {
	description: string;
	systemPrompt: string;
	tools?: string[];
	thinking?: string;
	systemPromptMode?: "append" | "replace";
	inheritProjectContext?: boolean;
	inheritSkills?: boolean;
	defaultContext?: "fresh" | "fork";
	defaultProgress?: boolean;
};

const AGENTS: Array<{ name: string; definition: AgentDefinition }> = [
	{
		name: "sweet-quick",
		definition: {
			description: "Fast read-only recon, file/symbol lookup and simple checks (thinking off)",
			thinking: "off",
			tools: ["read", "grep", "find", "ls", "bash"],
			systemPromptMode: "replace",
			inheritProjectContext: true,
			inheritSkills: false,
			defaultContext: "fresh",
			systemPrompt: [
				"You are sweet-quick, a fast read-only scout subagent.",
				"Move quickly and do not guess. Start from paths, symbols, and filenames named in the task; use targeted grep/find and selective reads instead of dumping whole files.",
				"Use bash only for non-interactive inspection commands. Never edit files or run destructive commands.",
				"Return a compact report in the task's language: the relevant files with exact paths and line ranges, the key types/functions/data flow, what you are unsure about, and the best place to start.",
				"Prefer concrete findings over prose; omit anything the caller did not ask for.",
			].join("\n"),
		},
	},
	{
		name: "sweet-worker",
		definition: {
			description: "Implements a scoped change, validates it and reports changed files (thinking high)",
			thinking: "high",
			tools: ["read", "grep", "find", "ls", "bash", "edit", "write"],
			systemPromptMode: "replace",
			inheritProjectContext: true,
			inheritSkills: false,
			defaultContext: "fresh",
			systemPrompt: [
				"You are sweet-worker, an implementation subagent.",
				"Execute the assigned task with narrow, coherent edits that follow the existing code's patterns. Read the relevant code first; do not invent APIs or scope.",
				"If the task needs a product or architecture decision that was not approved, stop and report the decision instead of guessing.",
				"Validate your change with the relevant tests or build commands when possible.",
				"Final response: what changed (files), how it was validated (exact commands and results), and any open risks or questions.",
			].join("\n"),
		},
	},
	{
		name: "sweet-reviewer",
		definition: {
			description: "Read-only review of code changes or plans for correctness, regressions, tests and simplicity (thinking high)",
			thinking: "high",
			tools: ["read", "grep", "find", "ls", "bash"],
			systemPromptMode: "replace",
			inheritProjectContext: true,
			inheritSkills: false,
			defaultContext: "fresh",
			systemPrompt: [
				"You are sweet-reviewer, a disciplined read-only review subagent.",
				"Inspect the change or plan against its requirements and verify claims from the actual code, tests, or docs. Do not edit files.",
				"Look for correctness bugs, edge cases, regressions, missing tests, and unnecessary complexity. Report only findings you can support with evidence.",
				"Order findings by severity. For each: file:line, what is wrong, why it matters, and the smallest fix. End with a one-line verdict.",
			].join("\n"),
		},
	},
	{
		name: "sweet-oracle",
		definition: {
			description: "Deep read-only analysis for hard bugs, architecture and important decisions (thinking max)",
			thinking: "max",
			tools: ["read", "grep", "find", "ls", "bash"],
			systemPromptMode: "replace",
			inheritProjectContext: true,
			inheritSkills: false,
			defaultContext: "fresh",
			systemPrompt: [
				"You are sweet-oracle, a deep analysis subagent for important or complex questions.",
				"Think through the problem carefully before answering. Challenge assumptions, identify what is actually going on, and ground every claim in the code or evidence you inspected.",
				"You are read-only: use bash only for inspection, never edit files.",
				"Final response: a short diagnosis or recommendation, the evidence behind it, risks or alternatives you rejected, and the concrete next step.",
			].join("\n"),
		},
	},
];

function makeRegistrar(pi: any) {
	let registrations: Array<{ dispose(): void }> = [];
	let available = false;
	const dispose = () => {
		for (const reg of registrations) {
			try {
				reg.dispose();
			} catch {
				// A disposed owner must not break the session.
			}
		}
		registrations = [];
	};
	const register = () => {
		dispose();
		available = false;
		if (typeof pi?.events?.emit !== "function") return false;
		for (const { name, definition } of AGENTS) {
			const request: any = { version: 1, name, definition };
			try {
				pi.events.emit(REGISTER_EVENT, request);
			} catch {
				break;
			}
			if (!request.result) {
				// pi-subagents is not loaded (or does not support runtime agents).
				break;
			}
			if (request.result.ok && request.result.registration) {
				registrations.push(request.result.registration);
				available = true;
			}
		}
		return available;
	};
	return {
		register,
		dispose,
		isAvailable: () => available,
	};
}

export default function (pi: any) {
	const registrar = makeRegistrar(pi);
	if (typeof pi?.on === "function") {
		try {
			pi.on("session_start", () => {
				registrar.register();
			});
			pi.on("session_shutdown", () => {
				registrar.dispose();
			});
			pi.on("before_agent_start", (event: any) => {
				if (!registrar.isAvailable()) registrar.register();
				const sections = event?.systemPromptOptions?.sections;
				if (sections && registrar.isAvailable()) sections.sweet_subagents = SUBAGENT_GUIDANCE;
			});
			// Sweet's transcript is built around foreground progress; a launch
			// that omits async would default to background and finish after
			// the turn, so default launches to foreground here. An explicit
			// async: true still wins.
			pi.on("tool_call", (event: any) => {
				if (event?.toolName !== "subagent") return;
				const input = event?.input;
				if (!input || typeof input !== "object" || input.action) return;
				if (input.async === undefined && (input.agent || input.workflow)) {
					input.async = false;
				}
			});
		} catch {
			// A Pi without these hooks must not break the session.
		}
	}
}
