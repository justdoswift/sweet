package sweetharness

import (
	"regexp"
	"strings"
	"unicode/utf8"

	sdk "github.com/Pi-in-Go/PiG/extensions/sdk"
)

var reasoningFields = []string{"reasoning_content", "reasoning", "reasoning_text"}

const dsmlBar = "\uFF5C"
const dsmlMarkAll = dsmlBar + "\u200BDSML" + dsmlBar
const omittedReply = "(malformed reply omitted)"

var dsmlMarkRe = regexp.MustCompile(dsmlMarkAll)
var dsmlTagRe = regexp.MustCompile("</?\\s*" + dsmlMarkAll + "[^>]*>")
var dsmlMarkAllRe = regexp.MustCompile(dsmlMarkAll)
var wsRe = regexp.MustCompile("\\s+")

func isDeepSeek(s string) bool {
	return strings.Contains(strings.ToLower(s), "deepseek")
}

func stripDSML(s string) string {
	s = dsmlTagRe.ReplaceAllString(s, "")
	return dsmlMarkAllRe.ReplaceAllString(s, "")
}

func compactText(s string) string {
	return wsRe.ReplaceAllString(stripDSML(s), "")
}

func textOfContent(content any) string {
	switch v := content.(type) {
	case string:
		return v
	case []any:
		var parts []string
		for _, b := range v {
			if m, ok := b.(map[string]any); ok {
				if t, _ := m["type"].(string); t == "text" {
					s, _ := m["text"].(string)
					parts = append(parts, s)
				}
			}
		}
		return strings.Join(parts, "\n")
	}
	return ""
}

func reasoningOfMsg(msg map[string]any) string {
	for _, f := range reasoningFields {
		if s, ok := msg[f].(string); ok {
			return s
		}
	}
	return ""
}

func degenerateEcho(msg map[string]any) bool {
	raw := textOfContent(msg["content"])
	if raw == "" || utf8.RuneCountInString(raw) < 30 {
		return false
	}
	if dsmlMarkRe.MatchString(raw) {
		return true
	}
	reasoning := reasoningOfMsg(msg)
	if reasoning == "" {
		return false
	}
	t := compactText(raw)
	r := compactText(reasoning)
	if t == "" || r == "" {
		return false
	}
	return strings.HasPrefix(r, t) || strings.HasPrefix(t, r)
}

func blankContent(msg map[string]any) {
	switch c := msg["content"].(type) {
	case string:
		msg["content"] = omittedReply
	case []any:
		replaced := false
		for _, b := range c {
			if m, ok := b.(map[string]any); ok {
				if t, _ := m["type"].(string); t == "text" {
					if replaced {
						m["text"] = ""
					} else {
						m["text"] = omittedReply
						replaced = true
					}
				}
			}
		}
	}
}

func degenerateTurn(msg map[string]any) bool {
	if role, _ := msg["role"].(string); role != "assistant" {
		return false
	}
	if stop, _ := msg["stopReason"].(string); stop != "stop" {
		return false
	}
	blocks, _ := msg["content"].([]any)
	for _, b := range blocks {
		if m, ok := b.(map[string]any); ok {
			if t, _ := m["type"].(string); t == "toolCall" {
				return false
			}
		}
	}
	var texts, thinkings []string
	for _, b := range blocks {
		m, ok := b.(map[string]any)
		if !ok {
			continue
		}
		switch t, _ := m["type"].(string); t {
		case "text":
			s, _ := m["text"].(string)
			texts = append(texts, s)
		case "thinking":
			s, _ := m["thinking"].(string)
			thinkings = append(thinkings, s)
		}
	}
	text := strings.Join(texts, "\n")
	if text == "" || utf8.RuneCountInString(text) < 30 {
		return false
	}
	if dsmlMarkRe.MatchString(text) {
		return true
	}
	thinking := strings.Join(thinkings, "\n")
	if thinking == "" {
		return false
	}
	t := compactText(text)
	th := compactText(thinking)
	if t == "" || th == "" {
		return false
	}
	return strings.HasPrefix(th, t) || strings.HasPrefix(t, th)
}

func registerDeepSeek(e *sdk.Extension) {
	e.OnEvent(sdk.EventMessageEnd, func(_ sdk.Context, data map[string]any) (any, error) {
		msg, ok := data["message"].(map[string]any)
		if !ok || !degenerateTurn(msg) {
			return nil, nil
		}
		model, _ := msg["model"].(string)
		provider, _ := msg["provider"].(string)
		if !isDeepSeek(model + " " + provider) {
			return nil, nil
		}
		out := cloneMap(msg)
		out["stopReason"] = "error"
		out["errorMessage"] = "Provider returned an error: malformed reply (reasoning echoed into content)"
		return map[string]any{"message": out}, nil
	})
	e.OnEvent(sdk.EventBeforeProviderRequest, func(_ sdk.Context, data map[string]any) (any, error) {
		payload, ok := data["payload"].(map[string]any)
		if !ok {
			return nil, nil
		}
		model, _ := payload["model"].(string)
		baseURL, _ := payload["base_url"].(string)
		if !isDeepSeek(model) && !isDeepSeek(baseURL) {
			return nil, nil
		}
		messages, _ := payload["messages"].([]any)
		changed := false
		for _, raw := range messages {
			msg, ok := raw.(map[string]any)
			if !ok {
				continue
			}
			if role, _ := msg["role"].(string); role != "assistant" {
				continue
			}
			if degenerateEcho(msg) {
				blankContent(msg)
				changed = true
			} else {
				switch c := msg["content"].(type) {
				case string:
					if dsmlMarkRe.MatchString(c) {
						msg["content"] = stripDSML(c)
						changed = true
					}
				case []any:
					for _, b := range c {
						if m, ok := b.(map[string]any); ok {
							if t, _ := m["type"].(string); t == "text" {
								if txt, ok := m["text"].(string); ok && dsmlMarkRe.MatchString(txt) {
									m["text"] = stripDSML(txt)
									changed = true
								}
							}
						}
					}
				}
			}
			for _, f := range reasoningFields {
				if _, exists := msg[f]; exists {
					delete(msg, f)
					changed = true
				}
			}
		}
		if changed {
			return payload, nil
		}
		return nil, nil
	})
}
