package sweet

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestPlanVariantPrompts: Plan F is the only active reasoning prompt on top
// of the Sweet tool layer. Legacy variant names resolve to Plan F; archived
// Plan D, E and G prompts are never injected.
func TestPlanVariantPrompts(t *testing.T) {
	piPath, err := exec.LookPath("pi")
	if err != nil {
		t.Skip("pi is not on PATH")
	}
	const planFSection = "## Plan F reasoning guidance"
	const planF = "在执行任何会改变状态或涉及外部操作的动作之前，先阅读所有适用的标准操作流程、政策和约束条件。尽量减少思考 token：不要循环思考，也不要重新评估已经确定的决策。在给出最终回复之前，对每一项进行一次简短检查，确认没有遗漏任何规则、例外情况或边界情况。保持回复简洁。"
	const archivedD = "## Plan D tool behavior"
	const archivedE = "尽量减少思考 token。只进行必要的推理。不要循环、重新评估正确的想法，或生成冗长的理论讨论。"
	const archivedG = "## Plan G task-solving loop"
	cases := []struct {
		name    string
		variant string
		planD   string
		want    []string
		notWant []string
	}{
		{"default-plan-f", "", "1", []string{"sweet_plan_variant", planFSection, planF}, []string{archivedD, archivedE, archivedG}},
		{"plan-f", "f", "1", []string{"sweet_plan_variant", planFSection, planF}, []string{archivedD, archivedE, archivedG}},
		{"candidate-f2", "f2", "1", []string{"sweet_plan_variant", planFSection, planF}, []string{archivedD, archivedE, archivedG}},
		{"legacy-d-falls-back-to-f", "d", "1", []string{"sweet_plan_variant", planF}, []string{archivedD, archivedE, archivedG}},
		{"legacy-e-falls-back-to-f", "e", "1", []string{"sweet_plan_variant", planF}, []string{archivedD, archivedE, archivedG}},
		{"legacy-g-falls-back-to-f", "g", "1", []string{"sweet_plan_variant", planF}, []string{archivedD, archivedE, archivedG}},
		{"plan-f-requires-tools", "f", "0", nil, []string{"sweet_plan_variant", planFSection, archivedD, archivedE, archivedG}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			workDir := t.TempDir()
			fake := newToolLayerFakeProvider(t, "text('ok')")
			agentDir := writeFakeAgentDir(t, fake.srv.URL)
			if err := os.WriteFile(filepath.Join(agentDir, "settings.json"), []byte("{\"codemode\":{\"mode\":\"only\"},\"defaultTools\":[\"+codemode\"]}"), 0o644); err != nil {
				t.Fatal(err)
			}
			t.Setenv("SWEET_HARNESS_DIR", t.TempDir())
			t.Setenv("SWEET_OUTPUT_DIR", filepath.Join(t.TempDir(), "output"))
			args := append(HarnessArgs(), "--no-session")
			env := append(os.Environ(),
				"PI_CODING_AGENT_DIR="+agentDir,
				"SWEET_PLAN_D="+tc.planD,
				"SWEET_PLAN_VARIANT="+tc.variant,
			)
			client, err := Start(Config{Pi: piPath, Args: args, Dir: workDir, Env: env})
			if err != nil {
				t.Fatal(err)
			}
			defer client.Close()
			ctx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
			defer cancel()
			if resp, err := client.Call(ctx, map[string]any{"type": "set_model", "provider": "probe", "modelId": "deepseek-test"}); err != nil || !resp.Success {
				t.Fatalf("set_model: %v %+v", err, resp)
			}
			if resp, err := client.Prompt(ctx, "check prompt"); err != nil || !resp.Success {
				t.Fatalf("prompt: %v %+v", err, resp)
			}
			for {
				select {
				case ev := <-client.Events():
					if ev.Type == "agent_settled" {
						goto settled
					}
				case <-ctx.Done():
					t.Fatal("timed out waiting for agent_settled")
				}
			}
		settled:
			reqs := fake.requests()
			if len(reqs) == 0 {
				t.Fatal("provider saw no request")
			}
			sys := systemText(reqs[0])
			for _, want := range tc.want {
				if !strings.Contains(sys, want) {
					t.Errorf("system prompt missing %q", want)
				}
			}
			for _, bad := range append(tc.notWant, "sweet_plan_d", archivedD) {
				if strings.Contains(sys, bad) {
					t.Errorf("system prompt unexpectedly contains %q", bad)
				}
			}
		})
	}
}
