// Open Artifacts for Sweet App panes in Gexi. Sweet embeds this extension and
// Gexi loads it with the other Sweet harness extensions. The extension starts
// (or finds) the local Open Artifacts daemon bundled with Gexi, speaks its
// Harness API over WebSocket (built into Bun and Node 22+, so no npm packages
// live inside Pi), and forwards preview requests to Gexi over its Unix control
// socket, which owns the native preview pane.
import { spawn, type ChildProcess } from "node:child_process";
import { existsSync, mkdirSync, readFileSync, writeFileSync } from "node:fs";
import { homedir } from "node:os";
import { join, resolve } from "node:path";

const HARNESS = "sweet";
const AGENT_NAME = "Sweet";
const COMMAND = "open-artifacts";
const MESSAGE_TYPE = "open-artifacts";
const PROMPT_SECTION = "open_artifacts";
const HARNESS_PATH = "/__harness";
const HARNESS_SUBPROTOCOL = "open-artifacts-harness";
const LEGACY_HARNESS_SUBPROTOCOL = "open-artifact-harness";

interface Pending { resolve: (value: any) => void; reject: (error: Error) => void }

function debug(line: string) {
  if (process.env.GEXI_OPEN_ARTIFACTS_DEBUG) {
    try { process.stderr.write(`[open-artifacts] ${line}\n`); } catch { /* closed stderr */ }
  }
}

function homeDir(): string {
  // HOME wins over the passwd entry so tests and isolated profiles keep their files out of the real home.
  return String(process.env.HOME || "").trim() || homedir();
}

function openArtifactsHome(): string {
  const raw = String(process.env.OPEN_ARTIFACTS_HOME || "").trim();
  return raw || join(homeDir(), ".agents", "open-artifacts");
}

function runtimeDir(): string {
  return String(process.env.GEXI_OPEN_ARTIFACTS_RUNTIME || "").trim();
}

/** The bundled Node runtime for the daemon: Bun's WebSocket server does not complete the upgrade. */
function runtimeNode(): string {
  const raw = String(process.env.GEXI_OPEN_ARTIFACTS_NODE || "").trim();
  if (raw && existsSync(raw)) return raw;
  const dir = runtimeDir();
  const bundled = dir ? join(dir, "node") : "";
  if (bundled && existsSync(bundled)) return bundled;
  return "";
}

function userConfigDir(): string {
  if (process.platform === "darwin") return join(homeDir(), "Library", "Application Support");
  return process.env.XDG_CONFIG_HOME || join(homeDir(), ".config");
}

function skillsRoot(): string { return join(userConfigDir(), "sweet", "open-artifacts-skills"); }

function absolutePath(raw: string, cwd: string): string {
  const bare = raw.startsWith("@") ? raw.slice(1) : raw;
  if (bare === "~") return homeDir();
  if (bare.startsWith("~/")) return join(homeDir(), bare.slice(2));
  return resolve(cwd, bare);
}

function toolContent(result: any): Array<{ type: "text"; text: string }> {
  const { messages, ...rest } = result && typeof result === "object" ? result : { value: result };
  const content: Array<{ type: "text"; text: string }> = [{ type: "text", text: JSON.stringify(rest, null, 2) }];
  for (const text of Array.isArray(messages) ? messages : []) content.push({ type: "text", text: String(text) });
  return content;
}

function oneLine(value: string, max: number): string {
  const s = String(value ?? "").replace(/\s+/g, " ").trim();
  return s.length > max ? s.slice(0, max - 1) + "…" : s;
}

/** The skill file rendered the way Open Artifacts writes it (front matter + body). */
function renderedSkill(skill: any): string {
  const extra = [`generated-by: open-artifacts ${oneLine(skill.version || "0.0.0", 200)}`, `etag: ${oneLine(skill.etag || "", 200)}`];
  return [
    "---",
    `name: ${skill.name || COMMAND}`,
    `description: ${skill.description || ""}`,
    `argument-hint: ${skill.argumentHint || ""}`,
    ...extra,
    "---",
    "",
    String(skill.body || "").replace(/\s+$/, "") + "\n",
  ].join("\n");
}

interface DaemonState { url: string; token: string; pid?: number; version?: string }

function readDaemonState(): DaemonState | null {
  try {
    const state = JSON.parse(readFileSync(join(openArtifactsHome(), "daemon.json"), "utf8"));
    if (state && typeof state.url === "string" && typeof state.token === "string") return state;
  } catch { /* not running or not readable */ }
  return null;
}

