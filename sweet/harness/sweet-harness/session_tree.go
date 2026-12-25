package sweetharness

import (
	"strings"

	sdk "github.com/Pi-in-Go/PiG/extensions/sdk"
)

func treeContentText(content any) string {
	switch v := content.(type) {
	case string:
		return v
	case []any:
		var parts []string
		for _, block := range v {
			if m, ok := block.(map[string]any); ok {
				if t, _ := m["type"].(string); t == "text" {
					if s, ok := m["text"].(string); ok {
						parts = append(parts, s)
					}
				}
			}
		}
		return strings.Join(parts, "\n")
	}
	return ""
}

func registerSessionTree(e *sdk.Extension) {
	e.Command("sweet-tree-navigate", "Sweet internal: navigate to a session tree entry", func(ctx sdk.Context, args string) error {
		id := strings.TrimSpace(args)
		if id == "" {
			ctx.Notify("未指定要切换的会话条目", "error")
			return nil
		}
		editorText := ""
		entry, err := ctx.SessionManager().GetEntry(id)
		if err == nil && entry != nil {
			if t, _ := entry["type"].(string); t == "message" {
				if msg, ok := entry["message"].(map[string]any); ok {
					if role, _ := msg["role"].(string); role == "user" {
						editorText = treeContentText(msg["content"])
					}
				}
			} else if t == "custom_message" {
				editorText = treeContentText(entry["content"])
			}
		}
		res, err := ctx.NavigateTree(id, map[string]any{"summarize": false})
		if err != nil {
			ctx.Notify("无法切换分支："+err.Error(), "error")
			return nil
		}
		if res.Cancelled {
			ctx.Notify("切换分支已取消", "warning")
			return nil
		}
		ctx.SetEditorText(editorText)
		return nil
	})
}
