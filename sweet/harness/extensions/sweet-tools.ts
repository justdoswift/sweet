/**
 * Sweet's tool layer: the improved bash/read/edit/write tools used by the
 * stable harness.
 *
 * It replaces Pi's four default tools:
 *
 *   bash   default timeout, stated in the tool description and in the result; on timeout only the
 *          foreground command is stopped, background jobs (`cmd &`, nohup, setsid, daemons) keep
 *          running; `background: true` starts a long command detached and returns its pid, log
 *          and status files immediately; output goes to a file, so a chatty background job can
 *          neither block the call nor die of SIGPIPE; long output keeps 1/3 head + 2/3 tail, cut on
 *          line boundaries, with the full output saved and a `sed -n` hint; carriage-return
 *          progress bars are collapsed.
 *   read   Pi's read, but an image result names its file.
 *   edit   Pi's multi-edit, but the result shows the changed lines (no bare "success").
 *   write  Pi's write, but the result says what was written.
 *   all    common argument aliases (file_path, cmd, old_string, ...) are accepted; anything else
 *          fails with Pi's validation error, which names the expected parameter.
 *
 * Settings (environment): SWEET_BASH_TIMEOUT / OPPI_BASH_TIMEOUT (seconds, default 300),
 * SWEET_SEARCH_TIMEOUT / OPPI_SEARCH_TIMEOUT (seconds, default 10, caps recursive and git history searches),
 * SWEET_NETWORK_TIMEOUT / OPPI_NETWORK_TIMEOUT (seconds, default 30, first timeout for downloads/installs),
 * SWEET_NETWORK_MAX_TIMEOUT / OPPI_NETWORK_MAX_TIMEOUT (seconds, default 600, ceiling for downloads/installs),
 * SWEET_MAX_OUTPUT_CHARS / OPPI_MAX_OUTPUT_CHARS (default 12000),
 * SWEET_OUTPUT_DIR / OPPI_OUTPUT_DIR (default /tmp/sweet-output),
 * SWEET_TIME_BUDGET_SEC (total run budget), SWEET_BUDGET_RESERVE_FRACTION (default 0.2),
 * SWEET_SETUP_BUDGET_FRACTION (default 0.25), SWEET_SETUP_MAX_FAILURES (default 2).
 */
import { spawn, spawnSync } from "node:child_process";
import { closeSync, copyFileSync, existsSync, mkdirSync, openSync, readFileSync, readSync, readdirSync, statSync, unlinkSync } from "node:fs";
import { join, resolve } from "node:path";
import {
	createEditToolDefinition,
	createReadToolDefinition,
	createWriteToolDefinition,
	type ExtensionAPI,
} from "@earendil-works/pi-coding-agent";
import { Type } from "typebox";

const num = (names: string[], fallback: number) => {
	for (const name of names) {
		const value = Number(process.env[name]);
		if (Number.isFinite(value) && value > 0) return value;
	}
	return fallback;
};
const DEFAULT_TIMEOUT_S = num(["SWEET_BASH_TIMEOUT", "OPPI_BASH_TIMEOUT"], 300);
const MAX_TIMEOUT_S = 24 * 3600;
const MAX_OUTPUT_CHARS = num(["SWEET_MAX_OUTPUT_CHARS", "OPPI_MAX_OUTPUT_CHARS"], 12_000);
const OUTPUT_DIR = process.env.SWEET_OUTPUT_DIR || process.env.OPPI_OUTPUT_DIR || "/tmp/sweet-output";
const KILL_GRACE_MS = 2_000;
const EDIT_SNIPPET_CHARS = 3_000;
const IS_LINUX = process.platform === "linux";
const TIME_BUDGET_ENV = "SWEET_TIME_BUDGET_SEC";
const BUDGET_RESERVE_FRACTION_ENV = "SWEET_BUDGET_RESERVE_FRACTION";
const SETUP_BUDGET_FRACTION_ENV = "SWEET_SETUP_BUDGET_FRACTION";
const SETUP_MAX_FAILURES_ENV = "SWEET_SETUP_MAX_FAILURES";
// Installs and downloads are the usual way a run spends a large part of its
// budget. They get a shared setup budget and a small circuit breaker so a
// failed package attempt does not turn into an endless retry chain.
const SETUP_COMMAND_RE =
	/(?:^|[;&|]\s*|\n\s*)(?:sudo\s+)?(?:apt-get|apt|pip3?|python3?\s+-m\s+pip|npm|pnpm|yarn|brew|cargo|go|gem|composer|bundle|nvm|rustup)\s+(?:install|ci|add|update|upgrade)\b|(?:^|[;&|]\s*|\n\s*)(?:sudo\s+)?uv\s+(?:pip\s+)?(?:install|add)\b|(?:^|[;&|]\s*|\n\s*)(?:sudo\s+)?git\s+clone\b|(?:^|[;&|]\s*|\n\s*)(?:sudo\s+)?(?:curl|wget)\b/i;

function positiveEnv(name: string): number {
	const value = Number(process.env[name] ?? "");
	return Number.isFinite(value) && value > 0 ? value : 0;
}

function fractionEnv(name: string, fallback: number): number {
	const raw = process.env[name];
	if (raw === undefined || raw.trim() === "") return fallback;
	const value = Number(raw);
	return Number.isFinite(value) && value >= 0 && value < 1 ? value : fallback;
}

function intEnv(name: string, fallback: number): number {
	const value = Number(process.env[name] ?? "");
	return Number.isInteger(value) && value >= 1 ? value : fallback;
}

function isSetupCommand(command: string): boolean {
	return SETUP_COMMAND_RE.test(command);
}

let budgetStartedAt = Date.now();
let setupSeconds = 0;
let setupFailures = 0;

function resetBudgetClock(): void {
	budgetStartedAt = Date.now();
	setupSeconds = 0;
	setupFailures = 0;
}

interface BudgetSnapshot {
	budget: number;
	elapsed: number;
	remaining: number;
	reserve: number;
}

function budgetSnapshot(): BudgetSnapshot | null {
	const budget = positiveEnv(TIME_BUDGET_ENV);
	if (budget <= 0) return null;
	const elapsed = Math.max(0, (Date.now() - budgetStartedAt) / 1000);
	const remaining = Math.max(0, budget - elapsed);
	const reserve = budget * fractionEnv(BUDGET_RESERVE_FRACTION_ENV, 0.2);
	return { budget, elapsed, remaining, reserve };
}

function budgetBlocked(text: string, details: Record<string, unknown>) {
	return {
		content: [{ type: "text" as const, text }],
		details: { blocked: true, ...details },
		isError: true,
	};
}

// ---------------------------------------------------------------------------------------------
// Argument aliases: what models from other harnesses send. Unknown keys are left for Pi's validator.
// ---------------------------------------------------------------------------------------------

function alias(args: unknown, map: Record<string, string>): unknown {
	if (!args || typeof args !== "object" || Array.isArray(args)) return args;
	const out: Record<string, unknown> = { ...(args as Record<string, unknown>) };
	for (const [from, to] of Object.entries(map)) {
		if (from in out && !(to in out)) out[to] = out[from];
		if (from in out) delete out[from];
	}
	return out;
}

