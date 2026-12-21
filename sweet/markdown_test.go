package sweet

import (
	"strings"
	"testing"
)

func lineText(l Line) string {
	var b strings.Builder
	for _, s := range l {
		b.WriteString(s.Text)
	}
	return b.String()
}

func hasSpan(lines []Line, text, style string) bool {
	for _, l := range lines {
		for _, s := range l {
			if s.Text == text && s.Style == style {
				return true
			}
		}
	}
	return false
}

func hasStyledText(lines []Line, text string) bool {
	for _, l := range lines {
		for _, s := range l {
			if s.Style != "" && strings.Contains(s.Text, text) {
				return true
			}
		}
	}
	return false
}

func TestRenderMarkdownInlineStyles(t *testing.T) {
	lines := RenderMarkdown("# Title\n\nHello **bold** and `code` and *em*.", 80)
	if !hasSpan(lines, "Title", "1") {
		t.Fatalf("heading is not body-colored bold: %+v", lines)
	}
	if !hasSpan(lines, "bold", "1") {
		t.Fatalf("strong is not bold: %+v", lines)
	}
	if !hasSpan(lines, "code", syntaxStyleInlineCode) {
		t.Fatalf("inline code is not highlighted with its own color: %+v", lines)
	}
	if !hasSpan(lines, "em", "3") {
		t.Fatalf("emphasis is not italic: %+v", lines)
	}
}

func TestRenderMarkdownCodeBlockAndList(t *testing.T) {
	src := "Run:\n\n```go\nfmt.Println(\"hi\")\n```\n\n- one\n- two"
	lines := RenderMarkdown(src, 60)
	if !hasStyledText(lines, "Println") {
		t.Fatalf("code block call is not syntax-highlighted: %+v", lines)
	}
	var text []string
	for _, l := range lines {
		text = append(text, lineText(l))
	}
	joined := strings.Join(text, "\n")
	if !strings.Contains(joined, "• one") || !strings.Contains(joined, "• two") {
		t.Fatalf("list markers missing:\n%s", joined)
	}
	if !strings.Contains(joined, "  fmt.Println") {
		t.Fatalf("code block is not indented:\n%s", joined)
	}
}

// CJK text takes two cells per character, so a line of ten characters at
// width 20 fits exactly and at width 19 has to wrap.
func TestRenderMarkdownColorHighlights(t *testing.T) {
	src := "## 标题\n\n用 `code` 和 [link](https://example.com)。\n\n- item\n\n| Head |\n|---|\n| cell |\n\n```go\nfmt.Println(1)\n```"
	lines := RenderMarkdown(src, 80)
	for _, check := range []struct{ text, style string }{
		{"标题", "1"},
		{"code", syntaxStyleInlineCode},
		{"link", syntaxStyleLink},
		{" (https://example.com)", syntaxStyleLinkMuted},
		{"• item", ""},
		{"Head", "1"},
	} {
		if !hasSpan(lines, check.text, check.style) {
			t.Errorf("missing highlight %q style %q in %+v", check.text, check.style, lines)
		}
	}
	if !hasStyledText(lines, "Println") {
		t.Errorf("code block call is not syntax-highlighted: %+v", lines)
	}
}

func TestRenderMarkdownInlineCodeClassifiesTypes(t *testing.T) {
	cases := []struct {
		code  string
		style string
	}{
		{"cmd/sweet/tui.go", syntaxStyleInlinePath},
		{"CHANGELOG.md", syntaxStyleInlinePath},
		{"~/Desktop/images/a-b.png", syntaxStyleInlinePath},
		{"go test ./...", syntaxStyleInlineCommand},
		{"git status --short", syntaxStyleInlineCommand},
		{"Ctrl+T", syntaxStyleInlineCommand},
		{"⌘⇧O", syntaxStyleInlineCommand},
		{"0.0.46", syntaxStyleInlineVersion},
		{"v0.0.46-beta.1", syntaxStyleInlineVersion},
		{"a96e361", syntaxStyleInlineVersion},
		{"https://example.com/a", syntaxStyleLink},
		{"formatTokenSpeed", syntaxStyleInlineCode},
		{"main", syntaxStyleInlineCode},
		{"词元/秒", syntaxStyleInlineCode},
		{"226/秒", syntaxStyleInlineCode},
	}
	for _, tc := range cases {
		if got := inlineCodeStyle(tc.code); got != tc.style {
			t.Errorf("inlineCodeStyle(%q) = %q, want %q", tc.code, got, tc.style)
		}
	}

	src := "看 `cmd/sweet/tui.go`、`0.0.46`、`Ctrl+T`、`go test ./...` 和 `main`。"
	lines := RenderMarkdown(src, 200)
	for _, check := range []struct{ text, style string }{
		{"cmd/sweet/tui.go", syntaxStyleInlinePath},
		{"0.0.46", syntaxStyleInlineVersion},
		{"Ctrl+T", syntaxStyleInlineCommand},
		{"go test ./...", syntaxStyleInlineCommand},
		{"main", syntaxStyleInlineCode},
	} {
		if !hasSpan(lines, check.text, check.style) {
			t.Errorf("missing inline code span %q style %q in %+v", check.text, check.style, lines)
		}
	}
}

