//go:build !assistant_shard || assistant_inbox

package assistant

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/connector"
)

// A Feishu/Lark p2p thread the connector groups as one chat. Its move identity is the newest peer message id; the
// thing's Read is inferred from who has the last word (ownerReadByLastWord), and a reply in Feishu also sets Done.
func larkDMThing(last string, at time.Time, read bool) connector.InboxThing {
	th := thing(last, at)
	th.Thread = "larkcli:chat:oc_dm_read_state"
	th.Read = read
	return th
}

// expectCurrent is the versioned expectation the web sends when it opened the item's current move.
func expectCurrent(it *InboxItem) inboxReadExpect {
	return inboxReadExpect{Version: inboxVersion(it), UpdatedAt: it.UpdatedAt.Format(time.RFC3339Nano)}
}

// Opening an item in Persona records the move in OpenedOf (listed as seen); it must NOT set the source-evidence Read
// flag. A connector round for the same move — larkx repeats the peer's last word with no read receipt, or a later
// source read receipt — preserves the Persona marker. Only a newer move clears it and brings the dot back.
func TestConnectorPersonaOpenMarkerSurvivesSameMoveSync(t *testing.T) {
	h := newInboxHub(t)
	ctx := context.Background()
	if err := h.Service.inboxReady(ctx); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	peerAt := now.Add(-2 * time.Minute)
	peer := larkDMThing("om_peer_1", peerAt, false)

	h.Service.inbox.mu.Lock()
	h.Service.inbox.applyConnector("larkcli", "Lark", []connector.InboxThing{peer}, now)
	it := openItems(h)[0]
	id := it.ID
	expect := expectCurrent(it)
	h.Service.inbox.mu.Unlock()
	if it.Read {
		t.Fatal("a fresh peer DM must start unread")
	}

	out, err := h.Service.setInboxRead(ctx, id, expect)
	if err != nil {
		t.Fatalf("setInboxRead: %v", err)
	}
	if out.Read {
		t.Fatal("opening in Persona must not set the source Read flag")
	}
	if !out.Seen {
		t.Fatal("the read response did not carry seen=true for the current move")
	}

	h.Service.inbox.mu.Lock()
	if it.OpenedOf != "om_peer_1" {
		t.Fatalf("OpenedOf = %q, want om_peer_1", it.OpenedOf)
	}
	// The next poll repeats the same peer move with Read=false (larkx has no read receipt): the marker stands.
	h.Service.inbox.applyConnector("larkcli", "Lark", []connector.InboxThing{peer}, now)
	if it.OpenedOf != "om_peer_1" || !it.listed().Seen {
		t.Fatal("a same-move sync without a read receipt lost the Persona opened marker")
	}
	// A source read receipt for the same move sets Read (source evidence) but must not touch the Persona marker.
	readPeer := peer
	readPeer.Read = true
	h.Service.inbox.applyConnector("larkcli", "Lark", []connector.InboxThing{readPeer}, now)
	if !it.Read {
		t.Fatal("a same-move source read receipt must still set Read")
	}
	if it.OpenedOf != "om_peer_1" || !it.listed().Seen {
		t.Fatal("the source read receipt cleared the Persona opened marker")
	}

	// A new incoming peer message is a new move: both flags reset before capture and the dot returns.
	fresh := larkDMThing("om_peer_2", now, false)
	h.Service.inbox.applyConnector("larkcli", "Lark", []connector.InboxThing{fresh}, now)
	if it.Read {
		t.Fatal("a new peer move after the open must be unread in source evidence")
	}
	if it.OpenedOf != "" || it.listed().Seen {
		t.Fatal("a new peer move must clear the Persona opened marker")
	}
	h.Service.inbox.mu.Unlock()

	// Opening the new move records it again; the repeated same-move poll keeps it seen.
	if _, err := h.Service.setInboxRead(ctx, id, inboxReadExpect{Version: inboxVersion(it)}); err != nil {
		t.Fatalf("setInboxRead on the new move: %v", err)
	}
	h.Service.inbox.mu.Lock()
	h.Service.inbox.applyConnector("larkcli", "Lark", []connector.InboxThing{fresh}, now)
	seen := it.listed().Seen
	opened := it.OpenedOf
	h.Service.inbox.mu.Unlock()
	if opened != "om_peer_2" || !seen {
		t.Fatalf("the second Persona open did not survive the repeated new-move sync: opened=%q seen=%v", opened, seen)
	}
}