/**
 * After aliasing: a missing required argument fails here with a message that lists every parameter,
 * instead of reaching the tool (or Pi's validator, which names only the missing one).
 */
function requireArgs(tool: string, args: unknown, params: Record<string, string>, required: string[]): unknown {
	if (!args || typeof args !== "object" || Array.isArray(args)) return args;
	const given = args as Record<string, unknown>;
	const missing = required.filter((name) => given[name] === undefined);
	if (missing.length === 0) return args;
	const unknown = Object.keys(given).filter((k) => !(k in params));
	const expected = Object.entries(params)
		.map(([name, type]) => `${name} (${type}${required.includes(name) ? ", required" : ", optional"})`)
		.join(", ");
	throw new Error(
		`${tool}: missing required argument ${missing.map((m) => `"${m}"`).join(", ")}.` +
			(unknown.length ? ` Unknown argument ${unknown.map((u) => `"${u}"`).join(", ")}.` : "") +
			` ${tool} takes: ${expected}.`,
	);
}

const PATH_ALIASES = { file_path: "path", filePath: "path", filename: "path", file: "path", absolute_path: "path" };

// ---------------------------------------------------------------------------------------------
// Output shaping
// ---------------------------------------------------------------------------------------------

/** Keep what a terminal would show: text after the last carriage return on each line (progress bars). */
export function collapseCarriageReturns(text: string): string {
	if (!text.includes("\r")) return text;
	return text
		.replace(/\r\n/g, "\n")
		.split("\n")
		.map((line) => {
			const parts = line.split("\r");
			for (let i = parts.length - 1; i >= 0; i--) if (parts[i] !== "") return parts[i];
			return "";
		})
		.join("\n");
}

function countLines(text: string): number {
	if (text === "") return 0;
	let n = 0;
	for (let i = text.indexOf("\n"); i !== -1; i = text.indexOf("\n", i + 1)) n++;
	return n + (text.endsWith("\n") ? 0 : 1);
}

/**
 * Cut `text` to about `limit` chars, keeping 1/3 head and 2/3 tail on line boundaries, with a marker
 * in the middle. `fullPath` is where the complete output is saved.
 */
export function truncateMiddle(text: string, limit: number, fullPath?: string): { text: string; truncated: boolean } {
	if (text.length <= limit) return { text, truncated: false };
	const headBudget = Math.floor(limit / 3);
	const tailBudget = limit - headBudget;
	let headEnd = text.lastIndexOf("\n", headBudget);
	if (headEnd < headBudget / 2) headEnd = headBudget; // one very long line: cut inside it
	else headEnd += 1;
	let tailStart = text.indexOf("\n", text.length - tailBudget);
	if (tailStart === -1 || tailStart - (text.length - tailBudget) > tailBudget / 2) tailStart = text.length - tailBudget;
	else tailStart += 1;
	const head = text.slice(0, headEnd);
	const tail = text.slice(tailStart);
	const firstOmitted = countLines(head) + (head.endsWith("\n") || head === "" ? 1 : 0);
	const totalLines = countLines(text);
	const lastOmitted = totalLines - countLines(tail) + (tail.startsWith("\n") ? 0 : text[tailStart - 1] === "\n" ? 0 : 1);
	const omittedChars = tailStart - headEnd;
	const where = fullPath
		? ` Full output (${totalLines} lines): ${fullPath}. Search it with grep -n PATTERN ${fullPath}, or print a range with sed -n 'START,ENDp' ${fullPath}.`
		: "";
	const marker = `${head.endsWith("\n") ? "" : "\n"}[... ${omittedChars} chars omitted (lines ${firstOmitted}-${Math.max(firstOmitted, lastOmitted)} of ${totalLines}).${where} ...]\n`;
	return { text: head + marker + tail, truncated: true };
}

// ---------------------------------------------------------------------------------------------
// Processes
// ---------------------------------------------------------------------------------------------

const SIGINT_BIT = 1n << 1n; // signal 2 -> bit 1 of the SigIgn mask

/** Pids in process group `pgid` (Linux: /proc; elsewhere: ps). */
function groupMembers(pgid: number): number[] {
	if (existsSync("/proc/self/stat")) {
		const pids: number[] = [];
		for (const entry of readdirSync("/proc")) {
			if (!/^\d+$/.test(entry)) continue;
			try {
				const stat = readFileSync(`/proc/${entry}/stat`, "utf8");
				const fields = stat.slice(stat.lastIndexOf(")") + 2).split(" ");
				if (Number(fields[2]) === pgid) pids.push(Number(entry)); // state ppid pgrp ...
			} catch {}
		}
		return pids;
	}
	const ps = spawnSync("ps", ["-A", "-o", "pid=,pgid="], { encoding: "utf8" });
	return (ps.stdout || "")
		.split("\n")
		.map((line) => line.trim().split(/\s+/).map(Number))
		.filter(([pid, group]) => group === pgid && pid > 0)
		.map(([pid]) => pid);
}

/**
 * A process the shell started with `&`: a non-interactive shell runs asynchronous commands with
 * SIGINT ignored, and an ignored signal stays ignored across exec. (Linux only; elsewhere: false.)
 */
function isBackgroundJob(pid: number): boolean {
	try {
		const status = readFileSync(`/proc/${pid}/status`, "utf8");
		const mask = /SigIgn:\s*([0-9a-f]+)/.exec(status)?.[1];
		return mask !== undefined && (BigInt(`0x${mask}`) & SIGINT_BIT) !== 0n;
	} catch {
		return false;
	}
}

const signal = (pid: number, sig: NodeJS.Signals) => {
	try {
		process.kill(pid, sig);
	} catch {}
};

/** Stop the foreground part of a command: SIGINT to the group (background jobs ignore it), then SIGKILL what is left of the foreground. */
async function stopForeground(pgid: number, exited: () => boolean): Promise<void> {
	signal(-pgid, "SIGINT");
	const deadline = Date.now() + KILL_GRACE_MS;
	while (!exited() && Date.now() < deadline) await new Promise((r) => setTimeout(r, 50));
	if (IS_LINUX) {
		for (const pid of groupMembers(pgid)) if (!isBackgroundJob(pid)) signal(pid, "SIGKILL");
		signal(pgid, "SIGKILL"); // the shell itself
		return;
	}
	// On macOS/other Unix there is no /proc signal mask. A background job
	// started with `&` ignores SIGINT, so after the group SIGINT it survives;
	// only fall back to killing the group if the foreground shell did not exit.
	if (!exited()) signal(-pgid, "SIGKILL");
}

let runCounter = 0;

interface ShellRun {
	exitCode: number | null;
	signal: NodeJS.Signals | null;
	timedOut: boolean;
	aborted: boolean;
	seconds: number;
	output: string;
	outputFile: string;
}

const BACKGROUND_WRAPPER = '__sweet_bg_cmd="$1"; __sweet_bg_status="$2"; shift 2; set --\n( eval "$__sweet_bg_cmd" )\n__sweet_bg_rc=$?\nprintf "%s\\n" "$__sweet_bg_rc" > "$__sweet_bg_status"\nexit "$__sweet_bg_rc"';

interface ShellBackground {
	pid: number;
	logFile: string;
	statusFile: string;
}

