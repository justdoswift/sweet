package sweetharness

import (
	"encoding/json"
	"fmt"
	"math"
	"regexp"
	"strings"

	sdk "github.com/Pi-in-Go/PiG/extensions/sdk"
)

const defaultCodemodeTimeoutMs = 330000

func configuredTimeoutMs() int {
	if f := envPositiveFloat("SWEET_CODEMODE_TIMEOUT_MS"); f > 0 {
		return int(math.Round(f))
	}
	for _, name := range []string{"SWEET_BASH_TIMEOUT", "OPPI_BASH_TIMEOUT"} {
		if f := envPositiveFloat(name); f > 0 {
			return int(math.Round(f*1000)) + 30000
		}
	}
	return defaultCodemodeTimeoutMs
}

func withTimeout(code string, ms int) string {
	nl := strings.Index(code, "\n")
	first := code
	if nl >= 0 {
		first = code[:nl]
	}
	first = strings.TrimLeft(strings.TrimSuffix(first, "\r"), " \t")
	const prefix = "// @options:"
	if !strings.HasPrefix(first, prefix) {
		return fmt.Sprintf("// @options: {\"timeout_ms\": %d}\n%s", ms, code)
	}
	var options map[string]any
	if err := json.Unmarshal([]byte(strings.TrimSpace(first[len(prefix):])), &options); err != nil || options == nil {
		return code
	}
	current := float64(ms)
	if v, ok := options["timeout_ms"].(float64); ok && !math.IsNaN(v) && !math.IsInf(v, 0) && v > 0 {
		current = v
	}
	options["timeout_ms"] = math.Min(current, float64(ms))
	b, err := json.Marshal(options)
	if err != nil {
		return code
	}
	line := "// @options: " + string(b)
	if nl < 0 {
		return line
	}
	return line + code[nl:]
}

func readDeclaredTimeoutMs(code string) (float64, bool) {
	nl := strings.Index(code, "\n")
	first := code
	if nl >= 0 {
		first = code[:nl]
	}
	first = strings.TrimLeft(strings.TrimSuffix(first, "\r"), " \t")
	const prefix = "// @options:"
	if !strings.HasPrefix(first, prefix) {
		return 0, false
	}
	var options map[string]any
	if err := json.Unmarshal([]byte(strings.TrimSpace(first[len(prefix):])), &options); err != nil || options == nil {
		return 0, false
	}
	v, ok := options["timeout_ms"].(float64)
	if !ok || math.IsNaN(v) || math.IsInf(v, 0) || v <= 0 {
		return 0, false
	}
	return v, true
}

var wrappedCheckRe = regexp.MustCompile("\b(?:import|export)\b")

func registerCodemode(e *sdk.Extension) {
	e.OnEvent(sdk.EventToolCall, func(_ sdk.Context, data map[string]any) (any, error) {
		if name, _ := data["toolName"].(string); name != "codemode" {
			return nil, nil
		}
		input, ok := data["input"].(map[string]any)
		if !ok {
			return nil, nil
		}
		code, ok := input["code"].(string)
		if !ok || strings.TrimSpace(code) == "" {
			return nil, nil
		}
		if problem := checkCodemodeSyntax(code); problem != nil {
			if repaired, ok := tryRepairTemplateBackticks(code); ok {
				code = repaired
			} else {
				return map[string]any{"block": true, "reason": formatSyntaxProblem(*problem, code)}, nil
			}
		}
		if repaired, ok := repairLiteralTemplateInterpolations(code); ok {
			code = repaired
		}
		timed := withTimeout(code, configuredTimeoutMs())
		outer, hasOuter := readDeclaredTimeoutMs(timed)
		if !hasOuter {
			input["code"] = timed
			return nil, nil
		}
		wrapped := wrapCodemodeRuntime(timed, outer)
		needsWrappedCheck := wrappedCheckRe.MatchString(timed) || strings.HasPrefix(timed, "#!")
		if !needsWrappedCheck || checkCodemodeSyntax(wrapped) == nil {
			input["code"] = wrapped
		} else {
			input["code"] = timed
		}
		return nil, nil
	})
}
