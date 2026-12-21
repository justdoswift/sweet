package sweet

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/alecthomas/chroma/v2"
	"github.com/alecthomas/chroma/v2/lexers"
	"github.com/alecthomas/chroma/v2/styles"
)

// Markdown-only semantic colors. Code-block token colors come from Chroma's
// One Dark style below; keeping these separate means changing a syntax theme
// never changes links or inline-code styling.
const (
	syntaxStyleInlineCode    = "38;2;209;154;102" // One Dark orange: plain code and identifiers
	syntaxStyleInlinePath    = "38;2;152;195;121" // One Dark green: files, paths and modules
	syntaxStyleInlineCommand = "38;2;86;182;194"  // One Dark cyan: shell commands and shortcuts
	syntaxStyleInlineVersion = "38;2;198;120;221" // One Dark purple: versions and commit hashes
	syntaxStyleLink          = "4;38;2;97;175;239"
	syntaxStyleLinkMuted     = "2;38;2;127;132;142"
)

var (
	inlineURLPattern      = regexp.MustCompile(`^(?:https?|ftp)://\S+$`)
	inlineVersionPattern  = regexp.MustCompile(`^v?\d+\.\d+(?:\.\d+)?(?:[-+][0-9A-Za-z.-]+)?$`)
	inlineFileExtPattern  = regexp.MustCompile(`(?i)\.(?:go|md|json|jsonl|ya?ml|toml|txt|sh|bash|zsh|py|js|mjs|cjs|ts|tsx|jsx|css|html|rs|java|kt|swift|rb|php|sql|xml|png|jpe?g|gif|svg|pdf|lock|log|ini|cfg|conf|env|mod|sum)$`)
	inlineHashPattern     = regexp.MustCompile(`^[0-9a-fA-F]{7,40}$`)
	inlineCommandPrefixes = []string{"go ", "git ", "gh ", "npm ", "pnpm ", "yarn ", "bun ", "node ", "python", "pip ", "make ", "cargo ", "docker ", "kubectl ", "brew ", "ls ", "cat ", "cd ", "cp ", "mv ", "rm ", "mkdir ", "grep ", "rg ", "sed ", "awk ", "curl ", "wget ", "ssh ", "scp ", "tar ", "zip ", "unzip ", "open ", "defaults ", "plutil ", "codesign ", "xcrun ", "spctl ", "hdiutil ", "mygo ", "sweet ", "pi ", "swift ", "xcodebuild ", "gofmt ", "sh ", "bash ", "zsh ", "env ", "sudo ", "chmod ", "kill ", "ps ", "lsof ", "df ", "du ", "scripts/"}
)

// inlineCodeStyle gives inline code a colour by what it names: paths and files
// green, shell commands and keyboard shortcuts cyan, versions and commit
// hashes purple, URLs link blue, and plain identifiers keep the original orange.
func inlineCodeStyle(code string) string {
	s := strings.TrimSpace(code)
	if s == "" {
		return syntaxStyleInlineCode
	}
	if inlineURLPattern.MatchString(s) {
		return syntaxStyleLink
	}
	if inlineVersionPattern.MatchString(s) || looksLikeCommitHash(s) {
		return syntaxStyleInlineVersion
	}
	if looksLikeShortcut(s) {
		return syntaxStyleInlineCommand
	}
	if looksLikeInlinePath(s) {
		return syntaxStyleInlinePath
	}
	if looksLikeInlineCommand(s) {
		return syntaxStyleInlineCommand
	}
	return syntaxStyleInlineCode
}

func looksLikeCommitHash(s string) bool {
	if !inlineHashPattern.MatchString(s) {
		return false
	}
	for _, r := range s {
		if r >= 'a' && r <= 'f' || r >= 'A' && r <= 'F' {
			return true
		}
	}
	return false
}

func looksLikeShortcut(s string) bool {
	if s == "" || strings.ContainsAny(s, " \t\n") {
		return false
	}
	for _, symbol := range []string{"⌘", "⌥", "⇧", "⌃"} {
		if strings.HasPrefix(s, symbol) {
			return true
		}
	}
	for _, mod := range []string{"Ctrl+", "Cmd+", "Command+", "Alt+", "Option+", "Shift+", "Meta+"} {
		if strings.HasPrefix(s, mod) {
			return true
		}
	}
	return false
}

func looksLikeInlinePath(s string) bool {
	if s == "" || strings.ContainsAny(s, "\n\t") {
		return false
	}
	if strings.Contains(s, "/") {
		if strings.HasPrefix(s, "/") || strings.HasPrefix(s, "./") || strings.HasPrefix(s, "../") || strings.HasPrefix(s, "~/") {
			// Slash-prefixed paths must still look like a path, not a bare
			// unit such as "/秒".
			trimmed := strings.TrimLeft(s, ".~/")
			return len(trimmed) > 0 && isASCIIPathRune(rune(trimmed[0]))
		}
		if !strings.ContainsAny(s, " \t") {
			asciiOnly := true
			for i, r := range s {
				if r > 127 {
					asciiOnly = false
					break
				}
				if r == '/' && (i == 0 || i == len(s)-1) {
					asciiOnly = false
					break
				}
			}
			if asciiOnly && strings.ContainsAny(s, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ") {
				return true
			}
		}
	}
	return inlineFileExtPattern.MatchString(s)
}

func isASCIIPathRune(r rune) bool {
	return r > 32 && r < 127
}

func looksLikeInlineCommand(s string) bool {
	if !strings.ContainsAny(s, " \t") {
		return false
	}
	for _, prefix := range inlineCommandPrefixes {
		if strings.HasPrefix(s, prefix) {
			return true
		}
	}
	return false
}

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
