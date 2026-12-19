package sweet

import (
	"fmt"
	"strings"

	"github.com/alecthomas/chroma/v2"
	"github.com/alecthomas/chroma/v2/lexers"
	"github.com/alecthomas/chroma/v2/styles"
)

// Markdown-only semantic colors. Code-block token colors come from Chroma's
// One Dark style below; keeping these separate means changing a syntax theme
// never changes links or inline-code styling.
const (
	syntaxStyleInlineCode = "38;2;209;154;102"
	syntaxStyleLink       = "4;38;2;97;175;239"
	syntaxStyleLinkMuted  = "2;38;2;127;132;142"
)

var sweetSyntaxStyle = styles.Get("onedark")

func chromaStyleSGR(entry chroma.StyleEntry) string {
	var parts []string
	if entry.Bold == chroma.Yes {
		parts = append(parts, "1")
	}
	if entry.Italic == chroma.Yes {
		parts = append(parts, "3")
	}
	if entry.Underline == chroma.Yes {
		parts = append(parts, "4")
	}
	if entry.Colour.IsSet() {
		parts = append(parts, fmt.Sprintf("38;2;%d;%d;%d", entry.Colour.Red(), entry.Colour.Green(), entry.Colour.Blue()))
	}
	return strings.Join(parts, ";")
}

func appendHighlightedSpan(out *[]Span, text, style string) {
	if text == "" {
		return
	}
	if n := len(*out); n > 0 && (*out)[n-1].Style == style {
		(*out)[n-1].Text += text
		return
	}
	*out = append(*out, Span{Text: text, Style: style})
}

// highlightCode uses Chroma's lexers and One Dark style for fenced code. A
// missing/unknown language falls back to the plain foreground, and a lexer
// error never prevents the Markdown block from rendering.
func highlightCode(code, lang string) []Span {
	language := strings.TrimSpace(strings.ToLower(lang))
	if language == "" || code == "" {
		return []Span{{Text: code}}
	}
	lexer := lexers.Get(language)
	if lexer == nil {
		return []Span{{Text: code}}
	}
	tokens, err := chroma.Tokenise(chroma.Coalesce(lexer), nil, code)
	if err != nil || len(tokens) == 0 {
		return []Span{{Text: code}}
	}
	var spans []Span
	for _, token := range tokens {
		if token.Value == "" {
			continue
		}
		style := chromaStyleSGR(sweetSyntaxStyle.Get(token.Type))
		appendHighlightedSpan(&spans, token.Value, style)
	}
	if len(spans) == 0 {
		return []Span{{Text: code}}
	}
	return spans
}
