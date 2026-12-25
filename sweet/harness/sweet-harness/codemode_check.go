package sweetharness

import (
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"
	"unicode"

	"github.com/evanw/esbuild/pkg/api"
)

type syntaxProblem struct {
	line     int
	column   int
	message  string
	lineText string
}

var codemodeLineSplit = regexp.MustCompile("\r?\n")

func clampSyntaxProblem(code string, line, column int, message string) syntaxProblem {
	lines := codemodeLineSplit.Split(code, -1)
	if line < 1 {
		line = 1
	}
	if line > len(lines) {
		line = len(lines)
	}
	if column < 1 {
		column = 1
	}
	text := ""
	if line-1 < len(lines) {
		text = lines[line-1]
	}
	text = strings.TrimRightFunc(text, unicode.IsSpace)
	return syntaxProblem{line: line, column: column, message: message, lineText: text}
}

// checkCodemodeSyntax parses a codemode script as the body of an async
// function (top-level await and return allowed), matching Pi's AsyncFunction
// preflight. esbuild is a pure-Go parser, so no Node runtime is needed.
func checkCodemodeSyntax(code string) *syntaxProblem {
	wrapped := "(async () => {\n" + code + "\n})"
	res := api.Transform(wrapped, api.TransformOptions{
		Loader:   api.LoaderJS,
		LogLevel: api.LogLevelSilent,
	})
	if len(res.Errors) == 0 {
		return nil
	}
	e := res.Errors[0]
	line := int(e.Location.Line) - 1
	if line < 1 {
		line = 1
	}
	column := int(e.Location.Column) + 1
	p := clampSyntaxProblem(code, line, column, e.Text)
	return &p
}

var backtickLikelyRe = regexp.MustCompile("(?i)unexpected end of string|unexpected end|unterminated|unexpected token|Unexpected number|Unexpected identifier|Unexpected string|expecting ';'|invalid increment")

func templateBacktickLikely(p syntaxProblem, code string) bool {
	if !strings.Contains(code, "\x60") {
		return false
	}
	return backtickLikelyRe.MatchString(p.message)
}

func formatSyntaxProblem(p syntaxProblem, code string) string {
	out := fmt.Sprintf("Codemode script syntax error at line %d, column %d: %s\nSource: %s\nNo commands or tools were run. Fix that line and retry. For embedded Markdown/Python text containing backticks or template interpolation, escape them or use tools.edit/tools.write.", p.line, p.column, p.message, p.lineText)
	if templateBacktickLikely(p, code) {
		out += "\nLikely cause: an unescaped template-string backtick (\x60) inside embedded Markdown/Python/code. Escape literal backticks as \\\x60 and interpolation as \\\x24{, or pass the content through tools.write/tools.edit without a template literal."
	}
	return out
}

func unescapedBacktickPositions(code string) []int {
	var positions []int
	for i := 0; i < len(code); i++ {
		if code[i] != '\x60' {
			continue
		}
		slashes := 0
		for j := i - 1; j >= 0 && code[j] == '\\'; j-- {
			slashes++
		}
		if slashes%2 == 0 {
			positions = append(positions, i)
		}
	}
	return positions
}

func escapeTemplateInterpolationMarkers(text string) string {
	var b strings.Builder
	for i := 0; i < len(text); i++ {
		ch := text[i]
		if ch == '$' && i+1 < len(text) && text[i+1] == '{' {
			slashes := 0
			for j := i - 1; j >= 0 && text[j] == '\\'; j-- {
				slashes++
			}
			if slashes%2 == 0 {
				b.WriteString("\\$")
				continue
			}
		}
		b.WriteByte(ch)
	}
	return b.String()
}

func tryRepairTemplateLiteral(code string, escapeInterpolations bool) (string, bool) {
	positions := unescapedBacktickPositions(code)
	minGap := 2
	if escapeInterpolations {
		minGap = 1
	}
	if len(positions) < minGap+1 || len(positions) > 96 {
		return "", false
	}
	attempts := 0
	for a := 0; a < len(positions)-minGap; a++ {
		for bIdx := len(positions) - 1; bIdx >= a+minGap; bIdx-- {
			attempts++
			if attempts > 2000 {
				return "", false
			}
			start := positions[a]
			end := positions[bIdx]
			var body strings.Builder
			last := start + 1
			for k := a + 1; k < bIdx; k++ {
				body.WriteString(code[last:positions[k]])
				body.WriteString("\\\x60")
				last = positions[k] + 1
			}
			body.WriteString(code[last:end])
			bodyText := body.String()
			if escapeInterpolations {
				bodyText = escapeTemplateInterpolationMarkers(bodyText)
			}
			out := code[:start+1] + bodyText + code[end:]
			if checkCodemodeSyntax(out) == nil {
				return out, true
			}
		}
	}
	return "", false
}

func tryRepairTemplateBackticks(code string) (string, bool) {
	if out, ok := tryRepairTemplateLiteral(code, false); ok {
		return out, true
	}
	return tryRepairTemplateLiteral(code, true)
}

var codemodeRuntimeGlobals = map[string]bool{}

func init() {
	for _, n := range strings.Fields("tools text image store load globalThis global process console Buffer require module exports __dirname __filename Math JSON Date Object Array String Number Boolean Symbol BigInt Promise Map Set WeakMap WeakSet WeakRef RegExp Error TypeError ReferenceError SyntaxError RangeError URIError AggregateError ArrayBuffer SharedArrayBuffer DataView Int8Array Uint8Array Uint8ClampedArray Int16Array Uint16Array Int32Array Uint32Array Float32Array Float64Array BigInt64Array BigUint64Array Intl Reflect Proxy Function URL URLSearchParams TextEncoder TextDecoder AbortController AbortSignal parseInt parseFloat isNaN isFinite NaN Infinity undefined encodeURIComponent decodeURIComponent encodeURI decodeURI eval atob btoa structuredClone crypto fetch setTimeout setInterval clearTimeout clearInterval arguments this super await") {
		codemodeRuntimeGlobals[n] = true
	}
}

