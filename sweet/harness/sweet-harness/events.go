package sweetharness

import (
	"fmt"
	"math"
	"os"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	sdk "github.com/Pi-in-Go/PiG/extensions/sdk"
)

func envPositiveFloat(name string) float64 {
	f, err := strconv.ParseFloat(strings.TrimSpace(os.Getenv(name)), 64)
	if err != nil || math.IsNaN(f) || math.IsInf(f, 0) || f <= 0 {
		return 0
	}
	return f
}

func cloneMap(m map[string]any) map[string]any {
	out := make(map[string]any, len(m))
	for k, v := range m {
		out[k] = v
	}
	return out
}

func setSection(data map[string]any, name, value string) bool {
	opts, ok := data["systemPromptOptions"].(map[string]any)
	if !ok {
		return false
	}
	secs, ok := opts["sections"].(*sdk.SystemPromptSections)
	if !ok || secs == nil {
		return false
	}
	secs.Set(name, value)
	return true
}

func cuaDriverOnPath() bool {
	_, err := exec.LookPath("cua-driver")
	return err == nil
}

func registerPromptSections(e *sdk.Extension) {
	e.OnEvent(sdk.EventBeforeAgentStart, func(_ sdk.Context, data map[string]any) (any, error) {
		setSection(data, "sweet_reasoning", "## Reasoning guidance\n\n"+reasoningGuidance)
		setSection(data, "sweet_problem_solving", problemSolvingGuidance)
		setSection(data, "sweet_codemode_syntax", codemodeSyntaxGuidance)
		setSection(data, "sweet_subagents", subagentGuidancePig)
		if cuaDriverOnPath() {
			setSection(data, "cua_driver", cuaGuidance)
		}
		return nil, nil
	})
}

type progressState struct {
	mu           sync.Mutex
	budget       float64
	startedAt    time.Time
	lastReminder time.Time
	sent         map[float64]bool
}

// assistantHasText reports whether the most recent assistant message carried
// visible text, meaning the model already gave the user a progress update.
func assistantHasText(messages []any) bool {
	for i := len(messages) - 1; i >= 0; i-- {
		m, ok := messages[i].(map[string]any)
		if !ok {
			continue
		}
		role, _ := m["role"].(string)
		if role != "assistant" {
			continue
		}
		switch c := m["content"].(type) {
		case string:
			return strings.TrimSpace(c) != ""
		case []any:
			for _, part := range c {
				pm, ok := part.(map[string]any)
				if !ok {
					continue
				}
				t, _ := pm["type"].(string)
				text, _ := pm["text"].(string)
				if (t == "text" || t == "output_text" || t == "input_text") && strings.TrimSpace(text) != "" {
					return true
				}
			}
		}
		return false
	}
	return false
}

func timeBudgetGuidance(seconds float64) string {
	budget := int(math.Round(seconds))
	return fmt.Sprintf("## Time budget\n\nYou have about %d seconds for this task. Plan so the required output and final answer are written well before that limit; reserve roughly the last 20%% for that.", budget)
}

func timeReminder(elapsed, budget, pct float64) string {
	used := int(math.Round(elapsed))
	total := int(math.Round(budget))
	p := int(math.Round(pct * 100))
	if pct >= 0.9 {
		return fmt.Sprintf("Time check: about %ds of your %ds budget has elapsed (%d%%). Stop exploring now and deliver your best current result immediately, even if incomplete; write the required output or answer first, then state what remains.", used, total, p)
	}
	if pct >= 0.75 {
		return fmt.Sprintf("Time check: about %ds of your %ds budget has elapsed (%d%%). Wrap up now: finish the current step, write the required output or answer, and summarize. Do not start new searches, downloads, or extra verification.", used, total, p)
	}
	return fmt.Sprintf("Time check: about %ds of your %ds budget has elapsed (%d%%). Start converging: keep only steps that directly produce or verify the required answer or output.", used, total, p)
}

func registerProgressEvents(e *sdk.Extension) {
	ps := &progressState{sent: map[float64]bool{}}
	e.OnEvent(sdk.EventBeforeAgentStart, func(_ sdk.Context, data map[string]any) (any, error) {
		ps.mu.Lock()
		ps.budget = envPositiveFloat("SWEET_TIME_BUDGET_SEC")
		ps.startedAt = time.Now()
		ps.lastReminder = time.Time{}
		ps.sent = map[float64]bool{}
		budget := ps.budget
		ps.mu.Unlock()
		setSection(data, "sweet_progress", progressGuidance+"\n\n"+stoppingGuidance+"\n\n"+batchingGuidance)
		if budget > 0 {
			setSection(data, "sweet_time_budget", timeBudgetGuidance(budget))
		}
		return nil, nil
	})
	e.OnEvent(sdk.EventBeforeProviderRequest, func(_ sdk.Context, data map[string]any) (any, error) {
		payload, ok := data["payload"].(map[string]any)
		if !ok {
			return nil, nil
		}
		messages, ok := payload["messages"].([]any)
		if !ok || len(messages) == 0 {
			return nil, nil
		}
		var reminders []string
		if last, ok := messages[len(messages)-1].(map[string]any); ok {
			if role, _ := last["role"].(string); role == "tool" {
				ps.mu.Lock()
				recent := !ps.lastReminder.IsZero() && time.Since(ps.lastReminder) < 20*time.Second
				if !recent && !assistantHasText(messages) {
					ps.lastReminder = time.Now()
					reminders = append(reminders, progressReminder)
				}
				ps.mu.Unlock()
			}
		}
		ps.mu.Lock()
		budget := ps.budget
		if budget > 0 {
			elapsed := time.Since(ps.startedAt).Seconds()
			pct := elapsed / budget
			thresholds := []float64{0.5, 0.75, 0.9}
			crossed := -1.0
			for _, t := range thresholds {
				if pct >= t && !ps.sent[t] {
					crossed = t
				}
			}
			if crossed >= 0 {
				for _, t := range thresholds {
					if pct >= t {
						ps.sent[t] = true
					}
				}
				reminders = append(reminders, timeReminder(elapsed, budget, crossed))
			}
		}
		ps.mu.Unlock()
		if len(reminders) == 0 {
			return nil, nil
		}
		payload["messages"] = append(messages, map[string]any{"role": "system", "content": strings.Join(reminders, "\n\n")})
		return payload, nil
	})
}

var truncatedStreamRe = regexp.MustCompile("(?i)malformed server-sent event JSON|malformed newline-delimited JSON|stream ended without finish_reason|stream ended before message_stop|stream ended before a terminal response event")

func registerStreamRetry(e *sdk.Extension) {
	e.OnEvent(sdk.EventMessageEnd, func(_ sdk.Context, data map[string]any) (any, error) {
		msg, ok := data["message"].(map[string]any)
		if !ok {
			return nil, nil
		}
		role, _ := msg["role"].(string)
		stop, _ := msg["stopReason"].(string)
		if role != "assistant" || stop != "error" {
			return nil, nil
		}
		em, _ := msg["errorMessage"].(string)
		if em == "" || strings.HasPrefix(em, streamRetryPrefix) {
			return nil, nil
		}
		if !truncatedStreamRe.MatchString(em) {
			return nil, nil
		}
		out := cloneMap(msg)
		out["stopReason"] = "error"
		out["errorMessage"] = streamRetryPrefix + strings.TrimSpace(em) + ")"
		return map[string]any{"message": out}, nil
	})
}
