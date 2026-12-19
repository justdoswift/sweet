package sweet

import (
	"context"
	"testing"
	"time"
)

func TestPromptWithBehaviorKeepsPromptCommandAndBehavior(t *testing.T) {
	got := make(chan map[string]any, 2)
	p := newFakePi(t, func(p *fakePi, cmd map[string]any) {
		got <- cmd
		id, _ := cmd["id"].(string)
		p.write(map[string]any{
			"id": id, "type": "response", "command": "prompt", "success": true,
			"data": map[string]any{"disposition": "queued"},
		})
	})
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if _, err := p.c.PromptWithBehavior(ctx, "busy instruction", "steer"); err != nil {
		t.Fatal(err)
	}
	if _, err := p.c.Steer(ctx, "steer wrapper"); err != nil {
		t.Fatal(err)
	}
	for i, want := range []string{"busy instruction", "steer wrapper"} {
		cmd := <-got
		if cmd["type"] != "prompt" || cmd["streamingBehavior"] != "steer" || cmd["message"] != want {
			t.Fatalf("command %d = %#v, want prompt with streamingBehavior steer", i, cmd)
		}
	}
}
