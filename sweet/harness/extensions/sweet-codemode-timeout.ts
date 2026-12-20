// Written by gexi. Pi 1.10's codemode executor passes Infinity as the
// sandbox timeout when a script has no // @options line, which disables the
// sandbox's own 300s timer and lets a hung worker/nested call wait forever.
// This extension injects (or caps) a finite timeout_ms on every codemode call.
// Preflights JavaScript syntax before injection/execution and reports the
// original line, column and source line. Prompt guidance is always included
// and unescaped template-string backticks are safely repaired only when the
// repaired script parses cleanly.
// Bash's default is 300s. Give the script a 30s turnaround after an inner
// timeout returns a soft result, so the outer sandbox timer does not kill the
// whole script before the nested tool can respond.
const DEFAULT_CODEMODE_TIMEOUT_MS = 330_000;

const CODEMODE_SYNTAX_GUIDANCE = [
	"## Codemode script syntax - read before writing",
	"",
	"- Before writing a codemode script, follow this reference. It avoids most blocked or failed scripts and saves a full model round trip.",
	"- Scripts are JavaScript ES modules: top-level await works; top-level return is not allowed. There is no import/require and no Node.js built-ins or browser timers: do not use node:fs/promises, setTimeout or setInterval. Use only await tools.bash/read/write/edit and other tools.*; wait by awaiting the tool call.",
	"- Variables do not persist between codemode calls. Keep dependent steps in one awaited script; use store/load for JSON values that must survive between calls.",
	"- Use tools.write to create generated scripts and long text. For Python, shell or Markdown, assemble the content as an array of single-quoted lines joined with a newline, or write it directly with tools.write; prefer tools.bash to run it. Do not paste long other-language code into a JS template literal.",
	"- If a JS template literal is unavoidable, escape every literal backtick as " +
		String.fromCharCode(92) + String.fromCharCode(96) +
		" and every template interpolation marker as " + String.fromCharCode(92) + "$" + "{...}; otherwise a backtick, dollar-brace or stray newline causes a Parse error.",
	"- Before tools.edit, read the file and copy an exact, unique oldText block including whitespace; for a file you generated in the same task, prefer tools.write or a fresh exact read. If edit reports no exact match, re-read and retry.",
	"- Keep scripts short. Check r.ok / r.exit_code and r.output instead of assuming success; use text(...) for the final output. A syntax error stops the whole script before any tool runs; fix the reported line and column and retry.",
].join("\n");

function configuredTimeoutMs(): number {
	const raw = Number(process.env.SWEET_CODEMODE_TIMEOUT_MS ?? '');
	if (Number.isFinite(raw) && raw > 0) return Math.round(raw);
	const bash = Number(process.env.SWEET_BASH_TIMEOUT ?? process.env.OPPI_BASH_TIMEOUT ?? '');
	if (Number.isFinite(bash) && bash > 0) return Math.round(bash * 1000) + 30_000;
	return DEFAULT_CODEMODE_TIMEOUT_MS;
}

type SyntaxProblem = { line: number; column: number; message: string; lineText: string };

function clampSyntaxProblem(code: string, line: number, column: number, message: string, lineText?: string): SyntaxProblem {
	const lines = code.split(/\r?\n/);
	if (!Number.isFinite(line) || line < 1) line = 1;
	if (line > lines.length) line = lines.length;
	if (!Number.isFinite(column) || column < 1) column = 1;
	const text = lineText !== undefined && lineText !== null ? String(lineText) : (lines[line - 1] ?? "");
	return { line, column, message, lineText: text.replace(/\s+$/, "") };
}

