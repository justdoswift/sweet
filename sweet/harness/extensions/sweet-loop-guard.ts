// Written by gexi. Loop guard: a model can get stuck re-issuing the exact same
// tool call (for example the same grep or the same codemode script) many turns
// in a row, producing no new information. Track consecutive identical top-level
// calls and, at REPEAT_NUDGE_AT, append a reminder to the result; at
// REPEAT_BLOCK_AT block the call with a reason that asks for a different
// approach. SWEET_LOOP_GUARD=0 disables it.
//
// Settings (environment): SWEET_LOOP_GUARD_NUDGE (default 3),
// SWEET_LOOP_GUARD_BLOCK (default 5), SWEET_LOOP_GUARD=0.

const NUDGE_AT = numEnv("SWEET_LOOP_GUARD_NUDGE", 3);
const BLOCK_AT = numEnv("SWEET_LOOP_GUARD_BLOCK", 5);

function numEnv(name: string, fallback: number): number {
	const v = Number(process.env[name] ?? "");
	return Number.isFinite(v) && v >= 1 ? Math.floor(v) : fallback;
}

function stableStringify(v: unknown): string {
	if (v === null || typeof v !== "object") return JSON.stringify(v);
	if (Array.isArray(v)) return "[" + v.map(stableStringify).join(",") + "]";
	const obj = v as Record<string, unknown>;
	return "{" + Object.keys(obj).sort().map((k) => JSON.stringify(k) + ":" + stableStringify(obj[k])).join(",") + "}";
}

function callSignature(toolName: string, input: unknown): string {
	if (toolName === "codemode" && input && typeof input === "object") {
		const code = (input as Record<string, unknown>).code;
		if (typeof code === "string") return "codemode:" + code.replace(/\s+/g, " ").trim();
	}
	return toolName + ":" + stableStringify(input ?? null);
}

export default function loopGuard(pi: any) {
	if (typeof pi?.on !== "function") return;
	if (process.env.SWEET_LOOP_GUARD === "0") return;

	let lastSig = "";
	let runLen = 0;
	const pending = new Map<string, number>();

	const reset = () => {
		lastSig = "";
		runLen = 0;
		pending.clear();
	};

	try {
		pi.on("before_agent_start", () => {
			reset();
		});
	} catch {
		// A Pi without prompt hooks must not break the session.
	}

	try {
		pi.on("tool_call", (event: any) => {
			if (!event || typeof event !== "object") return;
			if (event.parentToolCallId) return; // nested calls inside codemode share the parent's fate
			const name = String(event.toolName ?? "");
			if (!name) return;
			const sig = callSignature(name, event.input);
			if (sig === lastSig) runLen += 1;
			else {
				lastSig = sig;
				runLen = 1;
			}
			const id = String(event.toolCallId ?? "");
			if (id) pending.set(id, runLen);
			if (runLen >= BLOCK_AT) {
				return {
					block: true,
					reason:
						`[loop guard] You have issued this exact ${name} call ${runLen} times in a row; it will not produce new information. Stop repeating it and change approach: read a different file or range, change the hypothesis, narrow the search, or tell the user where you are stuck. If you already know the answer, answer instead of calling again.`,
				};
			}
		});
	} catch {
		// A Pi without tool_call hooks must not break the session.
	}

	try {
		pi.on("tool_result", (event: any) => {
			if (!event || typeof event !== "object") return;
			if (event.parentToolCallId) return;
			const id = String(event.toolCallId ?? "");
			const n = pending.get(id);
			if (n === undefined) return;
			pending.delete(id);
			if (n < NUDGE_AT || n >= BLOCK_AT) return;
			const note =
				`[loop guard] You have now issued this exact ${String(event.toolName ?? "tool")} call ${n} times in a row. If the result is unchanged, do not repeat it again: change approach (different file or range, different hypothesis, a smaller command) or tell the user where you are stuck. Repeating it ${BLOCK_AT} times in a row will be blocked.`;
			const content = Array.isArray(event.content) ? event.content : [];
			const nextContent = [...content, { type: "text", text: note }];
			const structured =
				event.structuredContent && typeof event.structuredContent === "object" && typeof (event.structuredContent as any).output === "string"
					? { ...(event.structuredContent as any), output: ((event.structuredContent as any).output as string) + (event.structuredContent && (event.structuredContent as any).output ? "\n" : "") + note }
					: event.structuredContent;
			return structured !== undefined ? { content: nextContent, structuredContent: structured } : { content: nextContent };
		});
	} catch {
		// A Pi without tool_result hooks must not break the session.
	}
}
