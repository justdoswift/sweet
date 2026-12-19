// Written by gexi. Sweet's task checklist tool.
//
// The model keeps a short, visible plan for normal multi-step tasks. Each call
// replaces the whole list, so the state is always the last successful tool
// result and can be rebuilt from the session. The TUI reads the same result
// details to paint the completed/total badge on the composer and the full
// list in its popup; this extension itself owns no files.
import { StringEnum } from "@earendil-works/pi-ai";
import { Type } from "typebox";

const ChecklistParams = Type.Object({
	todos: Type.Array(
		Type.Object({
			text: Type.String({ description: "Short imperative description of one step" }),
			status: StringEnum(["pending", "in_progress", "completed"] as const),
		}),
		{
			description:
				"The complete ordered checklist. Every call replaces the previous list; pass [] to clear it.",
		},
	),
});

const CHECKLIST_GUIDANCE = [
	"## Task checklist",
	"",
	"- For a normal task that needs several distinct steps, create the checklist before starting with the whole plan: usually 3-8 short, verifiable items, and fewer for small tasks. This is part of ordinary work, not a separate plan mode.",
	"- In Sweet's default codemode environment, call it inside a codemode script: `const r = await tools.checklist({ todos: [{ text: \"Read the code\", status: \"in_progress\" }, { text: \"Run tests\", status: \"pending\" }] }); text(r);`. If a direct checklist tool is exposed, call that instead.",
	"- Every call sends the complete ordered list and replaces the previous list; statuses are pending, in_progress or completed. Keep exactly one in_progress while working, mark each item completed as soon as it is done, and update the list when the plan changes or clear it with todos: [].",
	"- Skip the checklist for trivial single-step requests and pure questions; never let maintaining it delay the actual work.",
].join("\n");

interface ChecklistItem {
	text: string;
	status: "pending" | "in_progress" | "completed";
}

const CHECKLIST_STATUS_VALUES = "pending | in_progress | completed";
const CHECKLIST_EXAMPLE = 'tools.checklist({ todos: [{ text: "Read the code", status: "in_progress" }] })';

function validateChecklistArgs(args: any): void {
	const todos = args?.todos;
	if (!Array.isArray(todos)) {
		throw new Error(`checklist: todos must be an array of { text, status }. Example: ${CHECKLIST_EXAMPLE}`);
	}
	for (let i = 0; i < todos.length; i++) {
		const item = todos[i];
		if (!item || typeof item !== "object" || Array.isArray(item)) {
			throw new Error(`checklist: todos[${i}] must be an object { text, status }. Example: ${CHECKLIST_EXAMPLE}`);
		}
		if (typeof item.text !== "string" || item.text.trim() === "") {
			throw new Error(`checklist: todos[${i}].text must be a non-empty string. Example: ${CHECKLIST_EXAMPLE}`);
		}
		if (item.status === undefined || item.status === null || item.status === "") {
			throw new Error(`checklist: todos[${i}].status is required; allowed values: ${CHECKLIST_STATUS_VALUES}. Example: ${CHECKLIST_EXAMPLE}`);
		}
		if (item.status !== "pending" && item.status !== "in_progress" && item.status !== "completed") {
			throw new Error(`checklist: todos[${i}].status ${JSON.stringify(item.status)} is invalid; allowed values: ${CHECKLIST_STATUS_VALUES}. Example: ${CHECKLIST_EXAMPLE}`);
		}
	}
}

function normalize(items: any): ChecklistItem[] {
	if (!Array.isArray(items)) return [];
	const out: ChecklistItem[] = [];
	for (const raw of items) {
		const text = String(raw?.text ?? "").trim();
		if (!text) continue;
		const status = raw?.status === "completed" || raw?.status === "in_progress" ? raw.status : "pending";
		out.push({ text, status });
		if (out.length >= 100) break;
	}
	return out;
}

function summary(todos: ChecklistItem[]): string {
	if (todos.length === 0) return "Checklist cleared.";
	const done = todos.filter((t) => t.status === "completed").length;
	const lines = todos.map((t, i) => {
		const mark = t.status === "completed" ? "[x]" : t.status === "in_progress" ? "[>]" : "[ ]";
		return `${mark} ${i + 1}. ${t.text}`;
	});
	return `Checklist ${done}/${todos.length} completed.\n${lines.join("\n")}`;
}

export default function (pi: any) {
	if (typeof pi?.registerTool !== "function") return;

	pi.registerTool({
		name: "checklist",
		label: "Checklist",
		description:
			"Maintain the user-visible task checklist shown by Sweet's terminal UI. Pass the complete ordered list in todos every time; it replaces the previous list ([] clears it). In Sweet's default codemode environment call it as await tools.checklist({ todos: [...] }) inside a codemode script. Use it for ordinary multi-step tasks before starting: keep exactly one item in_progress, mark each item completed immediately when done, and remove or add items when the plan changes. Skip it for trivial single-step requests.",
		parameters: ChecklistParams,
		prepareArguments: (args: unknown) => {
			validateChecklistArgs(args);
			return args;
		},

		async execute(_toolCallId: string, params: any) {
			validateChecklistArgs(params);
			const todos = normalize(params?.todos);
			return {
				content: [{ type: "text", text: summary(todos) }],
				details: { todos },
			};
		},
	});

	if (typeof pi?.on === "function") {
		try {
			pi.on("before_agent_start", (event: any) => {
				const sections = event?.systemPromptOptions?.sections;
				if (!sections) return;
				sections.sweet_checklist = CHECKLIST_GUIDANCE;
			});
		} catch {
			// A Pi without prompt sections must not break the session.
		}
	}
}