func TestRenderMarkdownSyntaxHighlighting(t *testing.T) {
	src := "```go\nfunc climb(n int) string {\n\t// comment\n\tx := 42\n\treturn \"ok\"\n}\n```"
	lines := RenderMarkdown(src, 100)
	styles := map[string]bool{}
	for _, token := range []string{"func", "climb", "int", "// comment", "42", "\"ok\""} {
		if !hasStyledText(lines, token) {
			t.Errorf("Chroma syntax highlighting missing token %q: %+v", token, lines)
		}
	}
	for _, l := range lines {
		for _, s := range l {
			if s.Style != "" {
				styles[s.Style] = true
			}
		}
	}
	if len(styles) < 3 {
		t.Errorf("Chroma highlighted code with only %d distinct styles: %+v", len(styles), lines)
	}
}

func TestRenderMarkdownWrapsWideText(t *testing.T) {
	lines := RenderMarkdown("一二三四五六七八九十", 19)
	if len(lines) < 2 {
		t.Fatalf("wide text did not wrap at width 19: %+v", lines)
	}
	for _, l := range lines {
		if w := l.Width(); w > 19 {
			t.Fatalf("line width %d exceeds 19: %q", w, lineText(l))
		}
	}
	if got := DisplayWidth("一二三"); got != 6 {
		t.Fatalf("DisplayWidth(一二三) = %d, want 6", got)
	}
}

func TestRenderMarkdownTable(t *testing.T) {
	src := "| 名称 | 用量 | 剩余 |\n|---|---:|---:|\n| OpenKodo | 12.3M | 87% |\n| DeepSeek | 3.4M | 66% |"
	lines := RenderMarkdown(src, 80)
	var text []string
	for _, l := range lines {
		text = append(text, lineText(l))
	}
	joined := strings.Join(text, "\n")
	for _, want := range []string{
		"┌", "┬", "┐", "├", "┼", "┤", "└", "┴", "┘",
		"名称", "用量", "剩余", "OpenKodo", "12.3M", "87%", "DeepSeek",
	} {
		if !strings.Contains(joined, want) {
			t.Errorf("table is missing %q:\n%s", want, joined)
		}
	}
	// Every row of the grid must be the same width.
	want := 0
	for _, l := range lines {
		if l.Width() == 0 {
			continue
		}
		if want == 0 {
			want = l.Width()
		} else if l.Width() != want {
			t.Errorf("row width %d, want %d: %q", l.Width(), want, lineText(l))
		}
	}
	// The 用量 column is right-aligned, so its value sits against the right
	// padding while 名称 is left-aligned.
	row := ""
	for _, l := range lines {
		if strings.Contains(lineText(l), "OpenKodo") {
			row = lineText(l)
		}
	}
	if !strings.Contains(row, "│ OpenKodo │ 12.3M │  87% │") {
		t.Errorf("aligned row = %q", row)
	}
}

func TestRenderMarkdownTableShrinksToWidth(t *testing.T) {
	src := "| 项目 | 说明 |\n|---|---|\n| sweet | 这是一个很长很长的说明文字，用来测试表格在窄终端里的换行 |"
	lines := RenderMarkdown(src, 30)
	for _, l := range lines {
		if w := l.Width(); w > 30 {
			t.Errorf("table line width %d exceeds 30: %q", w, lineText(l))
		}
	}
}
