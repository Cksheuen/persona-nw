//go:build !assistant_shard || assistant_models

package assistant

import (
	"context"
	"testing"

	"github.com/nwverse/persona/server/internal/assistant/schedule"
	"github.com/nwverse/persona/server/internal/proto"
)

// A scheduled task that pins its own launcher/model/effort starts a conversation whose initial model pick is the
// task's resolved binding: every client composer then shows the model the task runs on, and a manual reply in that
// chat keeps it. The scheduled round's own send still carries the task binding explicitly (#followup-composer-model).
func TestTaskConversationSeedsItsModelPick(t *testing.T) {
	s, f := pickFixture(t)
	ctx := context.Background()
	setModel(t, s, "task.fu_watch", ModelBinding{Provider: "launcher.gw", Model: "m1", Effort: "high"})

	task := schedule.Task{ID: "fu_watch", Title: "watch", MachineID: "server"}
	ex := schedule.TaskExecution{MachineID: "server", Launcher: "gw", Model: "m1", Effort: "high"}
	sess, err := s.startTaskConversation(ctx, task, "run", ex, "")
	if err != nil {
		t.Fatalf("startTaskConversation: %v", err)
	}
	if sess.SessionID == "" {
		t.Fatal("no session id")
	}
	if sess.ModelPick == nil || sess.ModelPick.Launcher != "gw" || sess.ModelPick.Model != "m1" || sess.ModelPick.Effort != "high" {
		t.Fatalf("the new task conversation carries the task pick: %+v", sess.ModelPick)
	}
	if p := f.lastSend(t); p["launcher"] != "gw" || p["model"] != "m1" || p["effort"] != "high" {
		t.Fatalf("the task's own start send uses the task binding: %v", p)
	}

	// The pick is durable and the session projection carries it.
	stored, ok, err := s.models().ReadModelPick(ctx, "server", sess.SessionID)
	if err != nil || !ok {
		t.Fatalf("pick not persisted: ok=%v err=%v", ok, err)
	}
	if stored.Launcher != "gw" || stored.Model != "m1" || stored.Effort != "high" {
		t.Fatalf("stored pick differs: %+v", stored)
	}

	// A manual reply without a model choice runs on the seeded pick.
	f.setSessions("server", proto.Session{SessionID: sess.SessionID, Assistant: true, Launcher: "gw", Model: "m1", Effort: "high"})
	if p, err := send(t, s, sess.SessionID, map[string]any{}); err != nil {
		t.Fatalf("manual reply: %v", err)
	} else if p["launcher"] != "gw" || p["model"] != "m1" || p["effort"] != "high" {
		t.Fatalf("manual reply must keep the task's pick: %v", p)
	}
}

// A task without its own model binding seeds no pick: the conversation keeps the #9296 rule and follows Main chat.
func TestTaskConversationWithoutOwnModelKeepsFollowingDefault(t *testing.T) {
	s, f := pickFixture(t)
	ctx := context.Background()

	task := schedule.Task{ID: "fu_plain", Title: "plain", MachineID: "server"}
	ex := schedule.TaskExecution{MachineID: "server", Launcher: "gw"}
	sess, err := s.startTaskConversation(ctx, task, "run", ex, "")
	if err != nil {
		t.Fatalf("startTaskConversation: %v", err)
	}
	if sess.ModelPick != nil {
		t.Fatalf("an inherited task must not get a seeded pick: %+v", sess.ModelPick)
	}
	if _, ok, _ := s.models().ReadModelPick(ctx, "server", sess.SessionID); ok {
		t.Fatal("no pick should be persisted for an inherited task")
	}

	// A manual reply follows Main chat's binding (pickFixture sets assistant -> launcher.gw with no model).
	f.setSessions("server", proto.Session{SessionID: sess.SessionID, Assistant: true, Launcher: "gw"})
	if p, err := send(t, s, sess.SessionID, map[string]any{}); err != nil {
		t.Fatalf("manual reply: %v", err)
	} else if p["launcher"] != "gw" {
		t.Fatalf("inherited task conversation follows the default launcher: %v", p)
	}
}

// An existing pick is never overwritten by seeding (a reconciled start or an owner's choice).
func TestTaskConversationSeedDoesNotOverwritePick(t *testing.T) {
	s, f := pickFixture(t)
	ctx := context.Background()

	task := schedule.Task{ID: "fu_keep", Title: "keep", MachineID: "server"}
	ex := schedule.TaskExecution{MachineID: "server", Launcher: "gw", Model: "m1", Effort: "high"}
	sess, err := s.startTaskConversation(ctx, task, "run", ex, "")
	if err != nil {
		t.Fatalf("startTaskConversation: %v", err)
	}
	f.setSessions("server", proto.Session{SessionID: sess.SessionID, Assistant: true, Launcher: "gw", Model: "m1"})
	if r := putPick(t, s, sess.SessionID, `{"launcher":"claude","model":"opus"}`); r.Code != 200 {
		t.Fatalf("PUT owner pick: %d %s", r.Code, r.Body.String())
	}
	// A second seed attempt (e.g. a re-adopted start) must leave the owner's pick alone.
	s.seedTaskConversationPick(ctx, sess, task, ex)
	stored, ok, err := s.models().ReadModelPick(ctx, "server", sess.SessionID)
	if err != nil || !ok {
		t.Fatalf("pick unreadable: ok=%v err=%v", ok, err)
	}
	if stored.Launcher != "claude" || stored.Model != "opus" {
		t.Fatalf("owner pick was overwritten: %+v", stored)
	}
}