// The owner's own message as the newest in the thread is read evidence. This holds for items synced before the
// inference existed (the stored item already carries the same move, Read=false), including when the re-presented thing's
// timestamp compares older than the stored one: the move identity is the proof.
func TestConnectorReadMergeOwnLatestMarksOldItemRead(t *testing.T) {
	for _, staleTime := range []bool{false, true} {
		t.Run(map[bool]string{false: "equal-time", true: "older-time"}[staleTime], func(t *testing.T) {
			h := newInboxHub(t)
			now := time.Now()
			// Synced before ownerReadByLastWord shipped: the item has the move but no read inference.
			old := larkDMThing("om_owner_1", now.Add(-time.Minute), false)
			h.Service.inbox.mu.Lock()
			h.Service.inbox.applyConnector("larkcli", "Lark", []connector.InboxThing{old}, now)
			it := openItems(h)[0]
			if staleTime {
				// A stored UpdatedAt ahead of the re-presented thing's At (clock skew / rewritten time).
				it.UpdatedAt = now
			}
			h.Service.inbox.mu.Unlock()
			if it.Read {
				t.Fatal("setup: the old item should start unread")
			}

			inferred := old
			inferred.Read = true // the connector now infers the owner has the last word
			if staleTime {
				inferred.At = now.Add(-2 * time.Minute)
			}
			h.Service.inbox.mu.Lock()
			h.Service.inbox.applyConnector("larkcli", "Lark", []connector.InboxThing{inferred}, now)
			h.Service.inbox.mu.Unlock()
			if !it.Read {
				t.Fatal("own-latest inference did not mark the existing p2p item read")
			}
		})
	}
}

// An older thing (a different move) read elsewhere must not mark the item's newer move, matching the GitHub rule.
func TestConnectorReadMergeOlderMoveDoesNotMarkNewer(t *testing.T) {
	h := newInboxHub(t)
	now := time.Now()
	older := larkDMThing("om_old", now.Add(-3*time.Hour), false)
	newer := larkDMThing("om_new", now.Add(-time.Hour), false)
	h.Service.inbox.mu.Lock()
	h.Service.inbox.applyConnector("larkcli", "Lark", []connector.InboxThing{older}, now)
	h.Service.inbox.applyConnector("larkcli", "Lark", []connector.InboxThing{newer}, now)
	it := openItems(h)[0]
	readOld := older
	readOld.Read = true
	h.Service.inbox.applyConnector("larkcli", "Lark", []connector.InboxThing{readOld}, now)
	h.Service.inbox.mu.Unlock()
	if it.Read || it.Last != newer.Last {
		t.Fatalf("an older move read marked the newer move: read=%v last=%s", it.Read, it.Last)
	}
}

// A DoneReplied thing whose reply is Persona's own tracked send keeps the item open (it waits for the peer). The
// connector's own-latest read evidence still sets Read and the Persona marker clears the dot without filing the thread.
func TestConnectorReadMergeOwnSendKeepsOpenButRead(t *testing.T) {
	h := newInboxHub(t)
	now := time.Now()
	th := larkDMThing("om_persona_send", now.Add(-time.Minute), false)
	h.Service.inbox.mu.Lock()
	h.Service.inbox.applyConnector("larkcli", "Lark", []connector.InboxThing{th}, now)
	it := openItems(h)[0]
	it.Agent = &InboxAgent{SentOf: it.Last}
	it.Handling = &InboxHandling{}
	h.Service.inbox.mu.Unlock()

	reply := th
	reply.Done = connector.DoneReplied
	reply.Read = true
	h.Service.inbox.mu.Lock()
	h.Service.inbox.applyConnector("larkcli", "Lark", []connector.InboxThing{reply}, now)
	seen := it.listed().Seen
	h.Service.inbox.mu.Unlock()
	if !it.open() {
		t.Fatal("Persona's own send must keep the item open waiting for the peer")
	}
	if !it.Read {
		t.Fatal("the owner's own latest message must clear the unread dot even while the item stays open")
	}
	if !seen {
		t.Fatal("the own-send move must be marked seen in Persona")
	}
}