/** Start a command detached; its output and exit code land in files the caller can check once later. */
async function startShellBackground(command: string, cwd: string): Promise<ShellBackground> {
	mkdirSync(OUTPUT_DIR, { recursive: true });
	const base = `bg-${process.pid}-${++runCounter}`;
	const logFile = join(OUTPUT_DIR, `${base}.log`);
	const statusFile = join(OUTPUT_DIR, `${base}.status`);
	const fd = openSync(logFile, "w");
	let child: ReturnType<typeof spawn>;
	try {
		// The subshell turns an explicit exit in the command into a captured
		// status instead of skipping the status file; positional args carry
		// the command and status path so neither needs shell quoting. The
		// wrapper clears them so the command sees the same $0/$@ as bash -c.
		child = spawn("bash", ["-c", BACKGROUND_WRAPPER, "bash", command, statusFile], {
			cwd,
			detached: true,
			stdio: ["ignore", fd, fd],
			env: process.env,
		});
	} catch (err) {
		try { unlinkSync(logFile); } catch {}
		throw err;
	} finally {
		closeSync(fd);
	}
	try {
		await new Promise<void>((resolve, reject) => {
			child.once("error", reject);
			child.once("spawn", () => resolve());
		});
	} catch (err) {
		try { unlinkSync(logFile); } catch {}
		try { unlinkSync(statusFile); } catch {}
		throw err;
	}
	child.on("error", () => {});
	child.unref();
	return { pid: child.pid as number, logFile, statusFile };
}

function backgroundExitCode(statusFile: string): number | undefined {
	try {
		const raw = readFileSync(statusFile, "utf8").trim();
		if (/^\d+$/.test(raw)) return Number(raw);
	} catch {}
	return undefined;
}

async function runShell(command: string, cwd: string, timeoutS: number, abort?: AbortSignal): Promise<ShellRun> {
	mkdirSync(OUTPUT_DIR, { recursive: true });
	const outputFile = join(OUTPUT_DIR, `run-${process.pid}-${++runCounter}.log`);
	const fd = openSync(outputFile, "w");
	const started = Date.now();
	// stdout and stderr go to a file, not a pipe: a background job that keeps the descriptor can
	// write to it forever without blocking this call or getting SIGPIPE when the call returns.
	const child = spawn("bash", ["-c", command], { cwd, detached: true, stdio: ["ignore", fd, fd], env: process.env });
	closeSync(fd);
	let exited = false;
	let timedOut = false;
	let aborted = false;
	const done = new Promise<{ code: number | null; sig: NodeJS.Signals | null }>((resolve, reject) => {
		child.once("error", reject);
		child.once("exit", (code, sig) => {
			exited = true;
			resolve({ code, sig });
		});
	});
	const pgid = child.pid as number;
	const timer = setTimeout(() => {
		timedOut = true;
		void stopForeground(pgid, () => exited);
	}, timeoutS * 1000);
	const onAbort = () => {
		aborted = true;
		signal(-pgid, "SIGKILL");
	};
	abort?.addEventListener("abort", onAbort, { once: true });
	try {
		const { code, sig } = await done;
		const size = statSync(outputFile).size;
		// Unsafe avoids zero-filling a buffer immediately overwritten by the
		// read; the explicit filled prefix keeps short reads from exposing tail.
		const buffer = Buffer.allocUnsafe(size);
		let offset = 0;
		const readFd = openSync(outputFile, "r");
		try {
			// only what was written up to now: background jobs may keep appending
			while (offset < size) {
				const n = readSync(readFd, buffer, offset, size - offset, offset);
				if (n <= 0) break;
				offset += n;
			}
		} finally {
			closeSync(readFd);
		}
		return {
			exitCode: code,
			signal: sig,
			timedOut,
			aborted,
			seconds: (Date.now() - started) / 1000,
			output: buffer.subarray(0, offset).toString("utf8"),
			outputFile,
		};
	} finally {
		clearTimeout(timer);
		abort?.removeEventListener("abort", onAbort);
	}
}

function resourceHint(run: ShellRun): string | undefined {
	if (run.timedOut || run.aborted) return undefined;
	const killed = run.signal === "SIGKILL" || run.exitCode === 137 || (run.exitCode !== 0 && /\b(?:Killed|Out of memory|Cannot allocate memory|OOM)\b/i.test(run.output));
	if (!killed) return undefined;
	return "[resource hint] process was killed, which often means memory exhaustion (OOM) in a constrained container. Check available CPU/memory (nproc; /sys/fs/cgroup/memory.max) and lower build/test parallelism or run sequentially before retrying.";
}

// Recursive search commands (grep -r, find, rg, fd, tree, du, ls -R) are easy to
// point at a huge tree by mistake and then run for minutes. Cap them at a short
// search timeout and, when they hit it, tell the model to reconsider the search
// (narrower path, exclusions, or a faster tool/script) instead of retrying blind.
const SEARCH_TIMEOUT_S = num(["SWEET_SEARCH_TIMEOUT", "OPPI_SEARCH_TIMEOUT"], 10);
// Downloads and installs can sit on a slow network for minutes without any
// visible progress. Give them a short first timeout so the model checks the
// observed speed before committing to a long wait, and a hard ceiling beyond
// which it must warn the user or switch approach.
const NETWORK_TIMEOUT_S = num(["SWEET_NETWORK_TIMEOUT", "OPPI_NETWORK_TIMEOUT"], 30);
const NETWORK_MAX_TIMEOUT_S = num(["SWEET_NETWORK_MAX_TIMEOUT", "OPPI_NETWORK_MAX_TIMEOUT"], 600);
const NETWORK_COMMAND_RE =
	/(?:^|[;&|]\s*|\n\s*)(?:sudo\s+)?(?:(?:apt-get|apt|pip3?|python3?\s+-m\s+pip|npm|pnpm|yarn|brew|cargo|gem|composer|bundle|rustup)\s+(?:install|ci|add|update|upgrade)|uv\s+(?:pip\s+)?(?:install|add)|go\s+(?:get|install|mod\s+download)|git\s+(?:clone|fetch|pull|push)|curl|wget)\b/i;

function isNetworkCommand(command: string): boolean {
	return NETWORK_COMMAND_RE.test(command);
}

function isSearchCommand(command: string): boolean {
	const cmd = command.replace(/\s+/g, " ").trim();
	const recursiveGrep = /\b(?:grep|egrep|fgrep)\b/.test(cmd) && (/(?:^|\s)-[A-Za-z]*[rR]/.test(cmd) || /\s--recursive\b/.test(cmd));
	const recursiveOther =
		/\b(?:rg|ag|ack|find|fd|tree)\b/.test(cmd) || /\bls\b[^|;&]*\s-[A-Za-z]*R/.test(cmd) || /\bdu\b[^|;&]*\s-[A-Za-z]*[sh]/.test(cmd);
	// Git history searches (pickaxe, all refs, git grep) scan far more than the
	// working tree and get the same short search timeout.
	const gitHistory = /\bgit\s+(?:grep\b|log\b[^|;&]*\s(?:-S|-G|--pickaxe|--all)\b)/.test(cmd);
	return recursiveGrep || recursiveOther || gitHistory;
}

