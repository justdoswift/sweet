package main

import (
	"reflect"
	"testing"
)

// A launcher directory decides its default by what it ships: sweet ships
// sweet-go, sweet-pi ships pi (and pi-rust), sweet-pi-rust ships only pi-rust.
// None of them passes an environment variable, so the default has to try them
// in this order.
func TestPiRuntimeNamesDefaultOrder(t *testing.T) {
	names, fallback := piRuntimeNames("")
	if want := []string{"sweet-go", "pi", "pi-rust"}; !reflect.DeepEqual(names, want) {
		t.Fatalf("piRuntimeNames(\"\") = %v, want %v", names, want)
	}
	if fallback != "pi" {
		t.Fatalf("piRuntimeNames(\"\") fallback = %q, want pi", fallback)
	}
}

// An explicit selection resolves to exactly the runtime it names, so a
// miss never silently runs a different agent.
func TestPiRuntimeNamesExplicitSelection(t *testing.T) {
	cases := []struct{ selection, want string }{
		{"pi", "pi"},
		{"pi-rust", "pi-rust"},
		{"sweet-go", "sweet-go"},
		{"justgo", "sweet-go"},
		{"PI-RUST", "pi-rust"},
		{"fx", "fx"},
	}
	for _, tc := range cases {
		names, fallback := piRuntimeNames(tc.selection)
		if !reflect.DeepEqual(names, []string{tc.want}) || fallback != tc.want {
			t.Errorf("piRuntimeNames(%q) = %v / %q, want [%s] / %s", tc.selection, names, fallback, tc.want, tc.want)
		}
	}
}

// The name a launcher falls back to must be one it also looks for beside
// itself, so an install without a bundled runtime still starts.
func TestPiRuntimeNamesFallbackIsACandidate(t *testing.T) {
	for _, selection := range []string{"", "pi", "pi-rust", "sweet-go"} {
		names, fallback := piRuntimeNames(selection)
		found := false
		for _, name := range names {
			if name == fallback {
				found = true
			}
		}
		if !found {
			t.Errorf("piRuntimeNames(%q) falls back to %q, which is not in %v", selection, fallback, names)
		}
	}
}