// larkx-shaped state reports: the extension never sends Read, and an owner-latest thread arrives as done=replied
// (often without a new Last). A plain owner reply files the item; a Persona/AI-twin own send keeps it open but the
// owner-own latest counts as seen so the dot does not return.
func TestLarkxRepliedShapes(t *testing.T) {
	t.Run("owner reply files without a read flag", func(t *testing.T) {
		h := newInboxHub(t)
		ctx := context.Background()
		if err := h.Service.inboxReady(ctx); err != nil {
			t.Fatal(err)
		}
		now := time.Now()
		peer := larkDMThing("om_peer_1", now.Add(-time.Minute), false)
		h.Service.inbox.mu.Lock()
		h.Service.inbox.applyConnector("larkx", "LarkX", []connector.InboxThing{peer}, now)
		it := openItems(h)[0]
		h.Service.inbox.mu.Unlock()

		reply := connector.InboxThing{Thread: peer.Thread, Done: connector.DoneReplied, At: now}
		h.Service.inbox.mu.Lock()
		h.Service.inbox.applyConnector("larkx", "LarkX", []connector.InboxThing{reply}, now)
		doneAt := it.DoneAt
		h.Service.inbox.mu.Unlock()
		if doneAt == nil {
			t.Fatal("a larkx done=replied report must file the item even without a Read flag or new Last")
		}
	})

	t.Run("persona own send stays open and is seen without read", func(t *testing.T) {
		h := newInboxHub(t)
		now := time.Now()
		th := larkDMThing("om_persona_send", now.Add(-time.Minute), false)
		h.Service.inbox.mu.Lock()
		h.Service.inbox.applyConnector("larkx", "LarkX", []connector.InboxThing{th}, now)
		it := openItems(h)[0]
		it.Agent = &InboxAgent{SentOf: it.Last}
		it.Handling = &InboxHandling{}
		h.Service.inbox.mu.Unlock()

		// The larkx report carries only done=replied: no Read and no Last.
		reply := connector.InboxThing{Thread: th.Thread, Done: connector.DoneReplied, At: now}
		h.Service.inbox.mu.Lock()
		h.Service.inbox.applyConnector("larkx", "LarkX", []connector.InboxThing{reply}, now)
		open, read, opened, seen := it.open(), it.Read, it.OpenedOf, it.listed().Seen
		h.Service.inbox.mu.Unlock()
		if !open {
			t.Fatal("Persona's own send must keep the item open waiting for the peer")
		}
		if read {
			t.Fatal("larkx sends no read receipt; Persona must not invent source Read")
		}
		if opened != "om_persona_send" || !seen {
			t.Fatalf("the owner-own latest move must be marked seen: opened=%q seen=%v", opened, seen)
		}
	})
}

