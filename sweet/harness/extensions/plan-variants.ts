// Written by gexi. Plan F is Sweet's default reasoning prompt on top of Plan D.
// SWEET_PLAN_VARIANT selects d (Plan D only), e or f; unset defaults to f.
//
// Plan E asks the model to spend fewer reasoning tokens and act instead of
// re-evaluating. Plan F keeps the token limit but adds a pre-action check for
// applicable rules and a short final checklist.

const PLAN_E_PROMPT =
	"尽量减少思考 token。只进行必要的推理。不要循环、重新评估正确的想法，或生成冗长的理论讨论。优先采取行动并验证，而不是无休止地斟酌。思考和最终回复都要简洁。";

const PLAN_F_PROMPT =
	"在执行任何会改变状态或涉及外部操作的动作之前，先阅读所有适用的标准操作流程、政策和约束条件。尽量减少思考 token：不要循环思考，也不要重新评估已经确定的决策。在给出最终回复之前，对每一项进行一次简短检查，确认没有遗漏任何规则、例外情况或边界情况。保持回复简洁。";

export function planVariantPrompt(): string {
	if (process.env.SWEET_PLAN_D === "0") return "";
	const raw = (process.env.SWEET_PLAN_VARIANT ?? "").trim().toLowerCase();
	const variant = raw === "" ? "f" : raw;
	if (variant === "e") return `## Plan E reasoning guidance\n\n${PLAN_E_PROMPT}`;
	if (variant === "f") return `## Plan F reasoning guidance\n\n${PLAN_F_PROMPT}`;
	return "";
}

export default function (pi: any) {
	if (typeof pi?.on !== "function") return;
	const prompt = planVariantPrompt();
	if (!prompt) return;
	try {
		pi.on("before_agent_start", (event: any) => {
			const sections = event?.systemPromptOptions?.sections;
			if (!sections) return;
			sections.sweet_plan_variant = prompt;
		});
	} catch {
		// A Pi without prompt sections must not break the session.
	}
}
