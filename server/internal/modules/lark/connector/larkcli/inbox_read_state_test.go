package larkcli

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	adapter "github.com/nwverse/persona/server/internal/modules/lark/larkcli"
)

func readMsg(id, position, sender string, at time.Time, text string) adapter.Message {
	return adapter.Message{MessageID: id, MessagePosition: position, ChatID: "oc_example",
		ChatType: "p2p", CreateTime: at.UTC().Format(time.RFC3339),
		Sender:  adapter.Sender{ID: sender, Name: sender},
		Content: json.RawMessage(`"` + text + `"`)}
}

func TestOwnerReadByLastWord(t *testing.T) {
	const me = "ou_example_user"
	const peer = "ou_example_peer"
	t0 := time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC)

	cases := []struct {
		name     string
		messages []adapter.Message
		me       string
		want     bool
	}{
		{
			name: "newest is the owner's reply",
			messages: []adapter.Message{
				readMsg("om_req", "10", peer, t0, "Request"),
				readMsg("om_reply", "11", me, t0.Add(time.Minute), "Done"),
			},
			me:   me,
			want: true,
		},
		{
			name: "all incoming older than the owner's latest reply",
			messages: []adapter.Message{
				readMsg("om_old1", "8", peer, t0.Add(-2*time.Hour), "Old one"),
				readMsg("om_old2", "9", peer, t0.Add(-time.Hour), "Old two"),
				readMsg("om_reply", "10", me, t0, "Reply"),
			},
			me:   me,
			want: true,
		},
		{
			name: "newest is a non-owner follow-up",
			messages: []adapter.Message{
				readMsg("om_req", "10", peer, t0, "Request"),
				readMsg("om_reply", "11", me, t0.Add(time.Minute), "Reply"),
				readMsg("om_follow", "12", peer, t0.Add(2*time.Minute), "Still here"),
			},
			me:   me,
			want: false,
		},
		{
			name: "owner replied but a later incoming exists by time without positions",
			messages: []adapter.Message{
				readMsg("om_req", "", peer, t0, "Request"),
				readMsg("om_reply", "", me, t0.Add(time.Minute), "Reply"),
				readMsg("om_follow", "", peer, t0.Add(2*time.Minute), "Follow"),
			},
			me:   me,
			want: false,
		},
		{
			name: "unorderable equal-time messages fail closed unread",
			messages: []adapter.Message{
				readMsg("om_req", "", peer, t0, "Request"),
				readMsg("om_reply", "", me, t0, "Reply"),
			},
			me:   me,
			want: false,
		},
		{
			name: "ordering by time when positions are absent",
			messages: []adapter.Message{
				readMsg("om_req", "", peer, t0, "Request"),
				readMsg("om_reply", "", me, t0.Add(time.Minute), "Reply"),
			},
			me:   me,
			want: true,
		},
		{
			name: "newest visible message is a deleted incoming after the owner reply",
			messages: []adapter.Message{
				readMsg("om_req", "10", peer, t0, "Request"),
				readMsg("om_reply", "11", me, t0.Add(time.Minute), "Reply"),
				func() adapter.Message {
					m := readMsg("om_del", "12", peer, t0.Add(2*time.Minute), "Recalled")
					m.Deleted = true
					return m
				}(),
			},
			me:   me,
			want: true,
		},
		{name: "no messages", me: me, want: false},
		{name: "empty owner id", messages: []adapter.Message{readMsg("om_req", "10", peer, t0, "Request")}, me: "", want: false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := ownerReadByLastWord(tc.messages, tc.me); got != tc.want {
				t.Fatalf("ownerReadByLastWord = %v, want %v", got, tc.want)
			}
		})
	}
}

// Poll-level wiring: the inferred flag reaches the emitted InboxThing.
func TestInboxReadStateOnPolledThing(t *testing.T) {
	const me = "ou_example_user"
	const peer = "ou_example_peer"
	t0 := time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC)

	t.Run("owner last word marks read", func(t *testing.T) {
		request := readMsg("om_req", "10", peer, t0, "Request")
		reply := readMsg("om_reply", "11", me, t0.Add(time.Minute), "Done")
		c := followupConnector(t, []adapter.Message{reply, request}, []adapter.Message{reply, request})
		if _, err := c.Poll(context.Background()); err != nil {
			t.Fatal(err)
		}
		got := inboxThings(t, c)["larkcli:chat:oc_example"]
		if !got.Read {
			t.Fatalf("owner-last-word thing Read = false, want true: %+v", got)
		}
	})

	t.Run("incoming last word stays unread", func(t *testing.T) {
		request := readMsg("om_req", "10", peer, t0, "Request")
		reply := readMsg("om_reply", "11", me, t0.Add(time.Minute), "Done")
		follow := readMsg("om_follow", "12", peer, t0.Add(2*time.Minute), "Follow")
		c := followupConnector(t, []adapter.Message{follow, reply, request}, []adapter.Message{follow, reply, request})
		if _, err := c.Poll(context.Background()); err != nil {
			t.Fatal(err)
		}
		got := inboxThings(t, c)["larkcli:chat:oc_example"]
		if got.Read {
			t.Fatalf("incoming-last-word thing Read = true, want false: %+v", got)
		}
	})

	t.Run("ambiguous order stays unread", func(t *testing.T) {
		request := readMsg("om_req", "", peer, t0, "Request")
		reply := readMsg("om_reply", "", me, t0, "Reply")
		c := followupConnector(t, []adapter.Message{reply, request}, []adapter.Message{reply, request})
		if _, err := c.Poll(context.Background()); err != nil {
			t.Fatal(err)
		}
		got := inboxThings(t, c)["larkcli:chat:oc_example"]
		if got.Read {
			t.Fatalf("ambiguous-order thing Read = true, want false: %+v", got)
		}
	})
}

// Explicit bot handoffs are owner-initiated tracked requests and must not be
// inferred read even though the owner owns every message in the thread.
func TestInboxReadStateSkipsHandoff(t *testing.T) {
	const me = "ou_example_user"
	owner := readMsg("om_ask", "10", me, time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC), "Help me")
	c := followupConnector(t, []adapter.Message{owner}, []adapter.Message{owner})
	group := &inboxGroup{key: messageKey(owner), chatID: owner.ChatID,
		messages: []adapter.Message{owner}, latest: owner, handoff: true}
	got := c.thingForGroup(context.Background(), group, adapter.AuthStatus{OpenID: me})
	if got.Read {
		t.Fatalf("handoff thing Read = true, want false: %+v", got)
	}
	if got.Kind != "bot_handoff" {
		t.Fatalf("handoff kind = %q, want bot_handoff", got.Kind)
	}
}