async function daemonHealthy(state: DaemonState): Promise<boolean> {
  try {
    const res = await fetch(`${state.url}/__open-artifacts/health`, { signal: (AbortSignal as any).timeout(800) });
    return !!res && res.ok;
  } catch { return false; }
}

/** Finds the running daemon or starts the bundled runtime's daemon and waits for its health. */
async function ensureDaemon(): Promise<DaemonState> {
  let state = readDaemonState();
  if (state && await daemonHealthy(state)) return state;
  const dir = runtimeDir();
  const entry = join(dir, "scripts", "open-artifacts.mjs");
  if (!dir || !existsSync(entry)) throw new Error("Open Artifacts runtime is not bundled next to Gexi");
  const env: NodeJS.ProcessEnv = { ...process.env };
  let runner = process.execPath;
  const node = runtimeNode();
  if (node) {
    // The bundled Node runs the daemon and its type servers; it is a plain Node runtime, not the Pi binary.
    runner = node;
    delete env.BUN_BE_BUN;
  } else if ((process as any).versions?.bun) {
    // Pi is compiled with Bun; BUN_BE_BUN lets the same executable act as the Bun CLI and run the runtime's daemon.
    env.BUN_BE_BUN = "1";
  }
  const child: ChildProcess = spawn(runner, [entry, "daemon", "run"], { env, detached: true, stdio: "ignore" });
  (child as any).unref?.();
  for (let i = 0; i < 80; i++) {
    await new Promise((r) => setTimeout(r, 150));
    state = readDaemonState();
    if (state && await daemonHealthy(state)) return state;
  }
  throw new Error("Open Artifacts daemon did not start");
}