func hasCodeWord(text, word string) bool {
	isWord := func(c byte) bool {
		return c == '_' || c == '$' || (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9')
	}
	from := 0
	for from <= len(text) {
		at := strings.Index(text[from:], word)
		if at < 0 {
			return false
		}
		at += from
		var before, after byte
		if at > 0 {
			before = text[at-1]
		}
		if at+len(word) < len(text) {
			after = text[at+len(word)]
		}
		if !isWord(before) && !isWord(after) {
			return true
		}
		from = at + 1
	}
	return false
}

var identRe = regexp.MustCompile("^[A-Za-z_$\x24][A-Za-z0-9_$]*$")

type interpolationOccurrence struct {
	start, end int
	ident      string
}

func repairLiteralTemplateInterpolations(code string) (string, bool) {
	if !strings.Contains(code, "\x24{") || !strings.Contains(code, "\x60") {
		return "", false
	}
	n := len(code)
	skeleton := make([]byte, n)
	for i := 0; i < n; i++ {
		if code[i] == '\n' || code[i] == '\r' {
			skeleton[i] = code[i]
		} else {
			skeleton[i] = ' '
		}
	}
	var occurrences []interpolationOccurrence
	blankRange := func(from, to int) {
		if to > n {
			to = n
		}
		for k := from; k < to; k++ {
			if code[k] != '\n' && code[k] != '\r' {
				skeleton[k] = ' '
			}
		}
	}
	skipQuoted := func(start int, quote byte) int {
		j := start + 1
		for j < n {
			if code[j] == '\\' {
				j += 2
				continue
			}
			if code[j] == quote {
				return j + 1
			}
			j++
		}
		return n
	}
	skipComment := func(start int) int {
		if start+1 < n && code[start+1] == '/' {
			j := start + 2
			for j < n && code[j] != '\n' {
				j++
			}
			return j
		}
		if end := strings.Index(code[start+2:], "*/"); end >= 0 {
			return start + 2 + end + 2
		}
		return n
	}
	var scanTemplate func(start int) int
	scanTemplate = func(start int) int {
		j := start + 1
		for j < n {
			ch := code[j]
			if ch == '\\' {
				j += 2
				continue
			}
			if ch == '\x60' {
				return j + 1
			}
			if ch == '$' && j+1 < n && code[j+1] == '{' {
				depth := 1
				k := j + 2
				for k < n && depth > 0 {
					c := code[k]
					if c == '\\' {
						k += 2
						continue
					}
					if c == '\'' || c == '"' {
						k = skipQuoted(k, c)
						continue
					}
					if c == '\x60' {
						k = scanTemplate(k)
						continue
					}
					if c == '/' && k+1 < n && (code[k+1] == '/' || code[k+1] == '*') {
						k = skipComment(k)
						continue
					}
					if c == '{' {
						depth++
					} else if c == '}' {
						depth--
						if depth == 0 {
							k++
							break
						}
					}
					k++
				}
				if depth == 0 && k-1 >= j+2 && k-1 <= n {
					raw := strings.TrimSpace(code[j+2 : k-1])
					if identRe.MatchString(raw) {
						occurrences = append(occurrences, interpolationOccurrence{start: j, end: k, ident: raw})
					}
				}
				j = k
				continue
			}
			j++
		}
		return n
	}
	i := 0
	for i < n {
		ch := code[i]
		var next byte
		if i+1 < n {
			next = code[i+1]
		}
		if ch == '/' && (next == '/' || next == '*') {
			end := skipComment(i)
			blankRange(i, end)
			i = end
			continue
		}
		if ch == '\'' || ch == '"' {
			end := skipQuoted(i, ch)
			blankRange(i, end)
			i = end
			continue
		}
		if ch == '\x60' {
			end := scanTemplate(i)
			blankRange(i, end)
			i = end
			continue
		}
		skeleton[i] = ch
		i++
	}
	if len(occurrences) == 0 {
		return "", false
	}
	skeletonText := string(skeleton)
	var out strings.Builder
	last := 0
	changed := false
	for _, occ := range occurrences {
		if codemodeRuntimeGlobals[occ.ident] {
			continue
		}
		if hasCodeWord(skeletonText, occ.ident) {
			continue
		}
		out.WriteString(code[last:occ.start])
		out.WriteString("\\$")
		out.WriteString(code[occ.start+1 : occ.end])
		last = occ.end
		changed = true
	}
	if !changed {
		return "", false
	}
	out.WriteString(code[last:])
	return out.String(), true
}

func codemodeInnerTimeoutSeconds(outerTimeoutMs float64) int {
	reserve := math.Min(30000, math.Floor(outerTimeoutMs*0.2))
	return int(math.Max(1, math.Floor((outerTimeoutMs-reserve)/1000)))
}

func wrapCodemodeRuntime(code string, outerTimeoutMs float64) string {
	capSeconds := codemodeInnerTimeoutSeconds(outerTimeoutMs)
	header := ""
	body := code
	nl := strings.Index(code, "\n")
	first := code
	if nl >= 0 {
		first = code[:nl]
	}
	if strings.HasPrefix(strings.TrimLeft(first, " \t"), "// @options:") {
		header = first + "\n"
		if nl >= 0 {
			body = code[nl+1:]
		} else {
			body = ""
		}
	}
	prefix := strings.ReplaceAll(codemodeWrapPrefix, "__SWEET_CAP__", strconv.Itoa(capSeconds))
	return header + prefix + body + codemodeWrapSuffix
}
