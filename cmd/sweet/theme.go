package main

import (
	"encoding/json"
	"fmt"
	"os"
	"strconv"
	"strings"

	"github.com/justdoswift/sweet/sweet"
)

// themeColors holds the truecolor SGR fragments Gexi sends for the active
// theme. Empty fields mean Sweet is not running under a themed Gexi pane, so
// the terminal's own ANSI palette is kept.
type themeColors struct {
	accent  string
	success string
	warning string
	danger  string
}

func truecolorSGR(raw string) string {
	s := strings.TrimPrefix(strings.TrimSpace(raw), "#")
	if len(s) != 6 {
		return ""
	}
	v, err := strconv.ParseUint(s, 16, 32)
	if err != nil {
		return ""
	}
	r := (v >> 16) & 0xff
	g := (v >> 8) & 0xff
	b := v & 0xff
	return fmt.Sprintf("38;2;%d;%d;%d", r, g, b)
}

type themeFileSnapshot struct {
	Accent  string `json:"accent"`
	Success string `json:"success"`
	Warning string `json:"warning"`
	Danger  string `json:"danger"`
}

func themeColorsFromFile(path string) (themeColors, bool) {
	data, err := os.ReadFile(path)
	if err != nil {
		return themeColors{}, false
	}
	var snap themeFileSnapshot
	if json.Unmarshal(data, &snap) != nil {
		return themeColors{}, false
	}
	tc := themeColors{
		accent:  truecolorSGR(snap.Accent),
		success: truecolorSGR(snap.Success),
		warning: truecolorSGR(snap.Warning),
		danger:  truecolorSGR(snap.Danger),
	}
	if tc.accent == "" && tc.success == "" && tc.warning == "" && tc.danger == "" {
		return themeColors{}, false
	}
	return tc, true
}

func loadThemeColors() themeColors {
	tc := themeColors{
		accent:  truecolorSGR(os.Getenv("GEXI_THEME_ACCENT")),
		success: truecolorSGR(os.Getenv("GEXI_THEME_SUCCESS")),
		warning: truecolorSGR(os.Getenv("GEXI_THEME_WARNING")),
		danger:  truecolorSGR(os.Getenv("GEXI_THEME_DANGER")),
	}
	if path := strings.TrimSpace(os.Getenv("GEXI_THEME_FILE")); path != "" {
		if fresh, ok := themeColorsFromFile(path); ok {
			return fresh
		}
	}
	return tc
}

// refreshTheme reloads the live palette Gexi writes. It reports true only when
// the colors actually changed, so an idle TUI repaints only on theme switches.
func (t *tui) refreshTheme() bool {
	if t.themeFile == "" {
		return false
	}
	next, ok := themeColorsFromFile(t.themeFile)
	if !ok || next == t.theme {
		return false
	}
	t.theme = next
	return true
}

// resolveThemeStyle maps Sweet's fixed ANSI styles onto Gexi's semantic theme
// colors. Accent roles (36), links (34) and code (33) follow the theme accent,
// while @warning keeps the theme's warning color so context alerts stay
// distinct. Formatting parameters such as bold/underline are preserved.
func resolveThemeStyle(style string, tc themeColors) string {
	if style == "" {
		return ""
	}
	if style == "@warning" {
		if tc.warning != "" {
			return tc.warning
		}
		return "33"
	}
	if strings.HasPrefix(style, "38;2;") {
		return style
	}
	parts := strings.Split(style, ";")
	changed := false
	for i, p := range parts {
		var repl string
		switch p {
		case "36", "34", "33":
			repl = tc.accent
		case "32":
			repl = tc.success
		case "31":
			repl = tc.danger
		}
		if repl != "" {
			parts[i] = repl
			changed = true
		}
	}
	if !changed {
		return style
	}
	return strings.Join(parts, ";")
}

// themeANSI is sweet.Line.ANSI with Gexi theme colors applied first. It is the
// only place the TUI paints styled spans, so every accent follows the theme.
func themeANSI(l sweet.Line, tc themeColors) string {
	var b strings.Builder
	for _, s := range l {
		if s.Text == "" {
			continue
		}
		style := resolveThemeStyle(s.Style, tc)
		if style == "" {
			b.WriteString(s.Text)
		} else {
			b.WriteString("[" + style + "m" + s.Text + "[0m")
		}
	}
	return b.String()
}
