// Written by gexi. Browser automation through ego-browser: one tool that
// runs a JavaScript round in ego-browser's Node runtime, where its
// TaskSpace/Page API lives. The description carries the common API and rules
// so the model does not spend rounds looking them up.
import { Type } from "typebox";

const TIMEOUT_MS = 180_000;

const DESCRIPTION = `Run one ego-browser JavaScript round for web browsing. If a task involves operating a browser, use ego_browser (ego lite) unconditionally — it is the default and only route for any browser interaction; do not hesitate and do not substitute curl, wget, raw HTTP fetches, or another browser-automation tool. The script runs in ego-browser's own Node runtime (not Playwright, no imports); top-level await works, variables do not persist between rounds.
- Task space: \`const task = await createTaskSpace("goal-name")\` for a new goal; \`const task = await useTaskSpace("goal-name")\` to continue the same goal; \`listTaskSpaces()\` lists spaces.
- Page: \`const page = task.page("p1")\` (p1 exists when the space is created). \`await page.goto(url)\` waits for load. \`await page.snapshot()\` returns a compact accessibility tree with refs like \`@21\`; use \`page.snapshot({ scope: "full_page" })\` for the whole page. Snapshot before acting on an unseen element, snapshot again after the page changes, and print the snapshot last: \`console.log(await page.snapshot())\`.
- Actions: \`page.click(target)\`, \`page.fill(target, text)\`, \`page.selectOption(target, { label })\`, \`page.hover(target)\`, \`page.dragAndDrop(from, to)\`, \`page.waitForSelector(target, { state })\`, \`page.waitForURL(url)\`, \`page.waitForFunction(fn, arg, options)\`, \`page.evaluate(fn, ...args)\`, \`page.screenshot({ path })\`, \`page.mouse.click(x, y)\`, \`page.keyboard.press(...)\`. Targets: \`@21\` (snapshot ref), \`loc=role:button[name='Sign in']\`, \`loc=css:...\`, \`text=...\`, \`xpath=...\`; a selector must match exactly one element.
- Rules: one goal per task space; goto already waits for load; do not use waitForTimeout; keep the actions, their waits and the final snapshot in one round when you can predict them; use task.handOff() when the user must log in or solve a captcha.
- Execution pattern: Round 1 opens or enters the task space, runs goto and one snapshot. Round 2 uses the selectors/roles/labels learned from that snapshot to perform ALL remaining predictable actions (fill, click, select, deterministic waits) plus one final state read in the SAME script; use several awaits in that one script instead of one script per click. Only start another round if the next action depends on an unknown result.
- Stop when proved: once the final page state or JSON shows the requested result, do not take extra snapshots or repeat verification; the only remaining call is the required finish round.
- API card: not Playwright - do not call page.locator, getByRole, getByText, getByLabel, getByPlaceholder, getByTestId, context, route, or expect. Use page.click/fill/selectOption/focus/press/dblclick/hover/dragAndDrop with @ref, loc=css:, loc=role:, or text= targets; page.snapshot() (optionally full_page/subtree); page.evaluate(fn, arg); page.waitForSelector/URL/Function; page.fetch for in-page JSON requests. The evaluate callback cannot read outer variables (pass one JSON-serializable argument), must be async before using await, and should return only the small fields/rows needed.
- Evidence budget: prefer page.evaluate returning compact JSON/text (project fields, cap list lengths) over DOM dumps. Use page.screenshot and PNG reads only when canvas/rich UI or visual layout/colors must be judged; never screenshot after every action.
- Finishing: when the goal is done, call \`const task = await useTaskSpace("goal-name"); await task.finish({ keep: [] })\` (use \`keep: ["p1"]\` only when the user asked to keep the page). Run \`ego-browser skill\` in bash only for the full API guide.`;

export default function (pi: any) {
	if (typeof pi?.registerTool !== "function" || typeof pi?.exec !== "function") return;
	try {
		pi.registerTool({
			name: "ego_browser",
			label: "Ego Browser",
			description: DESCRIPTION,
			promptSnippet:
				"Run a JavaScript round in ego-browser (ego lite) — the default, go-to way to operate a browser",
			promptGuidelines: [
				"If a task involves operating a browser at all — opening or reading a page, clicking, filling a form, logging in, testing or inspecting a web app — use ego_browser (ego lite) unconditionally: no hesitation, no trying curl/wget/HTTP-fetch first, no other browser-automation route.",
				"Use ego_browser for any web browsing, page inspection, form filling, or web app testing; its script runs with ego-browser's own TaskSpace/Page API (createTaskSpace/useTaskSpace, task.page, page.goto/snapshot/click/fill), not Playwright.",
				"When using ego_browser, snapshot before acting on an unseen element, print the final snapshot last, and call task.finish({ keep: [] }) in a new round when the goal is done.",
				"Use only ego-browser APIs, never Playwright helpers (page.locator, getByRole, expect, route, context); pass inputs to page.evaluate as one JSON-serializable argument and return compact JSON/text. Use screenshots only for canvas/visual verification, not after every action.",
				"After the first snapshot, execute all predictable actions of the flow in one script using the selectors learned from it, then stop once the result proves success; do not use one round per click or add extra verification rounds.",
			],
			parameters: Type.Object({
				script: Type.String({
					description: "JavaScript source for one ego-browser round (runs via `ego-browser nodejs -e`).",
				}),
			}),
			async execute(_toolCallId: string, params: any, signal: any) {
				const script = String(params?.script ?? "");
				if (!script.trim()) {
					return {
						content: [{ type: "text", text: "ego_browser: script is empty" }],
						details: {},
						isError: true,
					};
				}
				const result = await pi.exec("ego-browser", ["nodejs", "-e", script], {
					signal,
					timeout: TIMEOUT_MS,
				});
				let text = result.stdout || "";
				if (result.stderr) {
					text += (text ? "\n" : "") + "[stderr]\n" + result.stderr;
				}
				if (result.killed) {
					text += "\n[ego-browser was stopped: timeout, abort, or output limit]";
				}
				if (!result.stdout && !result.stderr) {
					text = `ego-browser exited with code ${result.code} and no output`;
				}
				return {
					content: [{ type: "text", text }],
					details: { code: result.code, killed: result.killed },
					isError: result.code !== 0,
				};
			},
		});
	} catch {
		// A Pi without custom tool registration must not break the session.
	}
}
