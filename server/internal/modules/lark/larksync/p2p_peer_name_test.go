package larksync

import (
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/larksyncwire"
)

func TestLastNonOwnerSenderName(t *testing.T) {
	at := func(min int) time.Time { return testNow.Add(time.Duration(min) * time.Minute) }
	cases := []struct {
		name   string
		msgs   []larksyncwire.Message
		owner  string
		want   string
	}{
		{
			name: "newest non-owner wins",
			owner: testOwner,
			msgs: []larksyncwire.Message{
				{ID: "om_1", SenderID: "ou_a", SenderName: "Old Name", At: at(0)},
				{ID: "om_2", SenderID: testOwner, SenderName: "Owner", Mine: true, At: at(1)},
				{ID: "om_3", SenderID: "ou_b", SenderName: "Latest Name", At: at(2)},
			},
			want: "Latest Name",
		},
		{
			name: "owner by id is excluded even without Mine",
			owner: testOwner,
			msgs: []larksyncwire.Message{
				{ID: "om_1", SenderID: testOwner, SenderName: "Owner", At: at(0)},
				{ID: "om_2", SenderID: "ou_b", SenderName: "Peer", At: at(1)},
			},
			want: "Peer",
		},
		{
			name: "empty sender names ignored",
			owner: testOwner,
			msgs: []larksyncwire.Message{
				{ID: "om_1", SenderID: "ou_a", SenderName: "", At: at(0)},
				{ID: "om_2", SenderID: "ou_b", SenderName: "Named", At: at(1)},
			},
			want: "Named",
		},
		{
			name:  "no non-owner name",
			owner: testOwner,
			msgs:  []larksyncwire.Message{{ID: "om_1", SenderID: testOwner, SenderName: "Owner", Mine: true, At: at(0)}},
			want:  "",
		},
		{name: "no messages", owner: testOwner, want: ""},
		{
			name: "equal timestamps keep the later slice entry",
			owner: testOwner,
			msgs: []larksyncwire.Message{
				{ID: "om_1", SenderID: "ou_a", SenderName: "First", At: testNow},
				{ID: "om_2", SenderID: "ou_b", SenderName: "Second", At: testNow},
			},
			want: "Second",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := lastNonOwnerSenderName(tc.msgs, tc.owner); got != tc.want {
				t.Fatalf("lastNonOwnerSenderName = %q, want %q", got, tc.want)
			}
		})
	}
}

// A stored p2p chat whose remembered name is empty is retried even when the round has no new
// messages: the chat-info call names it and the name is persisted. It is fetched at most once.
func TestP2PQuietStoredEmptyNameRetriesChatMetadataOnce(t *testing.T) {
	clk := &fakeClock{t: testNow}
	f := newFakeOpen(t, clk)
	s := newTestSyncer(t, clk)
	b := binding(f, "primary~a1", larksyncwire.TierFull)
	emptyDocs(f)
	emptySearch(f)
	f.data("/open-apis/im/v1/chats", map[string]any{"items": []any{}})
	f.handle("/open-apis/im/v1/messages", func(w http.ResponseWriter, _ *http.Request) {
		writeData(w, map[string]any{"items": []any{}}) // quiet chat: nothing new
	})
	f.data("/open-apis/im/v1/chats/oc_quiet", map[string]any{"chat_mode": "p2p", "name": "Quiet Peer"})

	cursors := map[string]string{
		"im:oc_quiet":    msgTime(testNow.Add(-time.Hour)),
		p2pChatsResource: `{"oc_quiet":""}`,
	}
	res, err := s.Run(t.Context(), b, staticToken("tok"), cursors, newMemIndex())
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Errors) != 0 {
		t.Fatalf("unexpected errors: %+v", res.Errors)
	}
	if n := f.count("/open-apis/im/v1/chats/oc_quiet"); n != 1 {
		t.Fatalf("quiet chat info calls = %d, want exactly 1", n)
	}
	var saved map[string]string
	if err := json.Unmarshal([]byte(res.Cursors[p2pChatsResource]), &saved); err != nil {
		t.Fatalf("p2p_chats cursor %q: %v", res.Cursors[p2pChatsResource], err)
	}
	if saved["oc_quiet"] != "Quiet Peer" {
		t.Fatalf("saved p2p name = %q, want Quiet Peer: %v", saved["oc_quiet"], saved)
	}
}