let fasterSearchTool: string | undefined;
function fasterSearchHint(): string {
	if (fasterSearchTool === undefined) {
		const probe = spawnSync("sh", ["-c", "command -v rg >/dev/null 2>&1 && echo rg; command -v fd >/dev/null 2>&1 && echo fd"], { encoding: "utf8", timeout: 2000 });
		fasterSearchTool = (probe.stdout || "").trim().split(/\s+/).filter(Boolean).join(", ");
	}
	return fasterSearchTool ? `Faster tools on this machine: ${fasterSearchTool}.` : "No faster search tool (rg/fd) found on PATH.";
}

function formatSeconds(s: number): string {
	return s < 60 ? `${s.toFixed(1)}s` : `${Math.floor(s / 60)}m${String(Math.round(s % 60)).padStart(2, "0")}s`;
}

// ---------------------------------------------------------------------------------------------
// Tools
// ---------------------------------------------------------------------------------------------

const bashSchema = Type.Object({
	command: Type.String({ description: "Bash command to run" }),
	timeout: Type.Optional(Type.Number({ description: `Seconds before a foreground command is stopped (default ${DEFAULT_TIMEOUT_S}); ignored with background: true` })),
	background: Type.Optional(Type.Boolean({ description: "Start detached and return immediately with pid, log_path and status_path instead of waiting for completion" })),
});

// Keep Pi's codemode output shape (r.output, r.exit_code, ...) while using
// Sweet's tool layer's process and output handling underneath. Background
// starts omit exit_code until status_path contains the final code.
const bashOutputSchema = Type.Object({
	output: Type.String({ description: "Combined stdout and stderr" }),
	truncated: Type.Boolean(),
	full_output_path: Type.Optional(Type.String()),
	exit_code: Type.Optional(Type.Number()),
	wall_time_seconds: Type.Number(),
	timed_out: Type.Optional(Type.Boolean()),
	background: Type.Optional(Type.Boolean()),
	pid: Type.Optional(Type.Number()),
	log_path: Type.Optional(Type.String()),
	status_path: Type.Optional(Type.String()),
	running: Type.Optional(Type.Boolean()),
});

