// Plan F reasoning guidance for Sweet's stable harness.
const PLAN_F_PROMPT = "在执行任何会改变状态或涉及外部操作的动作之前，先阅读所有适用的标准操作流程、政策和约束条件。尽量减少思考 token：不要循环思考，也不要重新评估已经确定的决策。在给出最终回复之前，对每一项进行一次简短检查，确认没有遗漏任何规则、例外情况或边界情况。保持回复简洁。";

export default function (pi: any) {
	if (typeof pi?.on !== "function") return;
	try {
		pi.on("before_agent_start", (event: any) => {
			const sections = event?.systemPromptOptions?.sections;
			if (!sections) return;
			sections.sweet_plan_variant = "## Plan F reasoning guidance\n\n" + PLAN_F_PROMPT;
		});
	} catch {
		// A Pi without prompt sections must not break the session.
	}
}