function checkCodemodeSyntax(code: string): SyntaxProblem | null {
	const bun = (globalThis as any).Bun;
	if (bun && typeof bun.Transpiler === "function") {
		try {
			new bun.Transpiler({ loader: "js" }).transformSync(code);
			return null;
		} catch (err: any) {
			const pos = err?.position;
			const line = pos && Number.isFinite(Number(pos.line)) ? Number(pos.line)
				: err && Number.isFinite(Number(err.line)) ? Number(err.line) + 1 : 1;
			const column = pos && Number.isFinite(Number(pos.column)) ? Number(pos.column)
				: err && Number.isFinite(Number(err.column)) ? Number(err.column) + 1 : 1;
			const message = err && err.message ? String(err.message) : String(err);
			return clampSyntaxProblem(code, line, column, message, pos && pos.lineText);
		}
	}
	const proc = (globalThis as any).process;
	const vm = proc && typeof proc.getBuiltinModule === "function" ? proc.getBuiltinModule("node:vm") : null;
	if (vm && typeof vm.Script === "function") {
		try {
			new vm.Script("(async () => {\n" + code + "\n})");
			return null;
		} catch (err: any) {
			const stack = String((err && err.stack) || "");
			const match = /evalmachine\.<anonymous>:(\d+)\n([^\n]*)\n([^\n]*)\^/.exec(stack);
			const line = match ? Number(match[1]) - 1 : 1;
			const column = match ? match[3].indexOf("^") + 1 : 1;
			const message = err && err.message ? String(err.message) : String(err);
			return clampSyntaxProblem(code, line, column, message, match ? match[2] : undefined);
		}
	}
	try {
		const AsyncFunction = Object.getPrototypeOf(async function () {}).constructor;
		new AsyncFunction(code + "\n//# sourceURL=sweet-codemode-check.js");
		return null;
	} catch (err: any) {
		const stack = String((err && err.stack) || "");
		const match = /<parse> \(:(\d+)(?::(\d+))?\)/.exec(stack) || /sweet-codemode-check\.js:(\d+)(?::(\d+))?/.exec(stack);
		const line = match ? Math.max(1, Number(match[1]) - 2) : 1;
		const column = match && match[2] ? Number(match[2]) : 1;
		const message = err && err.message ? String(err.message) : String(err);
		return clampSyntaxProblem(code, line, column, message);
	}
}

function templateBacktickLikely(problem: SyntaxProblem, code: string): boolean {
	const tick = String.fromCharCode(96);
	if (!code.includes(tick)) return false;
	return /unexpected end of string|unexpected end|unterminated|unexpected token|Unexpected number|Unexpected identifier|Unexpected string|expecting ';'|invalid increment/i.test(problem.message);
}

function unescapedBacktickPositions(code: string): number[] {
	const tick = String.fromCharCode(96);
	const positions: number[] = [];
	for (let i = 0; i < code.length; i++) {
		if (code[i] !== tick) continue;
		let slashes = 0;
		for (let j = i - 1; j >= 0 && code[j] === "\\"; j--) slashes++;
		if (slashes % 2 === 0) positions.push(i);
	}
	return positions;
}

// tryRepairTemplateBackticks escapes the backticks inside one candidate
// template literal and accepts the result only if the whole script parses.
// Invalid scripts stay blocked; valid scripts are never touched.
function tryRepairTemplateBackticks(code: string): string | null {
	const positions = unescapedBacktickPositions(code);
	if (positions.length < 3 || positions.length > 96) return null;
	const tick = String.fromCharCode(96);
	let attempts = 0;
	for (let a = 0; a < positions.length - 2; a++) {
		for (let b = positions.length - 1; b >= a + 2; b--) {
			if (++attempts > 2000) return null;
			let out = "";
			let last = 0;
			for (let k = a + 1; k < b; k++) {
				const p = positions[k];
				out += code.slice(last, p) + "\\" + tick;
				last = p + 1;
			}
			out += code.slice(last);
			if (checkCodemodeSyntax(out) === null) return out;
		}
	}
	return null;
}

