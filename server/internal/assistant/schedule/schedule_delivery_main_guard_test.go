package schedule

import (
	"context"
	"testing"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/channel"
)

// deliveryGuardTestHost supplies only KnownMain; TaskDeliveryForConversation's main guard and
// LockedSchedule touch nothing else on the host.
type deliveryGuardTestHost struct {
	Host
	main  string
	known bool
}

func (h *deliveryGuardTestHost) KnownMain(context.Context) (string, bool) { return h.main, h.known }

func testFeishuThreadAnchor() *TaskDelivery {
	return &TaskDelivery{
		Channel:  channel.Feishu,
		ChatID:   assistantwire.FeishuChatID("oc_topic"),
		ThreadID: assistantwire.FeishuThreadID("omt_topic"),
	}
}

// Every scheduled task sourced from the main conversation is isolated into its own execution
// conversation, including a plain default-push one-off: a reminder created in the main chat must
// not run inside it. A Feishu thread anchor keeps its delivery back to the source topic (#25018).
func TestIsolateScheduledConversationForFeishuThreadDelivery(t *testing.T) {
	mayBeMain := func(session string) bool { return session == "main-chat" }

	mainDelivery := &Task{ID: "rt_main_delivery", Repeat: RepeatOnce, SessionID: "main-chat", Delivery: testFeishuThreadAnchor()}
	isolateScheduledConversation(mainDelivery, mayBeMain)
	if mainDelivery.SessionID != "" {
		t.Fatalf("main-sourced delivery one-off SessionID = %q, want cleared", mainDelivery.SessionID)
	}

	// A plain main-sourced one-off (pushEvery, no delivery anchor) is isolated too: every task gets
	// its own conversation, so the reminder never runs in the main chat.
	plainMain := &Task{ID: "rt_plain", Repeat: RepeatOnce, SessionID: "main-chat"}
	isolateScheduledConversation(plainMain, mayBeMain)
	if plainMain.SessionID != "" {
		t.Fatalf("plain main one-off SessionID = %q, want cleared", plainMain.SessionID)
	}

	// A delivery task sourced from a non-main topic conversation keeps that source session.
	topicDelivery := &Task{ID: "rt_topic", Repeat: RepeatOnce, SessionID: "topic-1", Delivery: testFeishuThreadAnchor()}
	isolateScheduledConversation(topicDelivery, mayBeMain)
	if topicDelivery.SessionID != "topic-1" {
		t.Fatalf("topic-sourced delivery SessionID = %q, want topic-1", topicDelivery.SessionID)
	}

	// A push=asked main one-off is isolated as before.
	askedMain := &Task{ID: "rt_asked", Repeat: RepeatOnce, SessionID: "main-chat", Push: PushAsked}
	isolateScheduledConversation(askedMain, mayBeMain)
	if askedMain.SessionID != "" {
		t.Fatalf("push=asked main one-off SessionID = %q, want cleared", askedMain.SessionID)
	}

	// An empty delivery anchor no longer matters: the main session is isolated regardless.
	emptyDelivery := &Task{ID: "rt_empty", Repeat: RepeatOnce, SessionID: "main-chat", Delivery: &TaskDelivery{}}
	isolateScheduledConversation(emptyDelivery, mayBeMain)
	if emptyDelivery.SessionID != "" {
		t.Fatalf("empty-anchor main one-off SessionID = %q, want cleared", emptyDelivery.SessionID)
	}
}

