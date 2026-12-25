package main

import "testing"

// Sweet reports which runtime it is so Gexi keeps sweet-pig and sweet-go
// panes on their own launchers instead of treating them as plain sweet.
func TestSweetAgentName(t *testing.T) {
	cases := []struct {
		name string
		args []string
		want string
	}{
		{"plain sweet", []string{"sweet"}, "sweet"},
		{"pig-sweet runtime", []string{"sweet", "--pi", "/Users/me/.local/share/sweet-pig/bin/pig-sweet", "--no-harness"}, "sweet-pig"},
		{"pig-sweet equals form", []string{"sweet", "--pi=/Users/me/.local/share/sweet-pig/bin/pig-sweet"}, "sweet-pig"},
		{"sweet-pig directory", []string{"sweet", "--pi", "/opt/runtimes/sweet-pig/bin/pi"}, "sweet-pig"},
		{"sweet-go runtime", []string{"sweet", "--pi", "/Users/me/.local/share/sweet-go/bin/sweet-go", "--no-harness"}, "sweet-go"},
		{"sweet-bolt runtime", []string{"sweet", "--pi", "/Users/me/.local/share/sweet-bolt/pi-bolt/pi"}, "sweet-bolt"},
		{"pi runtime", []string{"sweet", "--pi", "/Users/me/.pi/agent/bin/pi"}, "sweet"},
		{"no flag", []string{"sweet", "--continue"}, "sweet"},
		{"flag without value", []string{"sweet", "--pi"}, "sweet"},
	}
	for _, c := range cases {
		if got := sweetAgentNameForArgs(c.args); got != c.want {
			t.Errorf("%s: sweetAgentNameForArgs(%v) = %q, want %q", c.name, c.args, got, c.want)
		}
	}
}
