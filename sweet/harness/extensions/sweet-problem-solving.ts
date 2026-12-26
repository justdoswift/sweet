import { Type } from "typebox";
import { spawnSync } from "node:child_process";
import { existsSync, readFileSync, readdirSync, statSync } from "node:fs";
import { join, basename } from "node:path";

const PROBLEM_SOLVING_GUIDANCE = [
  "## General problem-solving protocol",
  "",
  "For any error, regression, failure, unexpected behavior, or unfamiliar system, use the same evidence-driven loop:",
  "- Start from direct evidence before forming conclusions: inspect the reported phenomena, existing logs or session records when relevant, repository state, and the smallest relevant code path. Prefer one compact read-only overview over many scattered probes.",
  "- Turn the description into the smallest concrete reproduction. Verify what actually happens rather than relying on a guessed mechanism.",
  "- Maintain a small explicit model of the problem: observed facts, reproduction, candidate causes, and what evidence would separate them. Drop hypotheses contradicted by evidence immediately.",
  "- Prefer the next probe with the highest information gain. Avoid repeating equivalent queries, broad recursive scans of unrelated trees, or dumping large binaries into context; bound paths, excludes, and output, and keep full data retrievable when needed.",
  "- Once a reproducible failure and its root cause are supported by direct evidence, make the smallest coherent correct fix and verify it. Treat further investigation of distant history as optional unless it is needed to keep the fix correct.",
  "- Preserve quality: no speculative behavior changes, cover the real edge cases with regression tests, run the relevant checks and full test suite, and report what was verified.",
].join("\n");

const FINISH_CHECK_GUIDANCE = [
  "## Finishing checks",
  "",
  "- Before your final answer, re-read the task's explicit requirements and mechanically check each one against the deliverable: exact filenames and paths, required syntax or literal tokens (a missing prefix/suffix or quoting difference can fail a strict checker), line counts, formats, and required fields. Functional equivalence is not enough when the task requires a literal form.",
  "- Verify with the requested runner and format, not a proxy. For transformations, test invariants and negative cases: unrelated or benign inputs must stay unchanged (byte-for-byte when preservation is required), and edge or boundary cases must match the specification.",
  "- Do not rely on a single example when multiple interpretations produce the same result on it; resolve ambiguity from model/training code, schemas, documentation, or multiple representative samples.",
  "- For transcription or extraction from images or ambiguous text, cross-check ambiguous characters and fields with a second independent view or a programmatic check before finalizing.",
  "- If a check fails, fix the deliverable and re-check once; do not report success based only on your earlier reasoning.",
].join("\n");

function run(cmd: string, args: string[], cwd: string): string {
  try {
    const r = spawnSync(cmd, args, { cwd, encoding: "utf-8", timeout: 4000, maxBuffer: 2 * 1024 * 1024 });
    return String((r && r.stdout) || "").trim();
  } catch {
    return "";
  }
}

function listFiles(root: string, out: Array<{ p: string; m: number; s: number }>, depth = 0): void {
  if (!root || depth > 4 || !existsSync(root)) return;
  let entries: any[] = [];
  try { entries = readdirSync(root, { withFileTypes: true }); } catch { return; }
  for (const e of entries) {
    const p = join(root, String(e.name));
    let st: any;
    try { st = statSync(p); } catch { continue; }
    if (st.isDirectory()) listFiles(p, out, depth + 1);
    else if (st.isFile() && /\.(jsonl|log|txt)$/i.test(String(e.name)) && st.size > 0) out.push({ p, m: st.mtimeMs, s: st.size });
  }
}

