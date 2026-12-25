package sweet

import (
	"strings"
	"testing"
)

func TestClientMalformedLineAndStderrTail(t *testing.T) {
	p := newFakePi(t, func(p *fakePi, cmd map[string]any) {})
	if _, err := p.outW.Write([]byte("not json\n")); err != nil {
		t.Fatal(err)
	}
	ev := nextEvent(t, p.c)
	if ev.Type != "parse_error" {
		t.Fatalf("malformed line event = %+v, want parse_error", ev)
	}
	var buf limitedBuffer
	if _, err := buf.Write([]byte(strings.Repeat("a", 5000) + "tail-error")); err != nil {
		t.Fatal(err)
	}
	p.c.stderr = &buf
	if got := p.c.StderrText(); !strings.HasSuffix(got, "tail-error") || len(got) > 4096 {
		t.Fatalf("stderr tail = %q (len %d)", got, len(got))
	}
}
