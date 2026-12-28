// Written by gexi. Sweet's progress-narration and time-budget contract.
//
// The user watches a terminal transcript and may steer or stop the run at any
// time. A model that fires batch after batch of tool calls in silence leaves
// the user unable to tell whether it is on track until the whole turn is over.
// Two layers keep the transcript readable:
//   1. a system-prompt section asking for a 1-3 sentence update after every
//      tool batch (what ran, what it found, what is next or where it is stuck);
//   2. a trailing reminder on the request that follows tool results, because
//      models otherwise drift back to silent tool-call chains.
//
// The same extension enforces a time budget when SWEET_TIME_BUDGET_SEC is set
// (the Harbor adapter passes the task's agent timeout): the model is told its
// budget up front, receives one reminder at 50%, 75% and 90% elapsed, and is
// told explicitly when to stop instead of chasing one more deeper check.
const PROGRESS_GUIDANCE = [
	"## Keeping the user oriented",
	"",
	"The user watches a terminal transcript and may steer or stop you at any time. Keep them oriented while you work:",
	"- After a meaningful batch of tool calls (finishing a phase, learning something new, or changing plan), and before your next batch or final answer, write a short update (1-3 sentences) in the user's language: (1) what you ran or checked, (2) what you found or concluded, (3) what you will do next, or where you are blocked.",
	"- Keep updates concrete: name files, commands, and findings. Do not paste raw tool output or restate the whole plan.",
	"- Before starting a long-running command or subagent batch, say what you are about to run and why.",
	"- If evidence contradicts your plan, say so and adjust instead of silently continuing down a wrong path.",
	"- Do not post a progress update after every single step: skip trivial single reads whose next step is obvious, and never repeat the same sentence or status twice in a row. Each update should add new information.",
	"- Never wait for a long build, test, release, benchmark, FHT/Harbor job, or server with a sleep loop, `while kill -0`, `for i in $(seq ...)` polling, or a multi-minute `sleep` inside a tool call. Start it with `tools.bash({command, background: true})` (or, without that option, `nohup CMD > /tmp/NAME.log 2>&1 & echo $! > /tmp/NAME.pid`), return immediately, do useful independent work meanwhile, and inspect the status/log at most once when you actually need the result. Start independent jobs first and check them together in one short call. Keep any explicit wait to at most about 20 seconds per tool call.",
].join("\n");

const STOPPING_GUIDANCE = [
	"## Time budget and stopping",
	"",
	"- Work in proportion to the task. Take the simplest direct route that can succeed; do not install or download heavy tools (engines, models, large packages) unless the task clearly requires them.",
	"- Time-box expensive exploration or computation: keep any single search or benchmark run short (roughly 60 seconds or less), and do not chain progressively deeper runs once you already have a clear answer.",
	"- Stop as soon as the required answer is correct and verified once, or the requested file exists and the relevant tests pass. Write the result and give your final answer instead of running one more deeper check, extra polish, or an unrequested hardening pass.",
	"- Verify each important claim at most once. Do not re-run equivalent checks or repeat tests that already passed.",
	"- Do not repeat a full test suite for each edit. While iterating run only the affected package or test (for Go: `go test ./pkg -run TestName`, omitting `-count=1` so unchanged packages reuse Go's test cache), and run the full suite once at the end on the final tree. Never rerun an unchanged full test or build after formatting, docs, or git-status checks.",
	"- If a time limit is given, reserve the final 20% for writing the required output and summarizing. If you are blocked or close to the limit, deliver the best current result and state plainly what is missing.",
].join("\n");

const RESOURCE_GUIDANCE = [
	"## Resource-aware execution",
	"",
	"- Before launching parallel builds, test workers, or batch subprocesses, check available CPUs and memory/cgroup limits (for example `nproc` and `/sys/fs/cgroup/memory.max` on Linux) and size concurrency to fit with headroom. Do not launch dozens of compilers or workers in a small container.",
	"- If a command is killed by SIGKILL or exit 137, disappears with no output, or reports out-of-memory, treat it as a resource failure: do not retry the same fan-out; reduce parallelism or run sequentially, then continue.",
].join("\n");

// Batching guidance keeps independent read-only checks in one model-tool
// round trip instead of one tiny codemode call per reply. Behavior still has
// to be validated with a real model; correctness comes before round trips.
const BATCHING_GUIDANCE = [
	"## Batching independent checks",
	"",
	"- Combine independent read-only checks (multiple file reads, searches, status checks or independent commands) into one codemode script instead of one tiny tool call per model reply. Keep dependent steps in the same awaited script so the next reply sees all results together; never hide failures or skip verification to save a round trip.",
	"- For predictable browser flows, snapshot first, act on the @refs returned, and keep predictable follow-up ego_browser rounds to as few as possible; stop when the result proves success instead of extra confirmation rounds.",
	"- For browser inspection prefer compact snapshot/read/eval JSON/text over screenshots or PNG reads; screenshot only when canvas/visual layout is the thing being checked.",
].join("\n");

