// Written by gexi. Sweet's web_fetch tool: a small, dependency-free way to
// read a URL (docs, specs, changelogs) from bash-only environments such as
// task containers where curl/wget are missing but python3 exists.
// Disabled with SWEET_WEB_FETCH=0.
import { Type } from "typebox";

const MAX_CHARS = 12000;

const PY_FETCH = [
	"import sys, urllib.request",
	"url = sys.argv[1]",
	"req = urllib.request.Request(url, headers={'User-Agent': 'Mozilla/5.0 (Sweet web_fetch)'})",
	"try:",
	"    data = urllib.request.urlopen(req, timeout=15).read()",
	"except Exception as e:",
	"    print('FETCH_ERROR: %s: %s' % (type(e).__name__, e)); sys.exit(1)",
	"sys.stdout.buffer.write(data)",
].join("\n");

function htmlToText(html: string): string {
	let s = html;
	s = s.replace(/<script[\s\S]*?<\/script>/gi, " ");
	s = s.replace(/<style[\s\S]*?<\/style>/gi, " ");
	s = s.replace(/<[^>]+>/g, " ");
	s = s.replace(/&nbsp;/g, " ").replace(/&amp;/g, "&").replace(/&lt;/g, "<").replace(/&gt;/g, ">").replace(/&quot;/g, '"').replace(/&#39;/g, "'");
	s = s.replace(/\s+/g, " ").trim();
	return s;
}

export default function (pi: any) {
	if (typeof pi?.registerTool !== "function" || typeof pi?.exec !== "function") return;
	if (process.env.SWEET_WEB_FETCH === "0") return;
	try {
		pi.registerTool({
			name: "web_fetch",
			label: "Web Fetch",
			description:
				"Fetch a URL and return its readable text (HTML tags stripped, truncated). Use it to read official docs, specs, or changelogs before guessing about an API, version, or formula. Works with python3 only (no curl needed).",
			promptSnippet: "web_fetch: read a URL (docs/specs) as text before guessing",
			promptGuidelines: [
				"When a task points to a URL, or you are unsure about an API, version, or spec detail, fetch the official docs with web_fetch before guessing.",
			],
			parameters: Type.Object({
				url: Type.String({ description: "Absolute http(s) URL to fetch." }),
			}),
			async execute(_toolCallId: string, params: any, signal: any) {
				const url = String(params?.url ?? "").trim();
				if (!/^https?:\/\//i.test(url)) {
					return { content: [{ type: "text", text: "web_fetch: url must be an absolute http(s) URL" }], details: {}, isError: true };
				}
				const result = await pi.exec("python3", ["-c", PY_FETCH, url], { signal, timeout: 30000 });
				if (result.code !== 0) {
					const msg = (result.stderr || result.stdout || "fetch failed").slice(0, 500);
					return { content: [{ type: "text", text: "web_fetch failed: " + msg }], details: { code: result.code }, isError: true };
				}
				const raw = String(result.stdout || "");
				const text = /<\/?(html|body|div|p|li|script)/i.test(raw) ? htmlToText(raw) : raw.trim();
				const out = text.length > MAX_CHARS ? text.slice(0, MAX_CHARS) + "\n[truncated]" : text;
				return { content: [{ type: "text", text: out }], details: { chars: out.length }, isError: false };
			},
		});
	} catch {
		// A Pi without custom tool registration must not break the session.
	}
}