// After the owner opens an item (and the source also knows the move as read), the next incoming message must still be
// captured for external routing: noteReceived runs after the per-move read reset. This regresses the ordering bug
// where captureExternalInbox early-returned on the stale Read flag.
func TestConnectorNewMoveCapturesExternalEventAfterOpenRead(t *testing.T) {
	h := newInboxHub(t)
	ctx := context.Background()
	if err := h.Service.inboxReady(ctx); err != nil {
		t.Fatal(err)
	}
	h.Service.inbox.externalCapture = true
	now := time.Now()
	thread := "oc_dm_ext_capture"
	id := connectorInboxItemID("larkx", thread, "om_1")
	om1 := connector.InboxThing{
		Thread: thread, Kind: KindDM, Title: "DM", Sender: "peer", Preview: "first",
		Last: "om_1", At: now.Add(-2 * time.Minute),
		Tags: []connector.Tag{{Key: connector.TagChat, Value: thread}},
	}
	h.Service.inbox.mu.Lock()
	h.Service.inbox.applyConnector("larkx", "LarkX", []connector.InboxThing{om1}, now)
	it := h.Service.inbox.items[id]
	h.Service.inbox.mu.Unlock()
	if it == nil {
		t.Fatal("the first message did not create the item")
	}

	if _, err := h.Service.setInboxRead(ctx, id, inboxReadExpect{}); err != nil {
		t.Fatalf("setInboxRead: %v", err)
	}

	// The source has since observed the first move as read (a read receipt / read-elsewhere evidence).
	read1 := om1
	read1.Read = true
	h.Service.inbox.mu.Lock()
	h.Service.inbox.applyConnector("larkx", "LarkX", []connector.InboxThing{read1}, now)
	if !it.Read {
		h.Service.inbox.mu.Unlock()
		t.Fatal("setup: the same-move read evidence should set Read=true")
	}
	h.Service.inbox.mu.Unlock()

	// The next incoming peer message arrives: the blocker used to swallow its external event.
	om2 := om1
	om2.Last = "om_2"
	om2.At = now
	om2.Preview = "second"
	h.Service.inbox.mu.Lock()
	h.Service.inbox.applyConnector("larkx", "LarkX", []connector.InboxThing{om2}, now)
	var captured2 bool
	for _, ev := range it.externalMoves {
		if ev.Cursor == "om_2" {
			captured2 = true
		}
	}
	readAfter := it.Read
	openedAfter := it.OpenedOf
	h.Service.inbox.mu.Unlock()
	if readAfter {
		t.Fatal("the new move must reset source Read before capture")
	}
	if openedAfter != "" {
		t.Fatalf("the new move must clear the opened marker, got %q", openedAfter)
	}
	if !captured2 {
		t.Fatal("the new message was not captured for external routing after the owner opened/read the item")
	}
}

// setInboxRead persists the opened marker to the store; a freshly loaded service sees it (survives a reload). The
// source Read flag is intentionally left false.
func TestSetInboxReadPersistsAcrossReload(t *testing.T) {
	h := newInboxHub(t)
	ctx := context.Background()
	if err := h.Service.inboxReady(ctx); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	th := larkDMThing("om_persist", now, false)
	h.Service.inbox.mu.Lock()
	h.Service.inbox.applyConnector("larkcli", "Lark", []connector.InboxThing{th}, now)
	id := openItems(h)[0].ID
	h.Service.inbox.mu.Unlock()

	if _, err := h.Service.setInboxRead(ctx, id, inboxReadExpect{}); err != nil {
		t.Fatalf("setInboxRead: %v", err)
	}
	raw, ok := h.st.rows[id]
	if !ok {
		t.Fatal("the opened item was not written to the store")
	}
	var stored InboxItem
	if err := json.Unmarshal(raw, &stored); err != nil {
		t.Fatal(err)
	}
	if stored.OpenedOf != "om_persist" {
		t.Fatalf("the stored row did not carry opened_of=om_persist: %s", raw)
	}
	if stored.Read {
		t.Fatalf("the stored row must not set source Read on Persona open: %s", raw)
	}

	reloaded := New(Options{Hub: newFakeHub().withMachine(), Store: func() Store { return h.st }, Logf: t.Logf})
	if err := reloaded.inboxReady(ctx); err != nil {
		t.Fatal(err)
	}
	got := reloaded.inbox.items[id]
	if got == nil || got.OpenedOf != "om_persist" {
		t.Fatalf("a reload lost the opened marker: %+v", got)
	}
	if got.Read {
		t.Fatal("a reload must not turn the Persona open into source Read")
	}

	// Idempotent: a second mark is a no-op success carrying seen=true.
	if out, err := h.Service.setInboxRead(ctx, id, inboxReadExpect{}); err != nil || !out.Seen || out.Read {
		t.Fatalf("repeat setInboxRead: out=%+v err=%v", out, err)
	}
	if _, err := h.Service.setInboxRead(ctx, "does:not:exist", inboxReadExpect{}); err == nil {
		t.Fatal("marking a missing item read must fail with errNoInboxItem")
	} else if err != errNoInboxItem {
		t.Fatalf("missing item error = %v, want errNoInboxItem", err)
	}
}

