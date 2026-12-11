package node

import (
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/compat"
)

// The hub's Knowledge block (assistant/kb_inject.go) must reach the node in its own bare <persona-context> block
// beside Eva, OUTSIDE the snapshot delta (review item 1). Appending the rows to the snapshot Text made later turns
// render them as gone sections ("这份快照里已经没有的段落（它们之前的内容作废）"). Two turns with different hits
// therefore show the new full titled block with no void lines; a turn with no hit renders no Knowledge block at all.
func TestTurnContextKnowledgeBlockTwoTurns(t *testing.T) {
	n := assistantNode(t)
	const id = "11111111-2222-3333-4444-555555555555"
	kb1 := "Knowledge (may be outdated)\n- Atlas Migration (projects/atlas): first-turn hit alpha marker. https://hub.example.com/kb/projects/atlas"
	kb2 := "Knowledge (may be outdated)\n- Pipeline Move (projects/pipeline-move): second-turn different hit beta marker. https://hub.example.com/kb/projects/pipeline-move"

	// Turn 1: full snapshot plus Eva and the first Knowledge block.
	block1, commit1 := n.turnContext(id, contextAnswer{Text: snapA, Eva: "eva-memory first turn", Knowledge: kb1})
	commit1()
	if !strings.Contains(block1, "实时快照（") {
		t.Fatalf("turn 1 lost the snapshot:\n%s", block1)
	}
	if !strings.Contains(block1, "<persona-context>\neva-memory first turn\n</persona-context>") {
		t.Fatalf("turn 1 missing its own Eva block:\n%s", block1)
	}
	if !strings.Contains(block1, "<persona-context>\n"+kb1+"\n</persona-context>") {
		t.Fatalf("turn 1 missing its own Knowledge block:\n%s", block1)
	}
	if ie, ik := strings.Index(block1, "eva-memory first turn"), strings.Index(block1, "Knowledge (may be outdated)"); ie < 0 || ik < 0 || ie > ik {
		t.Fatalf("Eva must precede Knowledge:\n%s", block1)
	}
	// Every bare block (snapshot, Eva, Knowledge) is a snapshot-style block a reader strips wholesale.
	if left := strings.TrimSpace(compat.StripSnapshotBlocks(block1 + "\n\nhello")); left != "hello" {
		t.Fatalf("Knowledge block not stripped like a snapshot block, left %q", left)
	}

	// Turn 2: the same snapshot, a different Knowledge body. The new block is whole and titled; the old hits are not
	// reported as gone sections.
	block2, commit2 := n.turnContext(id, contextAnswer{Text: snapA, Knowledge: kb2})
	commit2()
	if !strings.Contains(block2, "<persona-context>\n"+kb2+"\n</persona-context>") {
		t.Fatalf("turn 2 must show the full new titled Knowledge block:\n%s", block2)
	}
	for _, void := range []string{"作废", "已经没有的段落", "alpha marker", "projects/atlas"} {
		if strings.Contains(block2, void) {
			t.Fatalf("turn 2 must not carry the previous Knowledge row or a void line for %q:\n%s", void, block2)
		}
	}
	if strings.Contains(block2, "Knowledge (may be outdated)") && !strings.Contains(block2, "beta marker") {
		t.Fatalf("turn 2 title without its new rows:\n%s", block2)
	}

	// The delta baseline stores snapshot sections only: no Knowledge key or text may have entered ctxSent.
	n.mu.Lock()
	seen := n.ctxSent[id]
	n.mu.Unlock()
	if seen == nil {
		t.Fatal("turn 2 did not record the snapshot baseline")
	}
	for key, val := range seen {
		if strings.Contains(key, "Knowledge") || strings.Contains(val, "alpha marker") ||
			strings.Contains(val, "beta marker") || strings.Contains(val, "Knowledge (may be outdated)") {
			t.Fatalf("Knowledge leaked into the snapshot delta baseline key=%q value=%q", key, val)
		}
	}

	// Turn 3: no hits -> no Knowledge block and still no void lines.
	block3, commit3 := n.turnContext(id, contextAnswer{Text: snapA})
	commit3()
	if strings.Contains(block3, "Knowledge (may be outdated)") || strings.Contains(block3, "beta marker") {
		t.Fatalf("turn 3 with no Knowledge must render none:\n%s", block3)
	}
	if strings.Contains(block3, "作废") || strings.Contains(block3, "已经没有的段落") {
		t.Fatalf("turn 3 must not emit void lines:\n%s", block3)
	}
}