// TestIsolateScheduledConversationAllShapes pins the rule for every task shape: any task whose
// source session may be the main chat is cleared, while a known other session and an empty source
// are untouched. The fail-closed predicate (main unknown) clears every non-empty session.
func TestIsolateScheduledConversationAllShapes(t *testing.T) {
	knownMain := func(session string) bool { return session == "main-chat" }
	failClosed := func(string) bool { return true }

	cases := []struct {
		name      string
		task      *Task
		predicate func(string) bool
		want      string
	}{
		{
			name:      "one-off pushEvery from main",
			task:      &Task{ID: "once-every", Repeat: RepeatOnce, Push: PushEvery, SessionID: "main-chat"},
			predicate: knownMain,
			want:      "",
		},
		{
			name:      "one-off pushAsked from main",
			task:      &Task{ID: "once-asked", Repeat: RepeatOnce, Push: PushAsked, SessionID: "main-chat"},
			predicate: knownMain,
			want:      "",
		},
		{
			name:      "recurring pushEvery from main",
			task:      &Task{ID: "rec-every", Repeat: RepeatDaily, Push: PushEvery, SessionID: "main-chat"},
			predicate: knownMain,
			want:      "",
		},
		{
			name:      "recurring pushAsked from main",
			task:      &Task{ID: "rec-asked", Repeat: RepeatDaily, Push: PushAsked, SessionID: "main-chat"},
			predicate: knownMain,
			want:      "",
		},
		{
			name:      "one-off from a known non-main conversation kept",
			task:      &Task{ID: "once-topic", Repeat: RepeatOnce, SessionID: "topic-9"},
			predicate: knownMain,
			want:      "topic-9",
		},
		{
			name:      "recurring from a known non-main conversation kept",
			task:      &Task{ID: "rec-topic", Repeat: RepeatInterval, SessionID: "topic-9"},
			predicate: knownMain,
			want:      "topic-9",
		},
		{
			name:      "empty source session stays empty",
			task:      &Task{ID: "no-source", Repeat: RepeatOnce, SessionID: ""},
			predicate: knownMain,
			want:      "",
		},
		{
			name:      "unknown main fails closed for a topic session",
			task:      &Task{ID: "unknown-main", Repeat: RepeatOnce, SessionID: "topic-9"},
			predicate: failClosed,
			want:      "",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			isolateScheduledConversation(tc.task, tc.predicate)
			if tc.task.SessionID != tc.want {
				t.Fatalf("SessionID = %q, want %q", tc.task.SessionID, tc.want)
			}
		})
	}
}

// Even when stored data still has SessionID=main plus a delivery anchor, the lookup source must
// return no anchor for the main session so both callers (feishuMirror and the briefing delivery
// port) protect the main DM mirror. Non-main topic sessions still resolve their anchor.
func TestTaskDeliveryForConversationSuppressesMainSessionAtSource(t *testing.T) {
	mainTask := Task{
		ID: "rt_hist_main", Title: "Historical main delivery", Repeat: RepeatOnce,
		MachineID: "server", SessionID: "main-chat", Delivery: testFeishuThreadAnchor(),
	}
	topicTask := Task{
		ID: "rt_topic", Title: "Topic delivery", Repeat: RepeatOnce,
		MachineID: "server", SessionID: "topic-1", Delivery: testFeishuThreadAnchor(),
	}

	c := New(&deliveryGuardTestHost{main: "main-chat", known: true})
	c.sched.Loaded = true
	c.sched.Tasks = []Task{mainTask, topicTask}

	label, delivery := c.TaskDeliveryForConversation(context.Background(), "server", "main-chat")
	if label != "" || delivery != nil {
		t.Fatalf("main session lookup = (%q, %+v), want (\"\", nil)", label, delivery)
	}

	label, delivery = c.TaskDeliveryForConversation(context.Background(), "server", "topic-1")
	if label == "" || delivery == nil || delivery.ThreadID != assistantwire.FeishuThreadID("omt_topic") {
		t.Fatalf("topic session lookup = (%q, %+v), want its delivery anchor", label, delivery)
	}

	// When the main conversation cannot be identified, the conservative mayBeMain predicate
	// fails closed for every session (the same rule isolateScheduledConversation uses).
	cUnknown := New(&deliveryGuardTestHost{main: "", known: false})
	cUnknown.sched.Loaded = true
	cUnknown.sched.Tasks = []Task{topicTask}
	if label, delivery := cUnknown.TaskDeliveryForConversation(context.Background(), "server", "topic-1"); label != "" || delivery != nil {
		t.Fatalf("unknown-main lookup = (%q, %+v), want fail-closed empty", label, delivery)
	}
}