// The HTTP route records seen and answers the item; a stale version is a no-op returning the current item; unknown
// ids are 404.
func TestInboxReadRoute(t *testing.T) {
	h := newInboxHub(t)
	ctx := context.Background()
	if err := h.Service.inboxReady(ctx); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	th := larkDMThing("om_route", now, false)
	h.Service.inbox.mu.Lock()
	h.Service.inbox.applyConnector("larkcli", "Lark", []connector.InboxThing{th}, now)
	it := openItems(h)[0]
	id := it.ID
	oldVersion := inboxVersion(it)
	h.Service.inbox.mu.Unlock()

	if code, out := inboxCall(t, h.routes(), "POST", "/api/v1/inbox/"+id+"/read", ""); code != 200 || out["seen"] != true || out["read"] == true {
		t.Fatalf("POST /read empty = %d %v, want 200 seen=true and no read=true", code, out)
	}

	// The item moves on to a new message; the client's old version no longer matches: the POST must not mark the new move.
	fresh := larkDMThing("om_route_2", now, false)
	h.Service.inbox.mu.Lock()
	h.Service.inbox.applyConnector("larkcli", "Lark", []connector.InboxThing{fresh}, now)
	newVersion := inboxVersion(it)
	h.Service.inbox.mu.Unlock()
	if newVersion == oldVersion {
		t.Fatal("setup: the new move must change the item version")
	}
	staleBody := `{"version":"` + oldVersion + `"}`
	if code, out := inboxCall(t, h.routes(), "POST", "/api/v1/inbox/"+id+"/read", staleBody); code != 200 || out["seen"] == true {
		t.Fatalf("stale POST /read = %d %v, want 200 with seen absent/false no-op", code, out)
	}
	h.Service.inbox.mu.Lock()
	openedAfterStale := it.OpenedOf
	h.Service.inbox.mu.Unlock()
	if openedAfterStale != "" {
		t.Fatalf("a stale version POST must not record an open, got opened_of=%q", openedAfterStale)
	}

	// The current version marks the new move seen; the updated_at echo is checked too.
	h.Service.inbox.mu.Lock()
	currentBody := `{"version":"` + newVersion + `","updated_at":"` + it.UpdatedAt.Format(time.RFC3339Nano) + `"}`
	h.Service.inbox.mu.Unlock()
	if code, out := inboxCall(t, h.routes(), "POST", "/api/v1/inbox/"+id+"/read", currentBody); code != 200 || out["seen"] != true {
		t.Fatalf("current POST /read = %d %v, want 200 seen=true", code, out)
	}
	if code, _ := inboxCall(t, h.routes(), "POST", "/api/v1/inbox/missing/read", ""); code != 404 {
		t.Fatalf("missing /read = %d, want 404", code)
	}
}

// The expectation matcher accepts only the move the client drew from.
func TestInboxReadExpectMatches(t *testing.T) {
	at := time.Date(2026, 12, 12, 8, 30, 0, 123456789, time.UTC)
	it := &InboxItem{ID: "larkx:oc:om_1", Last: "om_1", UpdatedAt: at}
	ver := inboxVersion(it)
	cases := []struct {
		name string
		exp  inboxReadExpect
		want bool
	}{
		{"empty marks current", inboxReadExpect{}, true},
		{"matching version", inboxReadExpect{Version: ver}, true},
		{"matching last", inboxReadExpect{Last: "om_1"}, true},
		{"matching updated_at", inboxReadExpect{UpdatedAt: at.Format(time.RFC3339Nano)}, true},
		{"wrong version", inboxReadExpect{Version: "deadbeefdeadbeef"}, false},
		{"wrong last", inboxReadExpect{Last: "om_2"}, false},
		{"wrong updated_at", inboxReadExpect{UpdatedAt: "2000-01-01T00:00:00Z"}, false},
		{"unparseable updated_at ignored", inboxReadExpect{UpdatedAt: "not-a-time"}, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.exp.matches(it); got != tc.want {
				t.Fatalf("matches() = %v, want %v", got, tc.want)
			}
		})
	}
}
