package fleetinventory

import (
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/proto"
)

// DecorateTodoLinks applies the fleet report's agent-session todo ownership and quiet mark to one machine's rows.
// It lives here rather than in the convwork adapter because its map keys are fleet session pairs, not domain output.
func DecorateTodoLinks(machine string, sessions []proto.Session, links, completed map[[2]string]assistantwire.TodoLink,
	quiet map[[2]string]bool) {
	for i := range sessions {
		key := [2]string{machine, sessions[i].SessionID}
		sessions[i].Todo = nil
		sessions[i].SetCompletedTodo(nil)
		if l, ok := links[key]; ok {
			sessions[i].Todo = &proto.TodoRef{ID: l.TodoID, Title: l.Title}
		} else if l, ok := completed[key]; ok {
			sessions[i].SetCompletedTodo(&proto.TodoRef{ID: l.TodoID, Title: l.Title, Cancelled: l.Cancelled})
		}
		sessions[i].Quiet = quiet[key]
	}
}