function summarizeJsonl(path: string): string {
  try {
    const st = statSync(path);
    if (st.size > 32 * 1024 * 1024) return basename(path) + " (too large to summarize)";
    const text = readFileSync(path, "utf-8");
    const lines = text.split(/\r?\n/).filter(Boolean);
    const types: Record<string, number> = {};
    let firstTs = "", lastTs = "";
    const compactions: string[] = [];
    const lastEntries: string[] = [];
    for (let i = 0; i < lines.length; i++) {
      let o: any;
      try { o = JSON.parse(lines[i]); } catch { continue; }
      const t = String(o.type || (o.event && o.event.type) || "?");
      types[t] = (types[t] || 0) + 1;
      const ts = String(o.timestamp || o.time || "");
      if (ts) { if (!firstTs) firstTs = ts; lastTs = ts; }
      if (t === "compaction") compactions.push(ts + " tokensBefore=" + String(o.tokensBefore ?? "?"));
      if (i >= lines.length - 4) {
        const m = o.message || {};
        let txt = "";
        if (m && Array.isArray(m.content)) {
          for (const c of m.content) if (c && c.type === "text" && c.text) { txt += String(c.text).slice(0, 80); break; }
        }
        lastEntries.push(t + (m.role ? ":" + m.role : "") + (txt ? " " + txt.replace(/\s+/g, " ") : ""));
      }
    }
    const top = Object.entries(types).sort((a, b) => b[1] - a[1]).slice(0, 7).map(([k, v]) => k + "=" + v).join(", ");
    return [
      basename(path) + "  " + Math.round(st.size / 1024) + "KB  entries=" + lines.length,
      firstTs ? "  time=" + firstTs + " .. " + lastTs : "",
      "  types: " + top,
      compactions.length ? "  compactions: " + compactions.slice(-4).join(" | ") : "",
      lastEntries.length ? "  tail: " + lastEntries.join(" || ") : "",
    ].filter(Boolean).join("\n");
  } catch (e: any) {
    return basename(path) + " (unreadable: " + String((e && e.message) || e) + ")";
  }
}

function snapshotText(): string {
  const cwd = process.cwd();
  const parts: string[] = [];
  parts.push("cwd: " + cwd);
  const branch = run("git", ["branch", "--show-current"], cwd);
  const status = run("git", ["status", "--short"], cwd);
  const log = run("git", ["log", "--oneline", "-5"], cwd);
  parts.push("git branch: " + (branch || "(detached)"));
  parts.push("git status:\n" + (status || "(clean)"));
  parts.push("recent commits:\n" + (log || "(none)"));
  try {
    const top = readdirSync(cwd).filter((n) => !n.startsWith(".") || n === ".gitignore").slice(0, 40).join(", ");
    parts.push("top-level: " + top);
  } catch {}
  const recent: Array<{ p: string; m: number; s: number }> = [];
  const home = process.env.HOME || "";
  const roots = [
    process.env.SWEET_LOG_DIR || "",
    home ? join(home, ".local", "share", "sweet", "logs") : "",
    home ? join(home, ".pi", "agent", "sessions") : "",
  ].filter(Boolean);
  for (const r of roots) listFiles(r, recent);
  recent.sort((a, b) => b.m - a.m);
  parts.push("\nrecent log/session files (HOME data):");
  if (!recent.length) parts.push("(none found)");
  for (const f of recent.slice(0, 5)) {
    parts.push("- " + f.p);
    parts.push(summarizeJsonl(f.p).split("\n").map((l) => "    " + l).join("\n"));
  }
  let out = parts.join("\n");
  if (out.length > 7000) out = out.slice(0, 7000) + "\n[snapshot truncated; query specific files if needed]";
  return out;
}

export default function sweetProblemSolving(pi: any) {
  try {
    if (typeof pi?.on === "function") {
      pi.on("before_agent_start", (event: any) => {
        const s = event?.systemPromptOptions?.sections;
        if (s) {
          s.sweet_problem_solving = PROBLEM_SOLVING_GUIDANCE;
          s.sweet_finishing = FINISH_CHECK_GUIDANCE;
        }
      });
    }
    if (typeof pi?.registerTool === "function") {
      pi.registerTool({
        name: "workspace_snapshot",
        label: "Workspace Snapshot",
        description: "Read-only compact snapshot of the current workspace (git state, top-level files) and recent log/session files under HOME, including JSONL entry counts and timeline highlights. Use once at the start of an incident/debugging task to collect direct evidence cheaply; then inspect specific files as needed.",
        promptSnippet: "workspace_snapshot: one bounded read-only overview of workspace and recent logs/sessions",
        promptGuidelines: ["At the start of an incident/debugging task, prefer one workspace_snapshot call to locate relevant logs/session records and recent repository changes instead of broad recursive scans."],
        parameters: Type.Object({}),
        async execute(_id: string, _params: any) {
          return { content: [{ type: "text", text: snapshotText() }], details: {} };
        },
      });
    }
  } catch {
    // A Pi without prompt sections or custom tools must not break the session.
  }
}
