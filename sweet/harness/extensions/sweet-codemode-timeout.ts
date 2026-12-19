// Written by gexi. Pi 1.10's codemode executor passes Infinity as the
// sandbox timeout when a script has no // @options line, which disables the
// sandbox's own 300s timer and lets a hung worker/nested call wait forever.
// This extension injects (or caps) a finite timeout_ms on every codemode call.
// Experimental 0.0.6-beta additionally preflights JavaScript syntax before
// injection/execution and reports the original line, column and source line.
// Bash's default is 300s. Give the script a 30s turnaround after an inner
// timeout returns a soft result, so the outer sandbox timer does not kill the
// whole script before the nested tool can respond.
const DEFAULT_CODEMODE_TIMEOUT_MS = 330_000;

const CODEMODE_SYNTAX_GUIDANCE = [
	"## Codemode script syntax",
	"",
	"- codemode executes JavaScript. If you embed shell, Python, or Markdown text inside a JS template string, escape every literal backtick as " +
		String.fromCharCode(92) + String.fromCharCode(96) +
		" and every template interpolation marker as " + String.fromCharCode(92) + "$" + "{...}; or avoid a template string entirely.",
	"- For files containing Markdown backticks, prefer tools.edit or tools.write instead of embedding a Python heredoc inside bash.",
	"- A syntax error stops the script before any tool call runs. The error reports the original script line and column; fix that line and retry.",
].join("\n");

function syntaxGuardActive(): boolean {
	const v = (process.env.SWEET_HARNESS_VERSION ?? "").trim().toLowerCase();
	if (v === "0.0.6-beta" || v === "6" || v === "f6") return true;
	if (v === "0.0.1" || v === "1" || v === "f" || v === "f1" || v === "0.0.2" || v === "2" || v === "f2") return false;
	return (process.env.SWEET_PLAN_VARIANT ?? "").trim().toLowerCase() === "f6";
}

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

function formatSyntaxProblem(problem: SyntaxProblem): string {
	return "Codemode script syntax error at line " + problem.line + ", column " + problem.column + ": " + problem.message + "\n" +
		"Source: " + problem.lineText + "\n" +
		"No commands or tools were run. Fix that line and retry. For embedded Markdown/Python text containing backticks or template interpolation, escape them or use tools.edit/tools.write.";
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
	if (syntaxGuardActive()) {
		try {
			pi.on('before_agent_start', (event: any) => {
				const sections = event?.systemPromptOptions?.sections;
				if (sections) sections.sweet_codemode_syntax = CODEMODE_SYNTAX_GUIDANCE;
			});
		} catch {
			// A Pi without prompt hooks must not break the session.
		}
	}
	try {
		pi.on('tool_call', (event: any) => {
			if (event?.toolName !== 'codemode') return;
			const input = event?.input;
			if (!input || typeof input !== 'object' || typeof input.code !== 'string' || input.code.trim() === '') return;
			if (syntaxGuardActive()) {
				const problem = checkCodemodeSyntax(input.code);
				if (problem) return { block: true, reason: formatSyntaxProblem(problem) };
			}
			input.code = withTimeout(input.code, configuredTimeoutMs());
		});
	} catch {
		// A Pi without tool_call hooks must not break the session.
	}
}
