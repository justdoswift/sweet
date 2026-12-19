// Written by gexi. 0.0.1: Plan F reasoning prompt on top of the old
// Sweet tool layer behavior (before the E1 setup-budget fix). Kept intact so
// users can switch back with --harness-version=0.0.1. Plan D/E/G are archived
// under sweet/harness/archive/ and are not loaded.

const PLAN_F_PROMPT = "在执行任何会改变状态或涉及外部操作的动作之前，先阅读所有适用的标准操作流程、政策和约束条件。尽量减少思考 token：不要循环思考，也不要重新评估已经确定的决策。在给出最终回复之前，对每一项进行一次简短检查，确认没有遗漏任何规则、例外情况或边界情况。保持回复简洁。";

function harnessVersion(): string {
	const v = (process.env.SWEET_HARNESS_VERSION ?? "").trim().toLowerCase();
	if (v === "0.0.1" || v === "1" || v === "f" || v === "f1") return "0.0.1";
	if (v === "0.0.2" || v === "2" || v === "f2") return "0.0.2";
	const legacy = (process.env.SWEET_PLAN_VARIANT ?? "").trim().toLowerCase();
	return legacy === "f" ? "0.0.1" : "0.0.2";
}

function planFActive(): boolean {
	if (process.env.SWEET_PLAN_D === "0") return false;
	return harnessVersion() === "0.0.1";
}

export default function (pi: any) {
	if (typeof pi?.on !== "function") return;
	if (!planFActive()) return;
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