function bashTool() {
	return {
		name: "bash",
		label: "bash",
		description: `Run a bash command in a fresh shell in the working directory and return its combined stdout and stderr. Stopped after ${DEFAULT_TIMEOUT_S}s unless timeout is set; background jobs (cmd > log 2>&1 &) keep running. Set background: true to start a long-running command detached and return immediately with pid, log_path and status_path instead of waiting. Output over ${MAX_OUTPUT_CHARS} chars keeps the start and end, and the full output is saved to a file.`,
		promptSnippet: "Run bash commands",
		promptGuidelines: [
			`bash stops a foreground command after ${DEFAULT_TIMEOUT_S}s by default; start long-running services in the background and they keep running after the call returns.`,
			`Use tools.bash({command, background: true}) for commands that may take more than about 20s (builds, tests, releases, CI/Jenkins waits). It returns pid, log_path and status_path immediately. Do other independent work, then check each job at most once in a single short bash call (cat status_path; tail log_path); start all independent jobs first and check them together. Never wait with multi-minute sleep or polling loops (sleep 250, while kill -0, for i in $(seq ...)): do not wrap long commands in for/while sleep polling loops. Keep any explicit foreground wait under about 20s per call (sleep <= 20); if a loop is unavoidable, use an interval of at least 20s and one bounded pass rather than rapid polling.`,
			`When iterating on edits, run only the affected tests/packages and keep caches enabled (for Go omit -count=1 while iterating); run the full suite once at the end on the final tree. Never rerun an unchanged full test or build after formatting, docs, or git-status checks.`,
			`Before launching parallel builds or test workers, check available CPU/memory and cap concurrency to fit with headroom; if a command is killed by SIGKILL or exit 137 without output, assume OOM and reduce parallelism or run sequentially before retrying.`,
			`Recursive search commands (grep -r, rg, find, fd, tree, du) and git history searches (git grep, git log -S/-G/--all) are stopped after ${SEARCH_TIMEOUT_S}s instead of the default timeout. When one is cut off, do not retry it blind: use tools.search, narrow the path, exclude node_modules/.git/build/jobs, or limit the git path/revision range. If none of those gets it under ${SEARCH_TIMEOUT_S}s, tell the user what you searched and ask whether they accept a long-running search.`,
			`Download/install commands (curl, wget, git clone/fetch/pull/push, npm/pip/go install/get) get a ${NETWORK_TIMEOUT_S}s first timeout when no timeout is given. When one is cut off, estimate its speed from what it already fetched and project the total time: if the projection is over 10 minutes, warn the user with the estimate and switch approach (faster mirror/source, smaller scope, or skip it); otherwise rerun with an explicit timeout (at most ${NETWORK_MAX_TIMEOUT_S}s) or background: true.`,
		],
		parameters: bashSchema,
		outputSchema: bashOutputSchema,
		prepareArguments: (args: unknown) => {
			const out = alias(args, { cmd: "command", script: "command", timeout_seconds: "timeout", timeoutSeconds: "timeout", timeout_sec: "timeout", run_in_background: "background", runInBackground: "background", detached: "background" }) as Record<string, unknown>;
			if (out && typeof out.timeout === "string" && /^\d+(\.\d+)?$/.test(out.timeout)) out.timeout = Number(out.timeout);
			if (out && typeof out.background === "string") {
				if (out.background === "true") out.background = true;
				else if (out.background === "false") out.background = false;
			}
			return requireArgs("bash", out, { command: "string", timeout: "seconds", background: "boolean" }, ["command"]);
		},
		async execute(_id: string, params: { command: string; timeout?: number; background?: boolean }, abort: AbortSignal | undefined, _onUpdate: unknown, ctx: { cwd?: string } | undefined) {
			const requested = params.timeout;
			if (requested !== undefined && (!Number.isFinite(requested) || requested <= 0)) {
				throw new Error(`Invalid timeout ${requested}: give a positive number of seconds (default ${DEFAULT_TIMEOUT_S}, max ${MAX_TIMEOUT_S}).`);
			}
			let timeoutS = Math.min(requested ?? DEFAULT_TIMEOUT_S, MAX_TIMEOUT_S);
			const cwd = ctx?.cwd || process.cwd();
			if (!existsSync(cwd)) throw new Error(`Working directory does not exist: ${cwd}`);
			const budget = budgetSnapshot();
			const setup = isSetupCommand(params.command);
			let budgetNote: string | undefined;
			if (budget) {
				if (budget.remaining <= 0) {
					return budgetBlocked(
						`Time budget exhausted (${Math.round(budget.elapsed)}s of ${Math.round(budget.budget)}s used). Stop running commands and write the required output or final answer now.`,
						{ budgetRemainingSec: 0, setupSeconds: Math.round(setupSeconds), setupFailures },
					);
				}
				const cap = budget.remaining > budget.reserve ? budget.remaining - budget.reserve : Math.max(1, Math.min(5, budget.remaining));
				if (timeoutS > cap) {
					timeoutS = cap;
					budgetNote = `[timeout capped to ${formatSeconds(timeoutS)} by the time budget]`;
				}
				if (setup) {
					const setupBudget = budget.budget * fractionEnv(SETUP_BUDGET_FRACTION_ENV, 0.25);
					const maxFailures = intEnv(SETUP_MAX_FAILURES_ENV, 2);
					if (setupSeconds >= setupBudget || setupFailures >= maxFailures) {
						return budgetBlocked(
							`Setup budget exhausted (${Math.round(setupSeconds)}s of ${Math.round(setupBudget)}s used, ${setupFailures} failed/timed-out install or download). Do not start more installs or downloads; use tools already available or a simpler approach, and finish the required output.`,
							{ budgetRemainingSec: Math.round(budget.remaining), setupSeconds: Math.round(setupSeconds), setupFailures },
						);
					}
				}
			}
			const search = isSearchCommand(params.command);
			if (search && timeoutS > SEARCH_TIMEOUT_S) timeoutS = SEARCH_TIMEOUT_S;
			const network = isNetworkCommand(params.command);
			if (network && !search) {
				// No explicit timeout: give a 30s first look so speed can be judged.
				// Explicit timeout is respected up to the 10 minute ceiling.
				if (requested === undefined && timeoutS > NETWORK_TIMEOUT_S) timeoutS = NETWORK_TIMEOUT_S;
				else if (timeoutS > NETWORK_MAX_TIMEOUT_S) timeoutS = NETWORK_MAX_TIMEOUT_S;
			}
			if (params.background === true) {
				if (budget && setup) {
					return budgetBlocked(
						`Setup commands cannot run in the background while a time budget is active; run this install or download in the foreground so the setup budget applies.`,
						{ budgetRemainingSec: Math.round(budget.remaining), setupSeconds: Math.round(setupSeconds), setupFailures },
					);
				}
				const startedAt = Date.now();
				const bg = await startShellBackground(params.command, cwd);
				const exitCode = backgroundExitCode(bg.statusFile);
				const running = exitCode === undefined;
				const logLine = `log: ${bg.logFile}`;
				const statusLine = `status: ${bg.statusFile}`;
				const text = running
					? `[background] started pid ${bg.pid}; running detached. ${logLine}; ${statusLine}. Continue other work, then check once later: cat status_path for the exit code and tail log_path for output. Do not poll with a sleep loop.`
					: `[background] finished pid ${bg.pid}; exit code ${exitCode}. ${logLine}; ${statusLine}.`;
				return {
					content: [{ type: "text" as const, text }],
					details: { background: true, pid: bg.pid, running, exitCode, logPath: bg.logFile, statusPath: bg.statusFile },
					structuredContent: {
						output: "",
						truncated: false,
						wall_time_seconds: Math.round((Date.now() - startedAt) * 10) / 10,
						background: true,
						pid: bg.pid,
						log_path: bg.logFile,
						status_path: bg.statusFile,
						running,
						...(running ? {} : { exit_code: exitCode! }),
					},
				};
			}
			const run = await runShell(params.command, cwd, timeoutS, abort);
			if (budget && setup) {
				setupSeconds += run.seconds;
				if (run.timedOut || run.aborted || run.exitCode !== 0) setupFailures++;
				else setupFailures = 0;
			}
			const rawOutput = collapseCarriageReturns(run.output);
			let fullPath: string | undefined;
			let output = rawOutput;
			const truncated = output.length > MAX_OUTPUT_CHARS;
			if (truncated) {
				fullPath = run.outputFile.replace(/\.log$/, ".full.log");
				copyFileSync(run.outputFile, fullPath); // a snapshot: background jobs may still append to the original
			}
			try {
				unlinkSync(run.outputFile);
			} catch {}
			output = truncateMiddle(output, MAX_OUTPUT_CHARS, fullPath).text;
			const searchTimeoutNote =
				run.timedOut && search
					? `[search timeout: this search was stopped after ${formatSeconds(timeoutS)} instead of waiting for the full timeout. Do not simply rerun it with a larger timeout. Work out why it is slow: use the search tool (tools.search, ripgrep-backed, skips node_modules/.git/build/jobs), narrow the path, exclude node_modules/.git/build/jobs (--exclude-dir / -prune), or write a small script. For git history searches, limit the path or revision range (git log -S PATTERN -- PATH, git log --oneline -n 20 -- PATH). ${fasterSearchHint()} If no approach can bring it under ${SEARCH_TIMEOUT_S}s, tell the user what you are searching for and ask whether they accept a long-running search; do not keep waiting on it.]`
					: undefined;
			const networkTimeoutNote =
				run.timedOut && network && !search
					? `[network timeout: this download/install command was stopped after ${formatSeconds(timeoutS)}. Estimate its speed from what it already fetched (bytes or log lines so far) and project the total time. If the projection is over 10 minutes, warn the user with the estimate and switch approach (faster mirror/source, smaller scope, or skip it). If it is projected to finish sooner, rerun it with an explicit timeout in seconds, or start it in the background: true — downloads usually resume from the local cache.]`
					: undefined;
			const notes: string[] = [];
			if (run.aborted) notes.push("[command aborted]");
			else if (run.timedOut)
				notes.push(
					searchTimeoutNote
						? searchTimeoutNote
						: networkTimeoutNote
							? networkTimeoutNote
							: budgetNote
								? `[timed out after ${formatSeconds(timeoutS)}: the time budget capped this command; do not retry with a larger timeout. Use current evidence and write the required output or answer.]`
								: `[timed out after ${formatSeconds(timeoutS)}: the command was stopped; background jobs it started are still running. If it needs longer, run it again with a larger timeout (seconds), or start it detached with background: true (or nohup CMD > /tmp/NAME.log 2>&1 &) and check status/log once later.]`,
				);
			else if (run.exitCode !== 0) notes.push(run.exitCode === null ? `[killed by ${run.signal}]` : `[exit code ${run.exitCode}]`);
			const resource = resourceHint(run);
			if (resource) notes.push(resource);
			let structuredOutput = resource ? (rawOutput.trim() === "" ? resource : rawOutput.replace(/\n+$/, "") + "\n" + resource) : rawOutput;
			const timeoutNote = searchTimeoutNote || networkTimeoutNote;
			if (timeoutNote) structuredOutput = (structuredOutput.trim() === "" ? "" : structuredOutput.replace(/\n+$/, "") + "\n") + timeoutNote;
			if (budgetNote && !run.timedOut) notes.push(budgetNote);
			if (!run.timedOut && run.seconds >= 30) notes.push(`[took ${formatSeconds(run.seconds)}]`);
			const body = output.trim() === "" ? "(no output)" : output.replace(/\n+$/, "");
			const text = notes.length ? `${body}\n${notes.join(" ")}` : body;
			const structuredContent = run.aborted
				? undefined
				: {
						output: structuredOutput,
						truncated,
						...(truncated && fullPath ? { full_output_path: fullPath } : {}),
						exit_code: run.timedOut ? -1 : (run.exitCode ?? -1),
						wall_time_seconds: Math.round(run.seconds * 10) / 10,
						...(run.timedOut ? { timed_out: true } : {}),
					};
			// A timeout is a soft result: the foreground command was stopped and
			// the caller can inspect timed_out/partial output and continue. Only
			// an explicit abort or a non-timeout command failure is an error.
			return {
				content: [{ type: "text" as const, text }],
				details: { exitCode: run.exitCode, timedOut: run.timedOut, seconds: run.seconds, fullOutputPath: fullPath },
				isError: run.aborted || (!run.timedOut && run.exitCode !== 0),
				...(structuredContent ? { structuredContent } : {}),
			};
		},
	};
}

