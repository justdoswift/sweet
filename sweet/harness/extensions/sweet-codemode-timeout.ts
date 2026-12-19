// Written by gexi. Pi 1.10's codemode executor passes Infinity as the
// sandbox timeout when a script has no // @options line, which disables the
// sandbox's own 300s timer and lets a hung worker/nested call wait forever.
// This extension injects (or caps) a finite timeout_ms on every codemode call.
const DEFAULT_CODEMODE_TIMEOUT_MS = 120_000;

function configuredTimeoutMs(): number {
	const raw = Number(process.env.SWEET_CODEMODE_TIMEOUT_MS ?? '');
	return Number.isFinite(raw) && raw > 0 ? Math.round(raw) : DEFAULT_CODEMODE_TIMEOUT_MS;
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
		pi.on('tool_call', (event: any) => {
			if (event?.toolName !== 'codemode') return;
			const input = event?.input;
			if (!input || typeof input !== 'object' || typeof input.code !== 'string' || input.code.trim() === '') return;
			input.code = withTimeout(input.code, configuredTimeoutMs());
		});
	} catch {
		// A Pi without tool_call hooks must not break the session.
	}
}
