package sweet

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"
)

func TestClientCallLeafIDStreamsHugeTree(t *testing.T) {
	big := strings.Repeat("x", 2<<20)
	p := newFakePi(t, func(p *fakePi, cmd map[string]any) {
		if cmd["type"] != "get_tree" {
			return
		}
		id, _ := cmd["id"].(string)
		line := fmt.Sprintf("{\"id\":%q,\"type\":\"response\",\"command\":\"get_tree\",\"success\":true,\"data\":{\"tree\":[{\"text\":%q}],\"leafId\":\"leaf-123\"}}\n", id, big)
		if _, err := p.outW.Write([]byte(line)); err != nil {
			p.t.Fatal(err)
		}
	})
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	resp, err := p.c.CallLeafID(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !resp.Success {
		t.Fatalf("response not successful: %+v", resp)
	}
	var tree struct {
		LeafID *string `json:"leafId"`
	}
	if err := json.Unmarshal(resp.Data, &tree); err != nil {
		t.Fatal(err)
	}
	if tree.LeafID == nil || *tree.LeafID != "leaf-123" {
		t.Fatalf("leafId = %v, want leaf-123", tree.LeafID)
	}
	if len(resp.Data) > 200 {
		t.Fatalf("leaf-only response kept %d bytes of tree", len(resp.Data))
	}
}

func TestClientCallStillKeepsFullTree(t *testing.T) {
	big := strings.Repeat("x", 2<<20)
	p := newFakePi(t, func(p *fakePi, cmd map[string]any) {
		if cmd["type"] != "get_tree" {
			return
		}
		id, _ := cmd["id"].(string)
		line := fmt.Sprintf("{\"id\":%q,\"type\":\"response\",\"command\":\"get_tree\",\"success\":true,\"data\":{\"tree\":[{\"text\":%q}],\"leafId\":\"leaf-123\"}}\n", id, big)
		if _, err := p.outW.Write([]byte(line)); err != nil {
			p.t.Fatal(err)
		}
	})
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	resp, err := p.c.Call(ctx, map[string]any{"type": "get_tree"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(resp.Data), big) {
		t.Fatalf("full Call dropped the tree: data=%d bytes", len(resp.Data))
	}
}