const PROGRESS_REMINDER =
	"Progress check: if you have not already updated the user since the last tool results, start your reply with 1-2 concise sentences in the user's language saying what you ran or checked, what you found or concluded, and what is next (or where you are blocked). If you already updated them and nothing changed, skip the update and continue with your tool calls or your final answer.";

const PROGRESS_REMINDER_MIN_MS = 20_000;

function assistantHasText(messages: any[]): boolean {
	for (let i = messages.length - 1; i >= 0; i--) {
		const m = messages[i];
		if (!m || m.role !== "assistant") continue;
		const c = m.content;
		if (typeof c === "string") return c.trim().length > 0;
		if (Array.isArray(c)) {
			for (const part of c) {
				if (typeof part === "string" && part.trim().length > 0) return true;
				if (part && typeof part === "object") {
					const t = part.type;
					const text = part.text;
					if ((t === "text" || t === "output_text" || t === "input_text") && typeof text === "string" && text.trim().length > 0) return true;
				}
			}
		}
		return false;
	}
	return false;
}

const TIME_BUDGET_ENV = "SWEET_TIME_BUDGET_SEC";

function budgetSeconds(): number {
	const raw = Number(process.env[TIME_BUDGET_ENV] ?? "");
	return Number.isFinite(raw) && raw > 0 ? raw : 0;
}

function timeBudgetGuidance(seconds: number): string {
	const budget = Math.round(seconds);
	return [
		"## Time budget",
		"",
		`You have about ${budget} seconds for this task. Plan so the required output and final answer are written well before that limit; reserve roughly the last 20% for that.`,
	].join("\n");
}

function timeReminder(elapsed: number, budget: number, pct: number): string {
	const used = Math.round(elapsed);
	const total = Math.round(budget);
	if (pct >= 0.9) {
		return `Time check: about ${used}s of your ${total}s budget has elapsed (${Math.round(pct * 100)}%). Stop exploring now and deliver your best current result immediately, even if incomplete; write the required output or answer first, then state what remains.`;
	}
	if (pct >= 0.75) {
		return `Time check: about ${used}s of your ${total}s budget has elapsed (${Math.round(pct * 100)}%). Wrap up now: finish the current step, write the required output or answer, and summarize. Do not start new searches, downloads, or extra verification.`;
	}
	return `Time check: about ${used}s of your ${total}s budget has elapsed (${Math.round(pct * 100)}%). Start converging: keep only steps that directly produce or verify the required answer or output.`;
}

export default function (pi: any) {
	if (typeof pi?.on !== "function") return;
	let budget = budgetSeconds();
	let startedAt = Date.now();
	let lastProgressReminderAt = 0;
	const sentThresholds = new Set<number>();
	const thresholds = [0.5, 0.75, 0.9];

	try {
		pi.on("before_agent_start", (event: any) => {
			budget = budgetSeconds();
			startedAt = Date.now();
			lastProgressReminderAt = 0;
			sentThresholds.clear();
			const sections = event?.systemPromptOptions?.sections;
			if (!sections) return;
			sections.sweet_progress = PROGRESS_GUIDANCE + "\n\n" + STOPPING_GUIDANCE + "\n\n" + RESOURCE_GUIDANCE + "\n\n" + BATCHING_GUIDANCE;
			if (budget > 0) sections.sweet_time_budget = timeBudgetGuidance(budget);
		});
	} catch {
		// A Pi without prompt sections must not break the session.
	}

	try {
		pi.on("before_provider_request", (event: any) => {
			const payload = event?.payload;
			const messages = Array.isArray(payload?.messages) ? payload.messages : [];
			if (messages.length === 0) return;
			const reminders: string[] = [];
			const last = messages[messages.length - 1];
			// OpenAI-style chat payloads: tool results arrive as role "tool".
			// Other provider shapes are left untouched for the progress note.
			if (last && last.role === "tool" && !assistantHasText(messages)) {
				const now = Date.now();
				if (now - lastProgressReminderAt >= PROGRESS_REMINDER_MIN_MS) {
					reminders.push(PROGRESS_REMINDER);
					lastProgressReminderAt = now;
				}
			}
			if (budget > 0) {
				const elapsed = (Date.now() - startedAt) / 1000;
				const pct = elapsed / budget;
				let crossed: number | null = null;
				for (const t of thresholds) {
					if (pct >= t && !sentThresholds.has(t)) crossed = t;
				}
				if (crossed !== null) {
					for (const t of thresholds) {
						if (pct >= t) sentThresholds.add(t);
					}
					reminders.push(timeReminder(elapsed, budget, crossed));
				}
			}
			if (reminders.length === 0) return;
			payload.messages = [
				...messages,
				{ role: "system", content: reminders.join("\n\n") },
			];
			return payload;
		});
	} catch {
		// A Pi without provider-request hooks must not break the session.
	}
}
