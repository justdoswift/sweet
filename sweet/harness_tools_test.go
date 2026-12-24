package sweet

import (
	"strings"
	"testing"
)

// systemText joins the system and developer messages of one recorded request,
// which is how the harness tests read what Pi told the model.
func systemText(req map[string]any) string {
	msgs, _ := req["messages"].([]any)
	var b strings.Builder
	for _, m := range msgs {
		msg, _ := m.(map[string]any)
		if msg["role"] == "system" || msg["role"] == "developer" {
			switch c := msg["content"].(type) {
			case string:
				b.WriteString(c)
			case []any:
				for _, part := range c {
					if p, ok := part.(map[string]any); ok {
						if t, ok := p["text"].(string); ok {
							b.WriteString(t)
						}
					}
				}
			}
		}
	}
	return b.String()
}

var _ = testing.Short
