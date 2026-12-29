// Keep the head of the system prompt stable inside a session so the provider's
// prefix cache stays warm.
//
// 1. Pi renders <tools> in tool-registry order. That order can flip between
//    turns (codemode/subagent), rewriting the section even though the tool set
//    is identical and invalidating every cached token after it. Render it in
//    name order instead.
// 2. project_context / skills / docs are re-read from disk (and install paths)
//    when Pi starts. Resuming a session after AGENTS.md or a skill changed
//    would rewrite the prompt head and drop the whole cache. Reuse the
//    sections already recorded in the session transcript; a new session or
//    /reload (SWEET_PROMPT_REFRESH=1) picks up fresh content.

const FROZEN_SECTIONS = ["project_context", "skills", "docs"];

type PromptOptions = {
	selectedTools?: string[];
	hiddenTools?: string[];
	toolSnippets?: Record<string, string>;
	sections?: Record<string, string>;
	contextFiles?: unknown[];
	skills?: unknown[];
};

function sortedToolsSection(options: PromptOptions): string | undefined {
	const snippets = options.toolSnippets;
	if (!snippets || typeof snippets !== "object") return undefined;
	const hidden = new Set(options.hiddenTools ?? []);
	const selected = Array.isArray(options.selectedTools) ? options.selectedTools : [];
	const visible = selected.filter((name) => !hidden.has(name) && !!snippets[name]);
	if (visible.length === 0) return undefined;
	const lines = [...visible].sort().map((name) => `- ${name}: ${snippets[name]}`);
	return `${lines.join("\n")}\n\nAdditional tools may be available.`;
}

function storedSections(ctx: any): Record<string, string> {
	const out: Record<string, string> = {};
	let entries: any[] = [];
	try {
		const sm = ctx?.sessionManager;
		entries = (typeof sm?.buildContextEntries === "function" ? sm.buildContextEntries() : sm?.getEntries?.()) ?? [];
	} catch {
		entries = [];
	}
	for (const entry of entries) {
		const msg = entry?.message ?? entry;
		if (!msg || msg.role !== "system" || !msg.sections || typeof msg.sections !== "object") continue;
		for (const [name, value] of Object.entries(msg.sections)) {
			if (value === null) delete out[name];
			else if (typeof value === "string") out[name] = value;
		}
	}
	return out;
}

function unwrapSection(name: string, value: string): string | undefined {
	const open = `<${name}>\n`;
	const close = `\n</${name}>`;
	if (value.length < open.length + close.length) return undefined;
	if (!value.startsWith(open) || !value.endsWith(close)) return undefined;
	return value.slice(open.length, value.length - close.length);
}

export default function (pi: any) {
	if (typeof pi?.on !== "function") return;
	let refreshOnce = String(process.env.SWEET_PROMPT_REFRESH ?? "").trim() === "1";
	pi.on("before_agent_start", (event: any, ctx: any) => {
		const options = event?.systemPromptOptions as PromptOptions | undefined;
		if (!options || typeof options !== "object") return;
		const sections = options.sections && typeof options.sections === "object" ? options.sections : (options.sections = {});
		const toolsText = sortedToolsSection(options);
		if (toolsText !== undefined) sections.tools = toolsText;
		if (refreshOnce) {
			refreshOnce = false;
			return;
		}
		const stored = storedSections(ctx);
		if (Object.keys(stored).length === 0) return; // fresh session: let Pi record the first prompt
		for (const name of FROZEN_SECTIONS) {
			const raw = stored[name];
			if (typeof raw !== "string") {
				// The section was absent when the session started: keep it absent.
				if (name === "project_context") options.contextFiles = [];
				else if (name === "skills") options.skills = [];
				continue;
			}
			const inner = unwrapSection(name, raw);
			if (inner !== undefined) sections[name] = inner;
		}
	});
}
