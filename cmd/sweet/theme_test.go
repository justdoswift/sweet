package main

import (
	"strings"
	"testing"

	"github.com/justdoswift/sweet/sweet"
)

func TestResolveThemeStyleMapsGexiSemanticColors(t *testing.T) {
	tc := themeColors{
		accent:  truecolorSGR("#a9c7ad"),
		success: truecolorSGR("#99bd9b"),
		warning: truecolorSGR("#d3bb8b"),
		danger:  truecolorSGR("#d59090"),
	}
	const (
		accent  = "38;2;169;199;173"
		success = "38;2;153;189;155"
		warning = "38;2;211;187;139"
		danger  = "38;2;213;144;144"
	)
	for _, tcStyle := range []struct {
		in, want string
	}{
		{"1;4;36", "1;4;" + accent},
		{"1;36", "1;" + accent},
		{"36", accent},
		{"33", accent},
		{"1;33", "1;" + accent},
		{"4;34", "4;" + accent},
		{"2;34", "2;" + accent},
		{"32", success},
		{"1;32", "1;" + success},
		{"31", danger},
		{"@warning", warning},
		{"2", "2"},
		{"1", "1"},
	} {
		if got := resolveThemeStyle(tcStyle.in, tc); got != tcStyle.want {
			t.Errorf("resolveThemeStyle(%q) = %q, want %q", tcStyle.in, got, tcStyle.want)
		}
	}
}

func TestThemeANSIUsesGexiThemeFromEnvironment(t *testing.T) {
	t.Setenv("GEXI_THEME_ACCENT", "#a9c7ad")
	t.Setenv("GEXI_THEME_SUCCESS", "#99bd9b")
	t.Setenv("GEXI_THEME_WARNING", "#d3bb8b")
	t.Setenv("GEXI_THEME_DANGER", "#d59090")
	tc := loadThemeColors()
	line := sweet.Line{
		{Text: "hi", Style: "36"},
		{Text: "!", Style: "31"},
		{Text: "warn", Style: "@warning"},
	}
	got := themeANSI(line, tc)
	want := "[38;2;169;199;173mhi[0m" +
		"[38;2;213;144;144m![0m" +
		"[38;2;211;187;139mwarn[0m"
	if got != want {
		t.Fatalf("themeANSI = %q, want %q", got, want)
	}
}

func TestThemeANSIWithoutGexiKeepsTerminalPalette(t *testing.T) {
	t.Setenv("GEXI_THEME_ACCENT", "")
	t.Setenv("GEXI_THEME_SUCCESS", "")
	t.Setenv("GEXI_THEME_WARNING", "")
	t.Setenv("GEXI_THEME_DANGER", "")
	tc := loadThemeColors()
	for _, style := range []string{"1;36", "33", "1;33", "32", "31", "@warning"} {
		want := style
		if style == "@warning" {
			want = "33"
		}
		if got := resolveThemeStyle(style, tc); got != want {
			t.Errorf("resolveThemeStyle(%q) without Gexi = %q, want %q", style, got, want)
		}
	}
}

func TestFramePaintsWithInheritedGexiTheme(t *testing.T) {
	tc := themeColors{
		accent:  truecolorSGR("#a9c7ad"),
		success: truecolorSGR("#99bd9b"),
		warning: truecolorSGR("#d3bb8b"),
		danger:  truecolorSGR("#d59090"),
	}
	tui := &tui{
		width: 80, height: 20, model: "m", theme: tc,
		items: []item{{kind: itemUser, text: "hello"}},
	}
	frame := tui.frame()
	if !strings.Contains(frame, "[38;2;169;199;173m│ ") {
		t.Fatalf("user message accent did not use Gexi theme accent: %q", frame)
	}
	if strings.Contains(frame, "[36m") {
		t.Fatalf("fixed ANSI cyan leaked despite inherited theme: %q", frame)
	}
}