export default function openArtifacts(pi: any) {
  let ctx: any = null;
  let closed = false;
  let running = false;
  let ws: WebSocket | null = null;
  let connected = false;
  let connecting: Promise<void> | null = null;
  let reconnectTimer: any = null;
  let reconnectDelay = 1000;
  let nextId = 1;
  const pending = new Map<string, Pending>();
  let prompt = "";
  let commands: any[] = [];
  let registered = "";
  let attachedSession = "";
  let attachedWorkspace = "";
  let gexiSeq = 0;

  const callerOf = (c: any) => ({
    session: c?.sessionManager?.getSessionId?.() || ctx?.sessionManager?.getSessionId?.() || process.env.GEXI_PANE || "",
    workspace: c?.cwd || ctx?.cwd || process.cwd(),
  });

  function sendRaw(message: any) {
    if (!ws || ws.readyState !== 1) throw new Error("Not connected to the Open Artifacts daemon");
    ws.send(JSON.stringify({ jsonrpc: "2.0", ...message }));
  }

  function request(method: string, params: any): Promise<any> {
    return new Promise((resolvePromise, reject) => {
      const id = `a${nextId++}`;
      pending.set(id, { resolve: resolvePromise, reject });
      try {
        sendRaw({ id, method, params });
      } catch (error) {
        pending.delete(id);
        reject(error instanceof Error ? error : new Error(String(error)));
      }
    });
  }

  /** One request over Gexi's control socket; resolves to the result or null when Gexi is not there. */
  function gexiCall(method: string, params: Record<string, any>): Promise<any> {
    const socket = String(process.env.GEXI_SOCKET || "").trim();
    if (!socket) return Promise.resolve(null);
    return import("node:net").then(({ connect }) => new Promise<any>((resolvePromise) => {
      let settled = false;
      const done = (value: any) => { if (!settled) { settled = true; resolvePromise(value); } };
      try {
        const conn = connect(socket);
        let buffer = "";
        conn.setTimeout(3000);
        conn.on("connect", () => {
          const id = `oa-${process.pid}-${++gexiSeq}`;
          conn.write(JSON.stringify({ id, method, params }) + "\n");
        });
        conn.on("data", (chunk: Buffer) => {
          buffer += chunk.toString("utf8");
          const at = buffer.indexOf("\n");
          if (at < 0) return;
          try {
            const reply = JSON.parse(buffer.slice(0, at));
            conn.end();
            done(reply && reply.ok ? reply.result : null);
          } catch {
            conn.destroy();
            done(null);
          }
        });
        conn.on("error", () => done(null));
        conn.on("timeout", () => { conn.destroy(); done(null); });
        conn.on("close", () => done(null));
      } catch { done(null); }
    }));
  }

  async function forwardOrigins() {
    try {
      const origins = await request("embed.origins", {});
      await gexiCall("preview.origins", { entries: origins?.entries || [] });
    } catch (error) { debug(`origins: ${error}`); }
  }

  async function refreshSkill() {
    try {
      const listed = await request("tools.list", {});
      const toolNames = Array.isArray(listed?.tools) ? listed.tools.map((t: any) => t.name) : ["Artifact", "ArtifactData", "ArtifactComments"];
      const skill = await request("skill.get", { form: "full", command: COMMAND, agentName: AGENT_NAME, tools: "native", toolNames, opens: "host" });
      if (skill) {
        if (typeof skill.prompt === "string" && skill.prompt.trim()) prompt = skill.prompt;
        try {
          const folder = join(skillsRoot(), skill.name || COMMAND);
          mkdirSync(folder, { recursive: true });
          writeFileSync(join(folder, "SKILL.md"), renderedSkill(skill));
        } catch (error) { debug(`skill file: ${error}`); }
      }
    } catch (error) { debug(`skill: ${error}`); }
    try {
      const list = await request("commands.list", { command: COMMAND });
      commands = Array.isArray(list?.commands) ? list.commands : [];
    } catch (error) { debug(`commands: ${error}`); }
  }

  async function refreshTools() {
    try {
      const result = await request("tools.list", {});
      const tools: any[] = Array.isArray(result?.tools) ? result.tools : [];
      const key = JSON.stringify(tools.map((t) => [t.name, t.description, t.inputSchema]));
      if (key === registered) return;
      registered = key;
      for (const definition of tools) {
        try {
          pi.registerTool({
            name: definition.name,
            label: definition.name,
            description: definition.description,
            parameters: definition.inputSchema,
            async execute(_id: string, params: any, _signal: any, _onUpdate: any, c: any) {
              await connect();
              const result = await request("tools.call", { name: definition.name, arguments: params ?? {}, caller: callerOf(c) });
              const content = toolContent(result);
              if (result && result.error) throw new Error(content.map((block) => block.text).join("\n\n"));
              return { content, details: result };
            },
          });
        } catch (error) { debug(`register ${definition?.name}: ${error}`); }
      }
    } catch (error) { debug(`tools: ${error}`); }
  }

  async function deliverWake(params: any): Promise<any> {
    if (!ctx || closed) return { status: "failed" };
    const idle = typeof ctx.isIdle === "function" ? ctx.isIdle() : true;
    const text = String(params?.text || "");
    if (params?.source?.from?.kind === "owner") {
      if (idle) pi.sendUserMessage(text);
      else pi.sendUserMessage(text, { deliverAs: "steer" });
    } else {
      pi.sendMessage(
        { customType: MESSAGE_TYPE, content: text, display: true, details: { artifact: params?.artifact, source: params?.source } },
        { triggerTurn: true, deliverAs: idle ? "followUp" : "steer" },
      );
    }
    return { status: idle ? "resumed" : "delivered" };
  }

  async function attachIfPossible() {
    if (!ctx || !connected) return;
    const caller = callerOf(ctx);
    if (!caller.session) return;
    if (attachedSession === caller.session && attachedWorkspace === caller.workspace) return;
    try {
      const inbox = await request("session.attach", {
        session: caller.session, workspace: caller.workspace,
        title: typeof ctx?.sessionManager?.getSessionName === "function" ? ctx.sessionManager.getSessionName() || "" : "",
        status: running ? "running" : "idle", pid: process.pid,
      });
      attachedSession = caller.session; attachedWorkspace = caller.workspace;
      if (Array.isArray(inbox?.inbox)) {
        for (const message of inbox.inbox) await deliverWake(message);
      }
    } catch (error) { debug(`attach: ${error}`); }
  }

  async function handleHostRequest(method: string, params: any): Promise<any> {
    switch (method) {
      case "wake.deliver":
        return deliverWake(params);
      case "host.open": {
        const result = await gexiCall("preview.open", {
          url: params?.url || "",
          embedUrl: params?.embed_url || params?.view_url || "",
          viewUrl: params?.view_url || "",
          view: params?.view || "",
          title: params?.title || "",
          session: params?.session || "",
          pane: process.env.GEXI_PANE || "",
        });
        const opened = !!(result && result.opened);
        if (!opened) debug(`host.open not shown: ${JSON.stringify(params?.url || "")}`);
        return { opened };
      }
      case "shell.event": {
        const result = await gexiCall("preview.event", { view: params?.view || "", event: params?.event || {}, session: params?.session || "" });
        const list: any[] = Array.isArray(result?.commands) ? result.commands : [];
        for (const item of list) {
          if (!item || !item.command) continue;
          try { await request("shell.command", { view: item.view || params?.view || "", command: item.command }); }
          catch (error) { debug(`shell.command: ${error}`); }
        }
        return { ok: true };
      }
      default:
        return null;
    }
  }

  function onSocketMessage(text: string, socket: WebSocket) {
    let message: any;
    try { message = JSON.parse(text); } catch { return; }
    if (message.method === "event") {
      const event = message.params;
      if (event && event.type === "embed/origins") void gexiCall("preview.origins", { entries: event.entries || [] });
      return;
    }
    if (message.id !== undefined && message.id !== null && !message.method) {
      const waiter = pending.get(String(message.id));
      if (!waiter) return;
      pending.delete(String(message.id));
      if (message.error) {
        const detail = message.error.data || message.error;
        const error = new Error(detail?.message || message.error.message || "Open Artifacts request failed");
        (error as any).code = detail?.code;
        waiter.reject(error);
      } else waiter.resolve(message.result);
      return;
    }
    if (message.id !== undefined && message.id !== null && typeof message.method === "string") {
      void handleHostRequest(message.method, message.params).then(
        (result) => { try { if (socket.readyState === 1) socket.send(JSON.stringify({ jsonrpc: "2.0", id: message.id, result: result ?? null })); } catch { /* closed */ } },
        (error) => {
          debug(`${message.method}: ${error}`);
          try {
            if (socket.readyState === 1) socket.send(JSON.stringify({ jsonrpc: "2.0", id: message.id, result: message.method === "wake.deliver" ? { status: "failed" } : message.method === "host.open" ? { opened: false } : { ok: false } }));
          } catch { /* closed */ }
        },
      );
    }
  }

  function scheduleReconnect() {
    if (closed || reconnectTimer) return;
    reconnectTimer = setTimeout(() => {
      reconnectTimer = null;
      void connect().catch((error) => { debug(`reconnect: ${error}`); scheduleReconnect(); });
    }, reconnectDelay);
    (reconnectTimer as any).unref?.();
    reconnectDelay = Math.min(reconnectDelay * 2, 30000);
  }

  function onSocketClose() {
    connected = false;
    ws = null;
    attachedSession = "";
    for (const [, waiter] of pending) waiter.reject(new Error("The Open Artifacts daemon went away"));
    pending.clear();
    scheduleReconnect();
  }

  async function openConnection(): Promise<void> {
    const state = await ensureDaemon();
    const socket = new WebSocket(`${state.url.replace(/^http/, "ws")}${HARNESS_PATH}`, [HARNESS_SUBPROTOCOL, LEGACY_HARNESS_SUBPROTOCOL]);
    ws = socket;
    await new Promise<void>((resolveOpen, rejectOpen) => {
      const timer = setTimeout(() => { try { socket.close(); } catch { /* gone */ } rejectOpen(new Error("Open Artifacts daemon connection timed out")); }, 8000);
      socket.addEventListener("open", () => { clearTimeout(timer); resolveOpen(); }, { once: true });
      socket.addEventListener("error", () => { clearTimeout(timer); rejectOpen(new Error("Could not connect to the Open Artifacts daemon")); }, { once: true });
    });
    socket.addEventListener("message", (event: MessageEvent) => onSocketMessage(String(event.data), socket));
    socket.addEventListener("close", () => { if (ws === socket) onSocketClose(); });
    let hello: any;
    try {
      hello = await request("hello", {
        harness: HARNESS,
        caps: { agentName: AGENT_NAME, tools: "native", wake: { resume: true }, open: { embed: "view" } },
        token: state.token,
        protocols: { min: 1, max: 1 },
        kit: { name: "sweet-app", version: "0.1.0" },
        profile: { title: AGENT_NAME, level: "L3", entry: "harness-api", open: "view", wake: ["live", "inbox"] },
      });
    } catch (error) {
      try { socket.close(); } catch { /* gone */ }
      if (ws === socket) ws = null;
      throw error;
    }
    debug(`hello ${hello?.daemon} (${(hello?.features || []).length} features)`);
  }

  async function connect(): Promise<void> {
    if (closed) throw new Error("The Pi session ended");
    if (connected) return;
    if (connecting) return connecting;
    connecting = (async () => {
      await openConnection();
      connected = true;
      reconnectDelay = 1000;
      await refreshTools();
      await refreshSkill();
      await attachIfPossible();
      try { await request("subscribe", { on: true }); } catch (error) { debug(`subscribe: ${error}`); }
      await forwardOrigins();
    })();
    try { await connecting; } catch (error) { connecting = null; throw error; }
    connecting = null;
  }

  function daemonRunning(): boolean {
    return existsSync(join(openArtifactsHome(), "daemon.json"));
  }

  function status(state: "running" | "idle") {
    if (!connected) return;
    void attachIfPossible().then(() => {
      if (!connected || !ctx) return;
      const caller = callerOf(ctx);
      return request("session.status", { session: caller.session, workspace: caller.workspace, status: state });
    }).catch((error) => debug(`status: ${error}`));
  }

  // ---- Pi events ----

  pi.registerCommand(COMMAND, {
    description: `${AGENT_NAME} Open Artifacts: /${COMMAND} <type> <what to make>`,
    getArgumentCompletions(prefix: string) {
      const items = commands.map((entry: any) => ({
        value: String(entry.text || "").replace(/^\/\S+\s*/, ""),
        label: entry.type || String(entry.text || ""),
        description: entry.title || "",
      })).filter((item: any) => item.value.startsWith(prefix));
      return items.length ? items : null;
    },
    handler(args: string) {
      const text = `/skill:${COMMAND}${args && args.trim() ? ` ${args.trim()}` : ""}`;
      const idle = typeof ctx?.isIdle === "function" ? ctx.isIdle() : true;
      if (idle) pi.sendUserMessage(text, { expandPromptTemplates: true });
      else pi.sendUserMessage(text, { expandPromptTemplates: true, deliverAs: "followUp" });
    },
  });

  pi.on("session_start", (_event: any, c: any) => {
    ctx = c;
    closed = false;
    attachedSession = "";
    if (daemonRunning() || runtimeDir()) {
      void connect().catch((error) => debug(`connect: ${error}`));
    }
  });

  pi.on("session_shutdown", () => {
    closed = true;
    ctx = null;
    connected = false;
    connecting = null;
    attachedSession = "";
    if (reconnectTimer) { try { clearTimeout(reconnectTimer); } catch { /* gone */ } reconnectTimer = null; }
    try { ws?.close(); } catch { /* gone */ }
    ws = null;
    for (const [, waiter] of pending) waiter.reject(new Error("The Pi session ended"));
    pending.clear();
  });

  pi.on("resources_discover", async () => {
    if (runtimeDir()) {
      try { await connect(); } catch (error) { debug(`resources_discover connect: ${error}`); }
    }
    return { skillPaths: [skillsRoot()] };
  });

  pi.on("before_agent_start", (event: any) => {
    const options = event?.systemPromptOptions;
    if (!options) return;
    options.sections = options.sections || {};
    if (prompt) options.sections[PROMPT_SECTION] = prompt;
  });

  pi.on("agent_start", () => { running = true; status("running"); });
  pi.on("agent_settled", () => { running = false; status("idle"); });
  pi.on("agent_end", () => { running = false; status("idle"); });

  pi.on("tool_result", (event: any, c: any) => {
    if (!connected || event?.isError) return;
    if (event?.toolName !== "write" && event?.toolName !== "edit") return;
    const path = event?.input?.path;
    if (typeof path !== "string" || !path) return;
    const caller = callerOf(c);
    void request("agent.wrote", { paths: [absolutePath(path, caller.workspace)], caller }).catch((error) => debug(`wrote: ${error}`));
  });

  // Gexi bundles the Open Artifacts runtime beside the app and exports it to
  // this Pi child. Connect as soon as the extension loads so the tools, the
  // prompt section and the skill exist before the first model turn; a Sweet
  // session running outside Gexi has no bundled runtime and connects lazily
  // only when a daemon is already running and a tool is called.
  if (runtimeDir()) {
    void connect().catch((error) => debug(`connect: ${error}`));
  }
}