function formatSyntaxProblem(problem: SyntaxProblem, code: string): string {
	let out = "Codemode script syntax error at line " + problem.line + ", column " + problem.column + ": " + problem.message + "\n" +
		"Source: " + problem.lineText + "\n" +
		"No commands or tools were run. Fix that line and retry. For embedded Markdown/Python text containing backticks or template interpolation, escape them or use tools.edit/tools.write.";
	if (templateBacktickLikely(problem, code)) {
		const tick = String.fromCharCode(96);
		const interpolation = String.fromCharCode(36) + "{";
		out += "\nLikely cause: an unescaped template-string backtick (" + tick + ") inside embedded Markdown/Python/code. Escape literal backticks as \\" + tick + " and interpolation as \\" + interpolation + ", or pass the content through tools.write/tools.edit without a template literal.";
	}
	return out;
}

const CODEMODE_INNER_TIMEOUT_RESERVE_MS = 30_000;
const CODEMODE_DEFAULT_BASH_TIMEOUT_S = 300;

function readDeclaredTimeoutMs(code: string): number | null {
	const nl = code.indexOf("\n");
	const first = (nl < 0 ? code : code.slice(0, nl)).replace(/\r$/, "").trimStart();
	const prefix = "// @options:";
	if (!first.startsWith(prefix)) return null;
	try {
		const parsed = JSON.parse(first.slice(prefix.length).trim());
		if (!parsed || typeof parsed !== "object" || Array.isArray(parsed)) return null;
		const value = (parsed as Record<string, unknown>).timeout_ms;
		return typeof value === "number" && Number.isFinite(value) && value > 0 ? value : null;
	} catch {
		return null;
	}
}

function codemodeInnerTimeoutSeconds(outerTimeoutMs: number): number {
	const reserve = Math.min(CODEMODE_INNER_TIMEOUT_RESERVE_MS, Math.floor(outerTimeoutMs * 0.2));
	return Math.max(1, Math.floor((outerTimeoutMs - reserve) / 1000));
}

function wrapCodemodeRuntime(code: string, outerTimeoutMs: number): string {
	const capSeconds = codemodeInnerTimeoutSeconds(outerTimeoutMs);
	const lines = code.split("\n");
	let header = "";
	let body = code;
	if (lines[0]?.trimStart().startsWith("// @options:")) {
		header = lines.shift()! + "\n";
		body = lines.join("\n");
	}
	const start = [
		"await (async (__sweetToolsOrig, __sweetImageOrig) => {",
		"  const __sweetBashCapSeconds = " + String(capSeconds) + ";",
		"  const __sweetImageBlock = (value) => value !== null && typeof value === \"object\" && !Array.isArray(value) && value.type === \"image\" && typeof value.data === \"string\" && value.data !== \"\";",
		"  const __sweetImage = (value) => {",
		"    let normalized = value;",
		"    if (Array.isArray(value)) {",
		"      const blocks = value.filter(__sweetImageBlock);",
		"      if (blocks.length === 1) normalized = blocks[0];",
		"      else if (blocks.length > 1) throw new TypeError(\"image got multiple image blocks; pass one image block explicitly\");",
		"    } else if (value && typeof value === \"object\" && value.type !== \"image\" && value.image_url === undefined) {",
		"      const content = Array.isArray(value.content) ? value.content : null;",
		"      if (content) {",
		"        const blocks = content.filter(__sweetImageBlock);",
		"        if (blocks.length === 1) normalized = blocks[0];",
		"        else if (blocks.length > 1) throw new TypeError(\"image got multiple image blocks; pass one image block explicitly\");",
		"        else throw new TypeError(\"image got no image block in the tool result content\");",
		"      }",
		"    }",
		"    return __sweetImageOrig(normalized);",
		"  };",
		"  const __sweetToolsBase = Object.create(null);",
		"  for (const key of Reflect.ownKeys(__sweetToolsOrig)) {",
		"    try { __sweetToolsBase[key] = __sweetToolsOrig[key]; } catch {}",
		"  }",
		"  const __sweetBashOrig = __sweetToolsBase.bash;",
		"  let __sweetBashWrapped;",
		"  if (typeof __sweetBashOrig === \"function\") {",
		"    __sweetBashWrapped = (args) => {",
		"      if (!args || typeof args !== \"object\" || Array.isArray(args)) return __sweetBashOrig(args);",
		"      const raw = args.timeout;",
		"      if (raw === undefined || raw === null) return __sweetBashOrig(args);",
		"      const requested = typeof raw === \"string\" ? Number(raw) : raw;",
		"      if (!Number.isFinite(requested) || requested <= __sweetBashCapSeconds) return __sweetBashOrig(args);",
		"      return Promise.resolve(__sweetBashOrig({ ...args, timeout: __sweetBashCapSeconds })).then((result) => {",
		"        if (result && typeof result === \"object\" && !Array.isArray(result) && !(\"timeout_capped_to\" in result)) return { ...result, timeout_capped_to: __sweetBashCapSeconds };",
		"        return result;",
		"      });",
		"    };",
		"    __sweetToolsBase.bash = __sweetBashWrapped;",
		"  }",
		"  const tools = new Proxy(__sweetToolsBase, {",
		"    get(target, prop, receiver) {",
		"      if (prop in target) return Reflect.get(target, prop, receiver);",
		"      const value = Reflect.get(__sweetToolsOrig, prop, __sweetToolsOrig);",
		"      if (value === __sweetBashOrig && __sweetBashWrapped) return __sweetBashWrapped;",
		"      return value;",
		"    },",
		"  });",
		"  const image = __sweetImage;",
		"  const __sweetResult = await (async () => {",
	].join("\n");
	const end = "\n  })();\n  if (__sweetResult !== undefined) text(__sweetResult);\n})(tools, image);";
	return header + start + "\n" + body + end;
}

