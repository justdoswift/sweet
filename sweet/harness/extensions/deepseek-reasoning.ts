// Written by gexi. DeepSeek models degenerate into reasoning loops when a
// harness replays old reasoning_content back to them: the model sees its own
// earlier deliberation as the immediate prefix and keeps going. Pi echoes
// every assistant thinking block when the endpoint is not in its built-in
// DeepSeek catalog (a local gateway such as magpie, for one). This extension
// removes the replayed reasoning from history, for DeepSeek models only.
// Thinking effort is left as the session or subagent requested: DeepSeek's
// off/low/high/max tiers all work through the gateway, and max is reserved
// for important or complex work.
//
// It also guards against a gateway glitch seen with steered DeepSeek turns:
// the model composes a tool call, raw DSML tool-call markup (sent as the
// fullwidth-bar token U+FF5C DSML U+FF5C) leaks into reasoning_content and
// the same text is duplicated into the reply content, and the run stops
// without doing anything. Such a reply is turned into a retryable provider
// error at message_end so Pi retries it once with the failed attempt omitted
// from the next request, and old glitched replies already in a session's
// history are cleaned before they are replayed.

const REASONING_FIELDS = ["reasoning_content", "reasoning", "reasoning_text"];

const DSML_MARK = /\uFF5CDSML\uFF5C/;
const DSML_MARK_ALL = /\uFF5CDSML\uFF5C/g;
const DSML_TAG_ALL = /<\/?\s*\uFF5CDSML\uFF5C[^>]*>/g;
const OMITTED_REPLY = "(malformed reply omitted)";

function isDeepSeek(payload: any): boolean {
	const model = String(payload?.model ?? "");
	const baseUrl = String(payload?.base_url ?? "");
	return /deepseek/i.test(model) || /deepseek/i.test(baseUrl);
}

function isDeepSeekModel(name: string): boolean {
	return /deepseek/i.test(String(name ?? ""));
}

function stripDSML(text: string): string {
	return String(text ?? "").replace(DSML_TAG_ALL, "").replace(DSML_MARK_ALL, "");
}

function compact(text: string): string {
	return stripDSML(text).replace(/\s+/g, "");
}

function textOf(content: any): string {
	if (typeof content === "string") return content;
	if (Array.isArray(content)) {
		return content
			.filter((b: any) => b && b.type === "text")
			.map((b: any) => String(b.text ?? ""))
			.join("\n");
	}
	return "";
}

function reasoningOf(msg: any): string {
	for (const field of REASONING_FIELDS) {
		if (typeof msg?.[field] === "string") return msg[field];
	}
	return "";
}

// degenerateEcho reports whether a wire-level assistant message carries the
// gateway glitch: a reply whose text is the reasoning itself (or leaks raw
// DSML markup), which reads as noise to the model and to the user. Short
// replies never qualify, so normal answers are untouched.
function degenerateEcho(msg: any): boolean {
	const raw = textOf(msg?.content);
	if (!raw || raw.length < 30) return false;
	if (DSML_MARK.test(raw)) return true;
	const reasoning = reasoningOf(msg);
	if (!reasoning) return false;
	const t = compact(raw);
	const r = compact(reasoning);
	if (!t || !r) return false;
	return r.startsWith(t) || t.startsWith(r);
}

function blankContent(msg: any): void {
	if (typeof msg.content === "string") {
		msg.content = OMITTED_REPLY;
		return;
	}
	if (Array.isArray(msg.content)) {
		let replaced = false;
		for (const b of msg.content) {
			if (b && b.type === "text") {
				b.text = replaced ? "" : OMITTED_REPLY;
				replaced = true;
			}
		}
	}
}

// degenerateTurn reports whether an internal assistant message (Pi content
// blocks) ended the run with the same glitch: the reply text echoes the
// thinking, or leaks DSML markup, with nothing done.
function degenerateTurn(msg: any): boolean {
	if (!msg || msg.role !== "assistant") return false;
	if (msg.stopReason !== "stop") return false;
	const blocks = Array.isArray(msg.content) ? msg.content : [];
	if (blocks.some((b: any) => b && b.type === "toolCall")) return false;
	const text = blocks
		.filter((b: any) => b && b.type === "text")
		.map((b: any) => String(b.text ?? ""))
		.join("\n");
	if (!text || text.length < 30) return false;
	if (DSML_MARK.test(text)) return true;
	const thinking = blocks
		.filter((b: any) => b && b.type === "thinking")
		.map((b: any) => String(b.thinking ?? ""))
		.join("\n");
	if (!thinking) return false;
	const t = compact(text);
	const th = compact(thinking);
	if (!t || !th) return false;
	return th.startsWith(t) || t.startsWith(th);
}

export default function (pi: any) {
	if (typeof pi?.on !== "function") return;
	pi.on("message_end", (event: any) => {
		const msg = event?.message;
		if (!degenerateTurn(msg)) return;
		if (!isDeepSeekModel(String(msg?.model ?? "") + " " + String(msg?.provider ?? ""))) return;
		return {
			message: {
				...msg,
				stopReason: "error",
				errorMessage: "Provider returned an error: malformed reply (reasoning echoed into content)",
			},
		};
	});
	pi.on("before_provider_request", (event: any) => {
		const payload = event?.payload;
		if (!payload || !isDeepSeek(payload)) return;
		let changed = false;
		const messages = Array.isArray(payload.messages) ? payload.messages : [];
		for (const msg of messages) {
			if (!msg || msg.role !== "assistant") continue;
			const degenerate = degenerateEcho(msg);
			if (degenerate) {
				blankContent(msg);
				changed = true;
			} else if (typeof msg.content === "string" && DSML_MARK.test(msg.content)) {
				msg.content = stripDSML(msg.content);
				changed = true;
			} else if (Array.isArray(msg.content)) {
				for (const b of msg.content) {
					if (b && b.type === "text" && typeof b.text === "string" && DSML_MARK.test(b.text)) {
						b.text = stripDSML(b.text);
						changed = true;
					}
				}
			}
			for (const field of REASONING_FIELDS) {
				if (field in msg) {
					delete msg[field];
					changed = true;
				}
			}
		}
		if (changed) return payload;
	});
}
