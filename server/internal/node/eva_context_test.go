package node

import (
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/compat"
)

// The hub's eva block (assistant/eva_context.go) goes after the snapshot in a bare <persona-context> of its own, every
// message it comes with, outside the snapshot's delta: the snapshot's next message is unchanged by it, and a reader
// strips it like the snapshot.
func TestTurnContextEvaBlock(t *testing.T) {
	n := assistantNode(t)
	const id = "11111111-2222-3333-4444-555555555555"
	eva := "[eva-memory items=1 tokens=40]\nBackground memory from eva.\n- [as of 2026-11-20 · memory:a] a fact"
	block, commit := n.turnContext(id, contextAnswer{Text: snapA, Eva: eva})
	commit()
	if !strings.Contains(block, "实时快照（") || !strings.HasSuffix(block, "<persona-context>\n"+eva+"\n</persona-context>") {
		t.Fatalf("block:\n%s", block)
	}
	if left := strings.TrimSpace(compat.StripSnapshotBlocks(block + "\n\nhello")); left != "hello" {
		t.Fatalf("not stripped as a snapshot: %q", left)
	}
	// the next message: the same snapshot is not told again, the eva block is told only when the hub sent one
	if again, _ := n.turnContext(id, contextAnswer{Text: snapA}); strings.Contains(again, "eva-memory") {
		t.Fatalf("eva block repeated without the hub:\n%s", again)
	}
	if only, _ := n.turnContext(id, contextAnswer{Text: snapA, Eva: eva}); !strings.Contains(only, "<persona-context>\n[eva-memory") {
		t.Fatalf("eva block missing:\n%s", only)
	}
}