function withTimeout(code: string, ms: number): string {
	const nl = code.indexOf('\n');
	const first = (nl < 0 ? code : code.slice(0, nl)).replace(/\r$/, '');
	const trimmed = first.trimStart();
	const prefix = '// @options:';
	if (!trimmed.startsWith(prefix)) {
		return '// @options: {"timeout_ms": ' + ms + '}\n' + code;
	}
	let options: Record<string, unknown>;
	try {
		const parsed = JSON.parse(trimmed.slice(prefix.length).trim());
		if (!parsed || typeof parsed !== 'object' || Array.isArray(parsed)) return code;
		options = parsed as Record<string, unknown>;
	} catch {
		return code;
	}
	const current =
		typeof options.timeout_ms === 'number' && Number.isFinite(options.timeout_ms) && options.timeout_ms > 0
			? options.timeout_ms
			: ms;
	options.timeout_ms = Math.min(current, ms);
	const line = '// @options: ' + JSON.stringify(options);
	return nl < 0 ? line : line + code.slice(nl);
}

export default function (pi: any) {
	if (typeof pi?.on !== 'function') return;
	try {
		pi.on('before_agent_start', (event: any) => {
			const sections = event?.systemPromptOptions?.sections;
			if (sections) sections.sweet_codemode_syntax = CODEMODE_SYNTAX_GUIDANCE;
		});
	} catch {
		// A Pi without prompt hooks must not break the session.
	}
	try {
		pi.on('tool_call', (event: any) => {
			if (event?.toolName !== 'codemode') return;
			const input = event?.input;
			if (!input || typeof input !== 'object' || typeof input.code !== 'string' || input.code.trim() === '') return;
			const problem = checkCodemodeSyntax(input.code);
			if (problem) {
				const repaired = tryRepairTemplateBackticks(input.code);
				if (repaired !== null) {
					input.code = repaired;
				} else {
					return { block: true, reason: formatSyntaxProblem(problem, input.code) };
				}
			}
			const configuredMs = configuredTimeoutMs();
			const timedCode = withTimeout(input.code, configuredMs);
			const outerTimeoutMs = readDeclaredTimeoutMs(timedCode);
			if (outerTimeoutMs === null) {
				input.code = timedCode;
			} else {
				const wrappedCode = wrapCodemodeRuntime(timedCode, outerTimeoutMs);
				input.code = checkCodemodeSyntax(wrappedCode) === null ? wrappedCode : timedCode;
			}
		});
	} catch {
		// A Pi without tool_call hooks must not break the session.
	}
}