function readTool(cwd: string) {
	const base = createReadToolDefinition(cwd);
	return {
		...base,
		description:
			"Read a text file (up to 2000 lines or 50KB per call; use offset/limit for more) or an image (jpg, png, gif, webp, bmp), which is returned with its path.",
		prepareArguments: (args: unknown) =>
			requireArgs("read", alias(args, { ...PATH_ALIASES, start_line: "offset", line: "offset", lines: "limit", max_lines: "limit" }), { path: "string", offset: "first line, 1-based", limit: "number of lines" }, ["path"]),
		async execute(id: string, params: any, abort: any, onUpdate: any, ctx: any) {
			const result = await base.execute(id, params, abort, onUpdate, ctx);
			const content = result.content.map((block: any) =>
				block.type === "text" && block.text.startsWith("Read image file [")
					? { ...block, text: block.text.replace(/^Read image file \[/, `Image ${params.path} [`) }
					: block,
			);
			return { ...result, content };
		},
	};
}

const editSchema = Type.Object({
	path: Type.String(),
	edits: Type.Array(Type.Object({ oldText: Type.String(), newText: Type.String() })),
});

function lineBigrams(text: string): Map<string, number> {
	const normalized = text.toLowerCase().replace(/\s+/g, " ").trim();
	const grams = new Map<string, number>();
	for (let i = 0; i + 1 < normalized.length; i++) {
		const g = normalized.slice(i, i + 2);
		if (g.trim().length === 0) continue;
		grams.set(g, (grams.get(g) ?? 0) + 1);
	}
	return grams;
}

function lineSimilarity(a: string, b: string): number {
	if (a.trim() === b.trim()) return 1;
	const ga = lineBigrams(a), gb = lineBigrams(b);
	let overlap = 0, total = 0;
	for (const n of ga.values()) total += n;
	for (const n of gb.values()) total += n;
	for (const [g, n] of ga) overlap += Math.min(n, gb.get(g) ?? 0);
	return total === 0 ? 0 : (2 * overlap) / total;
}

// normalizeFuzzyText mirrors Pi edit matching normalization, so hints point
// at the same occurrences Pi considered.
function normalizeFuzzyText(text: string): string {
	return text
		.normalize("NFKC")
		.split("\n")
		.map((line) => line.trimEnd())
		.join("\n")
		.replace(/[\u2018\u2019\u201A\u201B]/g, "'")
		.replace(/[\u201C\u201D\u201E\u201F]/g, '"')
		.replace(/[\u2010\u2011\u2012\u2013\u2014\u2015\u2212]/g, "-")
		.replace(/[\u00A0\u2002-\u200A\u202F\u205F\u3000]/g, " ");
}

type EditOccurrence = { index: number; line: number };

function findEditOccurrences(content: string, oldText: string): EditOccurrence[] {
	const normalized = content.replace(/\r\n?/g, "\n");
	const wanted = oldText.replace(/\r\n?/g, "\n");
	if (!wanted) return [];
	const scan = (hay: string, needle: string): EditOccurrence[] => {
		const found: EditOccurrence[] = [];
		let at = 0;
		while (at <= hay.length) {
			const index = hay.indexOf(needle, at);
			if (index < 0) break;
			found.push({ index, line: hay.slice(0, index).split("\n").length });
			at = index + Math.max(1, needle.length);
		}
		return found;
	};
	const exact = scan(normalized, wanted);
	if (exact.length > 0) return exact;
	return scan(normalizeFuzzyText(normalized), normalizeFuzzyText(wanted));
}

function formatLineSnippet(lines: string[], first: number, last: number, maxLines = 7): string {
	const from = Math.max(1, first);
	const to = Math.min(lines.length, Math.max(from, last), from + maxLines - 1);
	const out: string[] = [];
	for (let lineNo = from; lineNo <= to; lineNo++) {
		let text = lines[lineNo - 1] ?? "";
		if (text.length > 220) text = text.slice(0, 217) + "...";
		out.push(String(lineNo).padStart(4) + " | " + text);
	}
	return out.join("\n");
}

function leadingWhitespaceText(line: string): string {
	return /^[ \t]*/.exec(line)?.[0] ?? "";
}

function describeWhitespaceCount(text: string): string {
	if (text === "") return "none";
	const tabs = (text.match(/\t/g) ?? []).length;
	const spaces = (text.match(/ /g) ?? []).length;
	const parts: string[] = [];
	if (tabs > 0) parts.push(`${tabs} tab${tabs === 1 ? "" : "s"}`);
	if (spaces > 0) parts.push(`${spaces} space${spaces === 1 ? "" : "s"}`);
	return parts.join(" + ");
}

function visibleLinePart(line: string, around: number, radius = 64): string {
	const from = Math.max(0, around - radius);
	const to = Math.min(line.length, around + radius);
	return (from > 0 ? "…" : "") + JSON.stringify(line.slice(from, to)) + (to < line.length ? "…" : "");
}

// describeEditLineMismatch names the first differing character and shows
// escapes/whitespace visibly, so indent and quoting mistakes are explicit.
function describeEditLineMismatch(expected: string, actual: string, oldLine: number, fileLine: number): string {
	if (expected === actual) return "";
	const label = `oldText line ${oldLine} vs file line ${fileLine}`;
	const expectedLeading = leadingWhitespaceText(expected);
	const actualLeading = leadingWhitespaceText(actual);
	if (expected.slice(expectedLeading.length) === actual.slice(actualLeading.length)) {
		return `  ${label}: leading whitespace differs (oldText: ${describeWhitespaceCount(expectedLeading)}; file: ${describeWhitespaceCount(actualLeading)}). Use the file line exactly.`;
	}
	if (expected.trimEnd() === actual.trimEnd()) {
		return `  ${label}: trailing whitespace differs (oldText ${expected.length} chars, file ${actual.length} chars).`;
	}
	let column = 0;
	while (column < expected.length && column < actual.length && expected[column] === actual[column]) column++;
	const expAt = expected[column] === undefined ? "<end of line>" : JSON.stringify(expected[column]);
	const actAt = actual[column] === undefined ? "<end of line>" : JSON.stringify(actual[column]);
	return [
		`  ${label}: first difference at column ${column + 1} (oldText has ${expAt}, file has ${actAt}).`,
		`    oldText: ${visibleLinePart(expected, column)}`,
		`    file:    ${visibleLinePart(actual, column)}`,
	].join("\n");
}

// editFailureHint turns a match failure into a compact, actionable hint:
// which edits[i] failed, the nearest real lines, or every duplicate location.
// It only runs on the error path and never changes the file or the edit.
function editFailureHint(cwd: string, filePath: unknown, edits: any[], message: string): string {
	const relevant = /Could not find|Found \d+ occurrences|overlap in|No changes made|must not be empty/.test(message);
	if (!relevant || edits.length === 0) return "";
	let text: string;
	try {
		text = readFileSync(resolve(cwd, String(filePath ?? "")), "utf8");
	} catch {
		return "";
	}
	const lines = text.replace(/\r\n?/g, "\n").split("\n");
	const noWrite = "No changes from this edit call were written; earlier tool calls remain.";
	const editText = (index: number) => (index >= 0 && index < edits.length && typeof edits[index]?.oldText === "string" ? edits[index].oldText : "");

	let match = message.match(/Could not find edits\[(\d+)\]/);
	if (match || message.includes("Could not find the exact text")) {
		const index = match ? Number(match[1]) : 0;
		const oldText = editText(index).replace(/\r\n?/g, "\n");
		const oldLines = oldText.split("\n");
		const firstOldLine = oldLines.findIndex((line) => line.trim() !== "");
		const wanted = firstOldLine >= 0 ? oldLines[firstOldLine] : "";
		if (!wanted) return `\n[edit hint] edits[${index}] was not found. Provide a non-empty exact oldText. ${noWrite}`;
		const scored: { line: number; score: number }[] = [];
		for (let i = 0; i < lines.length; i++) {
			const score = lineSimilarity(lines[i], wanted);
			if (score >= 0.2) scored.push({ line: i, score });
		}
		if (scored.length === 0) {
			return `\n[edit hint] edits[${index}] was not found in ${String(filePath ?? "")}. Re-read the intended lines with tools.read; oldText must match the current file exactly. ${noWrite}`;
		}
		scored.sort((a, b) => b.score - a.score || a.line - b.line);
		const best = scored[0];
		const bestScore = best.score;
		const candidates = scored.filter((item) => item.score >= bestScore - 0.08).slice(0, 3).sort((a, b) => a.line - b.line);
		const maxSnippetLines = Math.min(Math.max(1, oldLines.length), 4);
		const blocks = candidates.map((item) => {
			const first = Math.max(1, item.line);
			const last = item.line + 1 + maxSnippetLines;
			const scoreLabel = item.score >= 0.999 && lines[item.line] !== wanted
				? "100% text match; whitespace/case differs"
				: `${Math.round(item.score * 100)}% line match`;
			return `  line ${item.line + 1} (${scoreLabel}):\n${formatLineSnippet(lines, first, last, 6)}`;
		}).join("\n");
		let mismatch = "";
		const fileBase = best.line - firstOldLine;
		for (let i = Math.max(0, firstOldLine); i < oldLines.length; i++) {
			const fileIndex = fileBase + i;
			if (fileIndex < 0 || fileIndex >= lines.length) {
				mismatch = `  oldText line ${i + 1} is past the end of the file (${lines.length} lines).`;
				break;
			}
			mismatch = describeEditLineMismatch(oldLines[i], lines[fileIndex], i + 1, fileIndex + 1);
			if (mismatch) break;
		}
		const readOffset = Math.max(1, best.line - 1);
		const readLimit = Math.min(200, Math.max(1, oldLines.length + 4));
		const mismatchBlock = mismatch ? `\nLikely mismatch:\n${mismatch}\nRe-read this range with tools.read({path: ${JSON.stringify(String(filePath ?? ""))}, offset: ${readOffset}, limit: ${readLimit}}), then copy oldText exactly from the current file (including indentation and JS/string escaping).` : `\nRe-read this range with tools.read({path: ${JSON.stringify(String(filePath ?? ""))}, offset: ${readOffset}, limit: ${readLimit}}) and copy oldText exactly with enough surrounding context.`;
		return `\n[edit hint] edits[${index}] was not found in ${String(filePath ?? "")}. Closest actual lines (line numbers in the current file):\n${blocks}${mismatchBlock} ${noWrite}`;
	}

	match = message.match(/Found (\d+) occurrences of edits\[(\d+)\]/);
	const singleDup = message.match(/Found (\d+) occurrences of the text/);
	if (match || singleDup) {
		const count = Number((match || singleDup)![1]);
		const index = match ? Number(match[2]) : 0;
		const oldText = editText(index);
		const found = findEditOccurrences(text, oldText);
		const lineList = found.slice(0, 6).map((item) => "line " + item.line).join(", ");
		const extra = found.length > 6 ? `, and ${found.length - 6} more` : found.length === 0 ? "locations unavailable" : "";
		const blocks = found.slice(0, 3).map((item) => `--- line ${item.line} ---\n${formatLineSnippet(lines, item.line - 1, item.line + 1, 3)}`).join("\n");
		return `\n[edit hint] edits[${index}] matches ${count} places${lineList ? " (" + lineList + extra + ")" : ""}. Add 2-3 surrounding lines that differ around the intended match to make oldText unique.` + (blocks ? `\n${blocks}` : "") + `\n${noWrite}`;
	}

	const overlap = message.match(/edits\[(\d+)\] and edits\[(\d+)\] overlap/);
	if (overlap) {
		return `\n[edit hint] edits[${overlap[1]}] and edits[${overlap[2]}] overlap. Merge them into one edit covering both spans or make the oldText blocks disjoint. ${noWrite}`;
	}

	return "";
}

function editTool(cwd: string) {
	const base = createEditToolDefinition(cwd);
	return {
		...base,
		parameters: editSchema,
		description:
			"Edit one file by exact text replacement. Read the target lines first with tools.read and copy each edits[].oldText exactly from the current file, including indentation and JS/string escaping; it must match exactly once in the original file. Keep edits disjoint and put all changes to one file in a single call. The result shows the changed lines.",
		prepareArguments: (args: unknown) => {
			let out = alias(args, PATH_ALIASES) as Record<string, any>;
			out = alias(out, { old_string: "oldText", new_string: "newText", old_str: "oldText", new_str: "newText", old: "oldText", new: "newText" }) as Record<string, any>;
			if (Array.isArray(out?.edits))
				out.edits = out.edits.map((e: unknown) => alias(e, { old_string: "oldText", new_string: "newText", old_str: "oldText", new_str: "newText", old: "oldText", new: "newText" }));
			const prepared = base.prepareArguments ? base.prepareArguments(out) : out;
			return requireArgs("edit", prepared, { path: "string", edits: "list of {oldText, newText}" }, ["path", "edits"]);
		},
		async execute(id: string, params: any, abort: any, onUpdate: any, ctx: any) {
			let result: any;
			try {
				result = await base.execute(id, params, abort, onUpdate, ctx);
			} catch (err: any) {
				const message = String(err?.message ?? err);
				const edits = Array.isArray(params?.edits) ? params.edits : [];
				const hint = editFailureHint(ctx?.cwd || cwd, params?.path, edits, message);
				if (hint) throw new Error(message + hint);
				throw err;
			}
			const diff: string = result.details?.diff ?? "";
			let snippet = diff.length > EDIT_SNIPPET_CHARS ? `${diff.slice(0, EDIT_SNIPPET_CHARS)}\n[... diff cut; read the file to see the rest]` : diff;
			snippet = snippet ? `\n${snippet}` : "";
			const n = params.edits?.length ?? 1;
			return { ...result, content: [{ type: "text", text: `Edited ${params.path} (${n} replacement${n === 1 ? "" : "s"}). Changed lines (- old, + new):${snippet}` }] };
		},
	};
}

function writeTool(cwd: string) {
	const base = createWriteToolDefinition(cwd);
	return {
		...base,
		prepareArguments: (args: unknown) =>
			requireArgs("write", alias(args, { ...PATH_ALIASES, contents: "content", text: "content", data: "content" }), { path: "string", content: "string" }, ["path", "content"]),
		async execute(id: string, params: any, abort: any, onUpdate: any, ctx: any) {
			const result: any = await base.execute(id, params, abort, onUpdate, ctx);
			const content: string = params.content ?? "";
			const lines = countLines(content);
			return { ...result, content: [{ type: "text", text: `Wrote ${params.path} (${lines} line${lines === 1 ? "" : "s"}, ${Buffer.byteLength(content)} bytes).` }] };
		},
	};
}

const SEARCH_DEFAULT_EXCLUDES = ["!node_modules/**", "!.git/**", "!build/**", "!jobs/**"];

let rgChecked = false;
let rgFound = false;
function hasRipgrep(): boolean {
	if (!rgChecked) {
		rgChecked = true;
		try {
			rgFound = spawnSync("rg", ["--version"], { encoding: "utf8", timeout: 2000 }).status === 0;
		} catch {
			rgFound = false;
		}
	}
	return rgFound;
}

function globToRegExp(glob: string): RegExp {
	const escaped = glob.replace(/[.+^${}()|[\]\\]/g, "\\$&").replace(/\*\*/g, "\u0000").replace(/\*/g, "[^/]*").replace(/\u0000/g, ".*");
	return new RegExp("^" + escaped + "$");
}

function nodeSearch(root: string, pattern: string, opts: { ignoreCase?: boolean; literal?: boolean; filesOnly?: boolean; glob?: string; max: number }): string[] {
	const re = new RegExp(opts.literal ? pattern.replace(/[.*+${}()|[\]\\]/g, "\\$&") : pattern, opts.ignoreCase ? "i" : "");
	const globRe = opts.glob ? globToRegExp(opts.glob) : undefined;
	const skip = new Set(["node_modules", ".git", "build", "jobs"]);
	const out: string[] = [];
	const walk = (dir: string) => {
		if (out.length >= opts.max) return;
		let entries;
		try {
			entries = readdirSync(dir, { withFileTypes: true });
		} catch {
			return;
		}
		for (const e of entries) {
			if (out.length >= opts.max) return;
			if (e.name.startsWith(".")) continue;
			const full = join(dir, e.name);
			if (e.isDirectory()) {
				if (!skip.has(e.name)) walk(full);
			} else if (e.isFile()) {
				if (globRe && !globRe.test(e.name)) continue;
				let text: string;
				try {
					text = readFileSync(full, "utf8");
				} catch {
					continue;
				}
				if (!re.test(text)) continue;
				if (opts.filesOnly) {
					out.push(full);
					continue;
				}
				const lines = text.split("\n");
				for (let i = 0; i < lines.length && out.length < opts.max; i++) if (re.test(lines[i])) out.push(`${full}:${i + 1}:${lines[i].slice(0, 400)}`);
			}
		}
	};
	walk(root);
	return out;
}

function searchTool(cwd: string) {
	return {
		name: "search",
		label: "search",
		description:
			"Search file contents quickly. Uses ripgrep when available (falls back to a plain Node walk), respects .gitignore, skips hidden files and node_modules/.git/build/jobs by default. Use this instead of recursive grep/find when searching across files.",
		promptSnippet: "search: fast content search across files (ripgrep-backed)",
		promptGuidelines: [
			"Use tools.search for content search across files instead of grep -r or find: it is ripgrep-backed (fast), respects .gitignore and skips node_modules/.git/build/jobs by default. It returns path:line:text lines (or just paths with filesOnly).",
		],
		parameters: Type.Object({
			pattern: Type.String({ description: "Text or regular expression to search for" }),
			path: Type.Optional(Type.String({ description: "File or directory to search (default: working directory)" })),
			glob: Type.Optional(Type.String({ description: "Only search files matching this glob, e.g. *.go" })),
			ignoreCase: Type.Optional(Type.Boolean({ description: "Case-insensitive search" })),
			literal: Type.Optional(Type.Boolean({ description: "Treat pattern as a literal string, not a regex" })),
			filesOnly: Type.Optional(Type.Boolean({ description: "Return only matching file paths" })),
			maxResults: Type.Optional(Type.Number({ description: "Maximum result lines to return (default 100)" })),
		}),
		async execute(_id: string, params: any, abort?: AbortSignal) {
			const pattern = String(params?.pattern ?? "");
			if (!pattern) return { content: [{ type: "text" as const, text: "search: pattern is required" }], isError: true };
			const root = resolve(cwd, String(params?.path ?? "."));
			if (!existsSync(root)) return { content: [{ type: "text" as const, text: `search: path does not exist: ${root}` }], isError: true };
			const max = Math.max(1, Math.min(Number(params?.maxResults) || 100, 1000));
			let lines: string[] = [];
			if (hasRipgrep()) {
				const args = ["--line-number", "--no-heading", "--color", "never", "--with-filename"];
				if (params?.ignoreCase) args.push("-i");
				if (params?.literal) args.push("-F");
				if (params?.filesOnly) args.push("-l");
				for (const g of SEARCH_DEFAULT_EXCLUDES) args.push("--glob", g);
				if (params?.glob) args.push("--glob", String(params.glob));
				args.push("--", pattern, root);
				const r = spawnSync("rg", args, { encoding: "utf8", timeout: 20000, maxBuffer: 8 * 1024 * 1024 });
				if (r.error && (r.error as any).code === "ETIMEDOUT") {
					return { content: [{ type: "text" as const, text: `[search timeout] ripgrep did not finish within 20s searching ${root}. Narrow the path, add glob/exclusions, or ask the user before a long search.` }], isError: false };
				}
				lines = (r.stdout || "").split("\n").filter(Boolean);
				if (r.status === 2 && lines.length === 0) {
					return { content: [{ type: "text" as const, text: "search failed: " + (r.stderr || "").trim().slice(0, 400) }], isError: true };
				}
			} else {
				lines = nodeSearch(root, pattern, { ignoreCase: !!params?.ignoreCase, literal: !!params?.literal, filesOnly: !!params?.filesOnly, glob: params?.glob, max });
			}
			const truncated = lines.length > max;
			const shown = lines.slice(0, max).join("\n");
			const text = lines.length === 0 ? "no matches" : shown + (truncated ? `\n[truncated: showing first ${max} of ${lines.length} matches]` : "");
			return { content: [{ type: "text" as const, text }], details: { count: lines.length, truncated } };
		},
	};
}

export default function sweetTools(pi: ExtensionAPI) {
	if (typeof pi?.registerTool !== "function") return;
	const cwd = process.cwd();
	pi.registerTool(bashTool() as any);
	pi.registerTool(readTool(cwd) as any);
	pi.registerTool(editTool(cwd) as any);
	pi.registerTool(writeTool(cwd) as any);
	pi.registerTool(searchTool(cwd) as any);
	if (typeof pi?.on === "function") {
		try {
			pi.on("before_agent_start", () => {
				resetBudgetClock();
			});
		} catch {
			// A Pi without prompt sections must not break the session.
		}
	}
}