// For a quiet unknown DM, a missing contact scope while resolving the p2p target is surfaced as a
// visible sender_names scope error rather than swallowed by the skipped fetch.
func TestP2PQuietUnknownPeerMissingContactScopeIsVisible(t *testing.T) {
	clk := &fakeClock{t: testNow}
	f := newFakeOpen(t, clk)
	s := newTestSyncer(t, clk)
	b := binding(f, "primary~a1", larksyncwire.TierFull)
	emptyDocs(f)
	emptySearch(f)
	f.data("/open-apis/im/v1/chats", map[string]any{"items": []any{}})
	f.handle("/open-apis/im/v1/messages", func(w http.ResponseWriter, _ *http.Request) {
		writeData(w, map[string]any{"items": []any{}})
	})
	f.data("/open-apis/im/v1/chats/oc_quiet", map[string]any{
		"chat_mode": "p2p", "name": "", "p2p_target_id": "ou_peer", "p2p_target_type": "user",
	})
	f.handle("/open-apis/contact/v3/users/ou_peer", func(w http.ResponseWriter, _ *http.Request) {
		writeCode(w, http.StatusBadRequest, 99991672, "missing contact scope")
	})

	cursors := map[string]string{
		"im:oc_quiet":    msgTime(testNow.Add(-time.Hour)),
		p2pChatsResource: `{"oc_quiet":""}`,
	}
	res, err := s.Run(t.Context(), b, staticToken("tok"), cursors, newMemIndex())
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Errors) != 1 || res.Errors[0].Resource != "sender_names" || res.Errors[0].Kind != larksyncwire.ErrKindScope {
		t.Fatalf("errors = %+v, want one sender_names scope error", res.Errors)
	}
	if n := f.count("/open-apis/im/v1/chats/oc_quiet"); n != 1 {
		t.Fatalf("chat info calls = %d, want 1", n)
	}
}

// When chat metadata and contact lookup cannot name the peer but a message carried the sender's
// display name, the stored p2p chat is still named from that message.
func TestP2PMetadataFailureFallsBackToCarriedSenderName(t *testing.T) {
	clk := &fakeClock{t: testNow}
	f := newFakeOpen(t, clk)
	s := newTestSyncer(t, clk)
	b := binding(f, "primary~a1", larksyncwire.TierFull)
	emptyDocs(f)
	emptySearch(f)
	f.data("/open-apis/im/v1/chats", map[string]any{"items": []any{}})
	f.handle("/open-apis/im/v1/messages", func(w http.ResponseWriter, _ *http.Request) {
		content, _ := json.Marshal(map[string]string{"text": "hello"})
		writeData(w, map[string]any{"items": []any{map[string]any{
			"message_id": "om_peer_1", "chat_id": "oc_named", "msg_type": "text",
			"create_time": msgTime(testNow.Add(-5 * time.Minute)),
			"sender":      map[string]any{"id": "ou_peer", "sender_type": "user", "name": "Carried Peer"},
			"body":        map[string]string{"content": string(content)},
		}}})
	})
	// Chat info gives no name and no target; contact cannot see the external user.
	f.data("/open-apis/im/v1/chats/oc_named", map[string]any{"chat_mode": "p2p", "name": ""})
	f.handle("/open-apis/contact/v3/users/ou_peer", func(w http.ResponseWriter, _ *http.Request) {
		writeCode(w, http.StatusBadRequest, 41001, "external user not visible")
	})

	cursors := map[string]string{p2pChatsResource: `{"oc_named":""}`}
	res, err := s.Run(t.Context(), b, staticToken("tok"), cursors, newMemIndex())
	if err != nil {
		t.Fatal(err)
	}
	var saved map[string]string
	if err := json.Unmarshal([]byte(res.Cursors[p2pChatsResource]), &saved); err != nil {
		t.Fatalf("p2p_chats cursor %q: %v", res.Cursors[p2pChatsResource], err)
	}
	if saved["oc_named"] != "Carried Peer" {
		t.Fatalf("saved p2p name = %q, want Carried Peer: %v", saved["oc_named"], saved)
	}
}
