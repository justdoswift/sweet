package sweet

import "testing"

func TestRenderMarkdownUniformBlockGap(t *testing.T) {
	src := "intro\n\nsecond\n\n- a\n- b\n\n```go\nfmt.Println(1)\n```\n\nend"
	lines := RenderMarkdown(src, 60)
	got := make([]string, len(lines))
	for i, l := range lines {
		got[i] = lineText(l)
	}
	want := []string{
		"intro",
		"",
		"second",
		"",
		"• a",
		"• b",
		"",
		"  fmt.Println(1)",
		"",
		"end",
	}
	if len(got) != len(want) {
		t.Fatalf("block lines = %q, want %q", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("line %d = %q, want %q (all: %q)", i, got[i], want[i], got)
		}
	}
}
