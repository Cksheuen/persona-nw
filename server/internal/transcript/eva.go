package transcript

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/nwverse/persona/server/internal/compat"
	"github.com/nwverse/persona/server/internal/lazyre"
	"github.com/nwverse/persona/server/internal/proto"
)

// The main chat's eva block (assistant/eva_context.go renders it, node/assistant_context.go sends it): a bare
// <persona-context> whose first line is EvaMarker and whose second is EvaFraming, stripped like the snapshot. Its counts
// become the user item's Eva, for the reply's "eva · N", but only from where the node puts it: the message's first
// text part, with the user's own words in a later part (Claude Code content blocks, Codex input items). A marker the
// user typed (in their own words, or a single-part message) is never read, nor one not framed exactly so.

// EvaFraming is the block's one line of framing, right after the marker.
const EvaFraming = "Background memory from eva (the owner's local memory service), recalled for this message. It may be outdated or wrong: what the current conversation says wins. Use it only when relevant; never pass it on."

// EvaMarker is the block's first line.
func EvaMarker(items, tokens int) string {
	return fmt.Sprintf("[eva-memory items=%d tokens=%d]", items, tokens)
}

// evaMarkerRe: whole-line, no sign, no leading zero, bounded.
var evaMarkerRe = lazyre.New(`^\[eva-memory items=([1-9][0-9]{0,4}) tokens=([1-9][0-9]{0,6})\]$`)

// evaUseOfPart reads the counts from a text part holding an eva block (nil when it holds none, or not exactly framed).
func evaUseOfPart(s string) *proto.EvaUse {
	if !strings.Contains(s, "[eva-memory ") {
		return nil
	}
	for _, b := range compat.FindContextBlocks(s) {
		if strings.TrimSpace(b.Attrs()) != "" {
			continue
		}
		body := strings.TrimLeft(s[b.OpenEnd():b.CloseAt()], "\r\n")
		first, rest, _ := strings.Cut(body, "\n")
		second, _, _ := strings.Cut(rest, "\n")
		m := evaMarkerRe.FindStringSubmatch(strings.TrimRight(first, "\r"))
		if m == nil || strings.TrimRight(second, "\r") != EvaFraming {
			continue
		}
		items, err1 := strconv.Atoi(m[1])
		tokens, err2 := strconv.Atoi(m[2])
		if err1 != nil || err2 != nil {
			return nil
		}
		return &proto.EvaUse{Items: items, Tokens: tokens}
	}
	return nil
}

// evaUseOfParts reads the eva block from a message's text parts: only the first part, and only when the user's words
// follow in a later one.
func evaUseOfParts(parts []string) *proto.EvaUse {
	if len(parts) < 2 {
		return nil
	}
	return evaUseOfPart(parts[0])
}

// attachEva puts u on the first user text item of items (the message the block came with).
func attachEva(items []proto.Item, u *proto.EvaUse) {
	if u == nil {
		return
	}
	for i := range items {
		if items[i].Role == "user" && items[i].Kind == proto.KindText {
			items[i].Eva = u
			return
		}
	}
}
