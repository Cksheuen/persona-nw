//go:build !assistant_shard || assistant_todo

package assistant

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/modapi"
)

// seedBlockTodo creates a timed to-do with a one-hour block (due 10:00, end 11:00) through the same plan apply the
// production write paths use, and returns its id and anchors.
func seedBlockTodo(t *testing.T, e *todoEnv, base time.Time) (string, time.Time, time.Time) {
	t.Helper()
	start, end := base, base.Add(time.Hour)
	todo, err := e.s.createPlainTodo(context.Background(), "calendar block", "a duration block", db.TodoEdit{
		SetDue: true, DueAt: &start, SetEnd: true, EndAt: &end,
	})
	if err != nil {
		t.Fatal(err)
	}
	return todo.ID, start, end
}

func assertBlockShifted(t *testing.T, e *todoEnv, id string, wantDue, wantEnd time.Time) {
	t.Helper()
	got, ok := e.s.todoNow(id)
	if !ok {
		t.Fatalf("todo %s vanished", id)
	}
	if got.DueAt == nil || !got.DueAt.Equal(wantDue) {
		t.Fatalf("due = %v, want %v", got.DueAt, wantDue)
	}
	if got.EndAt == nil || !got.EndAt.Equal(wantEnd) {
		t.Fatalf("end = %v, want %v (duration kept)", got.EndAt, wantEnd)
	}
	if d := got.EndAt.Sub(*got.DueAt); d != time.Hour {
		t.Fatalf("duration = %s, want 1h", d)
	}
}

// iOS-style PersonalTodoPlan carries only due_at when the Reminders-style client moves the moment; the block end must
// slide with it instead of being left stale and rejected by the store's end-before-due guard.
func TestDueOnlyMovePersonalTodoPlanKeepsDuration(t *testing.T) {
	todoStores(t, func(t *testing.T, e *todoEnv, _ *db.DB) {
		ctx := context.Background()
		base := time.Date(2026, 12, 11, 10, 0, 0, 0, time.UTC)
		id, _, _ := seedBlockTodo(t, e, base)

		moveTo := base.Add(3 * time.Hour)
		var in modapi.PersonalTodoEdit
		if err := json.Unmarshal([]byte(`{"due_at":"`+moveTo.Format(time.RFC3339)+`"}`), &in); err != nil {
			t.Fatal(err)
		}
		item, err := personalTodoPort{s: e.s}.Edit(ctx, modapi.PersonalTodoID(id), in)
		if err != nil {
			t.Fatalf("PersonalTodoPlan{due_at} only must succeed: %v", err)
		}
		if !item.DueAt.Time().Equal(moveTo) {
			t.Fatalf("wire due = %v, want %v", item.DueAt.Time(), moveTo)
		}
		if !item.EndAt.Time().Equal(moveTo.Add(time.Hour)) {
			t.Fatalf("wire end = %v, want %v", item.EndAt.Time(), moveTo.Add(time.Hour))
		}
		assertBlockShifted(t, e, id, moveTo, moveTo.Add(time.Hour))
	})
}

// The assistant todo_update tool takes a due but has no end field; moving a timed block's due must keep its length.
func TestDueOnlyMoveTodoUpdateKeepsDuration(t *testing.T) {
	todoStores(t, func(t *testing.T, e *todoEnv, _ *db.DB) {
		base := time.Date(2026, 12, 11, 10, 0, 0, 0, time.UTC)
		id, _, _ := seedBlockTodo(t, e, base)

		moveTo := base.Add(3 * time.Hour)
		res, err := e.tool("todo_update", map[string]any{"id": id, "due": moveTo.Format(time.RFC3339)})
		if err != nil {
			t.Fatalf("todo_update due-only must succeed: %v (%s)", err, res)
		}
		assertBlockShifted(t, e, id, moveTo, moveTo.Add(time.Hour))
	})
}

// plan_due sets a supervised task's deadline with a due-only edit (explicit or auto); an existing block end follows.
func TestDueOnlyMovePlanDueKeepsDuration(t *testing.T) {
	todoStores(t, func(t *testing.T, e *todoEnv, _ *db.DB) {
		ctx := context.Background()
		base := time.Date(2026, 12, 11, 10, 0, 0, 0, time.UTC)
		id, _, _ := seedBlockTodo(t, e, base)
		cur, ok := e.s.todoNow(id)
		if !ok {
			t.Fatal("seeded todo missing")
		}

		moveTo := base.Add(3 * time.Hour)
		task := &PlanTask{DueSource: dueExplicit, Due: moveTo.Format(time.RFC3339)}
		updated := e.s.applyPlanTaskDue(ctx, cur, task, base)
		if updated.DueAt == nil || !updated.DueAt.Equal(moveTo) {
			t.Fatalf("plan_due due = %v, want %v (edit failed?)", updated.DueAt, moveTo)
		}
		if updated.EndAt == nil || !updated.EndAt.Equal(moveTo.Add(time.Hour)) {
			t.Fatalf("plan_due end = %v, want %v", updated.EndAt, moveTo.Add(time.Hour))
		}
		assertBlockShifted(t, e, id, moveTo, moveTo.Add(time.Hour))

		// The auto branch likewise sends due alone and shifts the end.
		id2, _, _ := seedBlockTodo(t, e, base.Add(24*time.Hour))
		cur2, _ := e.s.todoNow(id2)
		autoTask := &PlanTask{DueSource: dueAuto, ExpectMinutes: 60}
		now := base.Add(25 * time.Hour)
		updated2 := e.s.applyPlanTaskDue(ctx, cur2, autoTask, now)
		if updated2.EndAt == nil || updated2.DueAt == nil {
			t.Fatalf("auto plan_due dropped the block: due=%v end=%v", updated2.DueAt, updated2.EndAt)
		}
		if d := updated2.EndAt.Sub(*updated2.DueAt); d != time.Hour {
			t.Fatalf("auto plan_due duration = %s, want 1h", d)
		}
	})
}
