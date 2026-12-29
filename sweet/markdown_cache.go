package sweet

import (
	"strings"

	textm "github.com/yuin/goldmark/text"
)

// MarkdownCache renders an assistant reply while it is streaming. It keeps
// the rendered lines of completed top-level markdown blocks and re-renders
// only the growing tail block. Anything that could make an earlier block
// depend on later text (reference-style links) falls back to a full render.
type MarkdownCache struct {
	width       int
	prefixSrc   string
	prefixLines []Line
}

type markdownBlock struct {
	start int
	lines []Line
}

// Render produces the same lines as RenderMarkdown(src, width), reusing the
// cached prefix when src only grew at the end.
func (c *MarkdownCache) Render(src string, width int) []Line {
	if c == nil {
		return RenderMarkdown(src, width)
	}
	if width < 8 {
		width = 8
	}
	src = strings.ReplaceAll(src, "\r\n", "\n")
	if hasMarkdownRefDefs(src) {
		c.reset()
		return RenderMarkdown(src, width)
	}
	if c.width == width && c.prefixSrc != "" && strings.HasPrefix(src, c.prefixSrc) {
		suffix := src[len(c.prefixSrc):]
		blocks, ok := renderMarkdownBlocks(suffix, width)
		if ok {
			out := append([]Line(nil), c.prefixLines...)
			for i := range blocks {
				out = appendBlockLines(out, blocks[i].lines)
			}
			if len(blocks) > 1 {
				lastStart := blocks[len(blocks)-1].start
				c.prefixSrc += suffix[:lastStart]
				for i := 0; i < len(blocks)-1; i++ {
					c.prefixLines = appendBlockLines(c.prefixLines, blocks[i].lines)
				}
			}
			return out
		}
	}
	blocks, ok := renderMarkdownBlocks(src, width)
	if !ok {
		c.reset()
		return RenderMarkdown(src, width)
	}
	var out []Line
	for i := range blocks {
		out = appendBlockLines(out, blocks[i].lines)
	}
	c.width = width
	c.prefixSrc = ""
	c.prefixLines = nil
	if len(blocks) > 1 {
		lastStart := blocks[len(blocks)-1].start
		if lastStart > 0 {
			c.prefixSrc = src[:lastStart]
			for i := 0; i < len(blocks)-1; i++ {
				c.prefixLines = appendBlockLines(c.prefixLines, blocks[i].lines)
			}
		}
	}
	return out
}

func (c *MarkdownCache) reset() {
	c.width = 0
	c.prefixSrc = ""
	c.prefixLines = nil
}

func appendBlockLines(dst, lines []Line) []Line {
	if len(lines) == 0 {
		return dst
	}
	if len(dst) > 0 {
		dst = append(dst, Line{})
	}
	return append(dst, lines...)
}

// renderMarkdownBlocks parses src once and renders each top-level block with
// its own builder. Joining the trimmed blocks with one blank row matches the
// document renderer's blockGap.
func renderMarkdownBlocks(src string, width int) ([]markdownBlock, bool) {
	data := []byte(src)
	doc := markdownParser().Parser().Parse(textm.NewReader(data))
	var blocks []markdownBlock
	prevStart := -1
	for child := doc.FirstChild(); child != nil; child = child.NextSibling() {
		start := child.Pos()
		// A block's position must be its own start and strictly after the
		// previous block's. goldmark's GFM table inherits the position of
		// the paragraph before it, so a table after a paragraph reports the
		// paragraph's start: caching on that boundary would leave the
		// prefix stuck and append the paragraph again on every update.
		if start < 0 || start <= prevStart {
			return nil, false
		}
		prevStart = start
		sub := &mdBuilder{src: data, width: width}
		sub.block(child)
		lines := sub.lines
		for len(lines) > 0 && len(lines[len(lines)-1]) == 0 {
			lines = lines[:len(lines)-1]
		}
		if len(lines) == 0 {
			continue
		}
		blocks = append(blocks, markdownBlock{start: start, lines: lines})
	}
	return blocks, true
}

// hasMarkdownRefDefs reports whether src contains a reference link
// definition, which can change how earlier [links] render. It is deliberately
// conservative: a hit inside code only costs a full render.
func hasMarkdownRefDefs(src string) bool {
	for i := 0; i < len(src); {
		lineStart := i
		j := i
		for j < len(src) && src[j] != '\n' {
			j++
		}
		k := lineStart
		for k < j && k-lineStart < 3 && src[k] == ' ' {
			k++
		}
		if k < j && src[k] == '[' {
			if end := strings.Index(src[k:j], "]:"); end > 0 {
				label := src[k+1 : k+end]
				if strings.TrimSpace(label) != "" {
					return true
				}
			}
		}
		i = j + 1
	}
	return false
}
