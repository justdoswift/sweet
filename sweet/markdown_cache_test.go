package sweet

import (
	"testing"
)

func markdownCacheCases() []string {
	return []string{
		"",
		"一个段落。",
		"# 标题\n\n第一段。\n\n第二段。",
		"## 标题\n\n用 `code` 和 [inline](https://example.com)。\n\n- one\n- two\n\n| Head |\n|---|\n| cell |\n\n```go\nfmt.Println(1)\n```\n\n> quoted text\n\n---\n\n最后一项",
		"1. first\n2. second\n\n- nested\n  - deep\n\n普通段落",
		"```text\n第一行\n\n第二行\n```\n\n段落。",
		"Setext\n======\n\n之后一段",
		"段落里有 [ref][example]。\n\n[example]: https://example.com",
	}
}

func assertMarkdownCacheEqualsFull(t *testing.T, src string, width int) {
	t.Helper()
	var cache MarkdownCache
	full := RenderMarkdown(src, width)
	got := cache.Render(src, width)
	if !sameMarkdownLines(got, full) {
		t.Fatalf("cache final render differs for %q:\n got=%#v\nwant=%#v", src, got, full)
	}
}

func TestMarkdownCacheMatchesFullRenderWhileStreaming(t *testing.T) {
	for _, src := range markdownCacheCases() {
		for _, width := range []int{80, 40, 120} {
			assertMarkdownCacheEqualsFull(t, src, width)
		}
	}
}

func TestMarkdownCacheGrowingStreamMatchesFullRender(t *testing.T) {
	src := "## 标题\n\n第一段，包含 **加粗** 和 `code`。\n\n- 第一项\n- 第二项\n\n第二段继续输出。\n\n```go\nfmt.Println(\"完成\")\n```\n\n结束"
	runes := []rune(src)
	var cache MarkdownCache
	for n := 0; n <= len(runes); n++ {
		part := string(runes[:n])
		want := RenderMarkdown(part, 72)
		got := cache.Render(part, 72)
		if !sameMarkdownLines(got, want) {
			t.Fatalf("cache render differs at rune %d:\n got=%#v\nwant=%#v", n, got, want)
		}
	}
}

func TestMarkdownCacheStreamingTableAfterParagraph(t *testing.T) {
	for _, src := range []string{
		"**发布结果（均 SUCCESS）**\n| 环境 | 服务 |\n|---|---|---|\n| 开发 | api |\n\n说明：完成。",
		"**发布结果（均 SUCCESS）**\n\n| 环境 | 服务 |\n|---|---|---|\n| 开发 | api |\n\n说明：完成。",
	} {
		runes := []rune(src)
		var cache MarkdownCache
		for n := 0; n <= len(runes); n++ {
			part := string(runes[:n])
			want := RenderMarkdown(part, 60)
			got := cache.Render(part, 60)
			if !sameMarkdownLines(got, want) {
				t.Fatalf("cache render differs at rune %d of %q:\n got=%#v\nwant=%#v", n, src, got, want)
			}
		}
	}
}

func TestMarkdownCacheWidthChangeAndNonAppendReset(t *testing.T) {
	full := "## 标题\n\n第一段。\n\n第二段。"
	var cache MarkdownCache
	first := cache.Render(full, 80)
	if !sameMarkdownLines(first, RenderMarkdown(full, 80)) {
		t.Fatal("first render differs")
	}
	// A changed width resets the prefix cache.
	second := cache.Render(full, 60)
	if !sameMarkdownLines(second, RenderMarkdown(full, 60)) {
		t.Fatal("width change render differs")
	}
	// A shorter, unrelated source also falls back rather than reusing a stale prefix.
	short := "# 新标题"
	if !sameMarkdownLines(cache.Render(short, 60), RenderMarkdown(short, 60)) {
		t.Fatal("non-append render differs")
	}
}

func TestMarkdownCacheReferenceLinksFallBack(t *testing.T) {
	src := "段落里有 [ref][example]。\n\n[example]: https://example.com"
	if !hasMarkdownRefDefs(src) {
		t.Fatal("reference definition was not detected")
	}
	var cache MarkdownCache
	if !sameMarkdownLines(cache.Render(src, 80), RenderMarkdown(src, 80)) {
		t.Fatal("reference link render differs")
	}
}

func sameMarkdownLines(a, b []Line) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if len(a[i]) != len(b[i]) {
			return false
		}
		for j := range a[i] {
			if a[i][j] != b[i][j] {
				return false
			}
		}
	}
	return true
}
