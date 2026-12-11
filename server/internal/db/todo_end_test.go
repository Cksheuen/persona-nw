package db

import (
	"context"
	"errors"
	"testing"
	"time"
)

// TodoEdit.Apply maps the optional block end onto the row and keeps the due/end invariant on the in-memory row:
// setting an instant due keeps an end unless the same edit moves the due to a date/clears it.
func TestTodoEditApplyEndAt(t *testing.T) {
	base := time.Date(2026, 12, 11, 10, 0, 0, 0, time.UTC)
	start := base
	end := base.Add(time.Hour)

	row := TodoRow{ID: "todo_end", DueAt: &start, EndAt: &end}
	TodoEdit{SetEnd: true, EndAt: &end}.Apply(&row, base)
	if row.EndAt == nil || !row.EndAt.Equal(end) {
		t.Fatalf("SetEnd must store the end: %+v", row.EndAt)
	}

	// Moving the start with the same edit moves both endpoints (the calendar drag sends both).
	movedStart := base.Add(2 * time.Hour)
	movedEnd := base.Add(3 * time.Hour)
	TodoEdit{SetDue: true, DueAt: &movedStart, SetEnd: true, EndAt: &movedEnd}.Apply(&row, base)
	if row.DueAt == nil || !row.DueAt.Equal(movedStart) || row.EndAt == nil || !row.EndAt.Equal(movedEnd) {
		t.Fatalf("move must carry due and end: %+v %+v", row.DueAt, row.EndAt)
	}

	// Clearing the moment drops the block end even when SetEnd is absent.
	TodoEdit{SetDue: true, DueAt: nil}.Apply(&row, base)
	if row.EndAt != nil {
		t.Fatalf("clearing due_at must clear end_at, got %v", *row.EndAt)
	}

	// A date-only due likewise has no timed block.
	day := time.Date(2026, 12, 12, 0, 0, 0, 0, time.UTC)
	TodoEdit{SetDue: true, DueDate: &day}.Apply(&row, base)
	if row.EndAt != nil {
		t.Fatalf("date-only due must clear end_at, got %v", *row.EndAt)
	}
}

// A due-only move (the iOS PersonalTodoPlan, todo_update and plan_due paths send due_at without end_at) slides the
// block end by the same delta so the duration is kept instead of leaving a stale end that crosses the new start.
func TestTodoEditApplyDueOnlyMoveShiftsEnd(t *testing.T) {
	base := time.Date(2026, 12, 11, 10, 0, 0, 0, time.UTC)
	start := base
	end := base.Add(time.Hour)
	row := TodoRow{ID: "todo_shift", DueAt: &start, EndAt: &end}

	later := base.Add(2 * time.Hour) // +2h
	TodoEdit{SetDue: true, DueAt: &later}.Apply(&row, base)
	wantEnd := end.Add(2 * time.Hour)
	if row.DueAt == nil || !row.DueAt.Equal(later) {
		t.Fatalf("due = %v, want %v", row.DueAt, later)
	}
	if row.EndAt == nil || !row.EndAt.Equal(wantEnd) {
		t.Fatalf("end = %v, want %v (duration kept)", row.EndAt, wantEnd)
	}
	if d := row.EndAt.Sub(*row.DueAt); d != time.Hour {
		t.Fatalf("duration = %s, want 1h", d)
	}

	// Moving earlier shifts the end the same way.
	earlier := base.Add(-30 * time.Minute) // -2h30m from the current start
	TodoEdit{SetDue: true, DueAt: &earlier}.Apply(&row, base)
	wantEnd = wantEnd.Add(-2*time.Hour - 30*time.Minute)
	if row.EndAt == nil || !row.EndAt.Equal(wantEnd) {
		t.Fatalf("earlier move: end = %v, want %v", row.EndAt, wantEnd)
	}
	if d := row.EndAt.Sub(*row.DueAt); d != time.Hour {
		t.Fatalf("duration after earlier move = %s, want 1h", d)
	}

	// Clearing the moment drops the end even though no SetEnd is present.
	TodoEdit{SetDue: true, DueAt: nil}.Apply(&row, base)
	if row.EndAt != nil {
		t.Fatalf("clearing due must clear end, got %v", *row.EndAt)
	}
}

// When the same edit supplies both endpoints, Apply takes the client's end as-is (the EditTodoTx guard decides).
func TestTodoEditApplyBothEndpointsWin(t *testing.T) {
	base := time.Date(2026, 12, 11, 10, 0, 0, 0, time.UTC)
	start, end := base, base.Add(time.Hour)
	row := TodoRow{ID: "todo_both", DueAt: &start, EndAt: &end}
	newStart, newEnd := base.Add(2*time.Hour), base.Add(90*time.Minute) // end before start
	TodoEdit{SetDue: true, DueAt: &newStart, SetEnd: true, EndAt: &newEnd}.Apply(&row, base)
	if row.EndAt == nil || !row.EndAt.Equal(newEnd) {
		t.Fatalf("client end must win, got %v want %v", row.EndAt, newEnd)
	}
}

// EditTodoTx keeps the block duration for a due-only move and only refuses an end-before-due pair when the client
// sent both endpoints in the same edit (the guard is otherwise the Apply shift's responsibility).
func TestEditTodoDueOnlyMoveKeepsEndDuration(t *testing.T) {
	d := open(t)
	ctx := context.Background()
	base := time.Date(2026, 12, 11, 10, 0, 0, 0, time.UTC)
	start, end := base, base.Add(time.Hour)
	if err := d.CreateTodo(ctx, TodoRow{ID: "todo_move_end", Title: "block", CreatedAt: base, UpdatedAt: base,
		DueAt: &start, EndAt: &end}); err != nil {
		t.Fatal(err)
	}

	// A due-only move later than the old end must succeed and carry the end by the same delta.
	later := base.Add(3 * time.Hour)
	got, err := d.EditTodo(ctx, "todo_move_end", TodoEdit{SetDue: true, DueAt: &later}, base.Add(time.Minute))
	if err != nil {
		t.Fatalf("due-only move must not be rejected: %v", err)
	}
	if got.DueAt == nil || !got.DueAt.Equal(later) {
		t.Fatalf("due = %v, want %v", got.DueAt, later)
	}
	wantEnd := end.Add(3 * time.Hour)
	if got.EndAt == nil || !got.EndAt.Equal(wantEnd) {
		t.Fatalf("end = %v, want %v", got.EndAt, wantEnd)
	}

	// Clearing the due moment clears the end.
	if _, err := d.EditTodo(ctx, "todo_move_end", TodoEdit{SetDue: true, DueAt: nil}, base.Add(2*time.Minute)); err != nil {
		t.Fatalf("clear due: %v", err)
	}
	got, err = d.GetTodo(ctx, "todo_move_end")
	if err != nil {
		t.Fatal(err)
	}
	if got.EndAt != nil {
		t.Fatalf("cleared due must clear end, got %v", *got.EndAt)
	}

	// A contradictory pair the client sent on both ends is still refused.
	bothStart, bothEnd := base.Add(6*time.Hour), base.Add(7*time.Hour)
	if err := d.CreateTodo(ctx, TodoRow{ID: "todo_bad_end", Title: "bad", CreatedAt: base, UpdatedAt: base,
		DueAt: &bothStart, EndAt: &bothEnd}); err != nil {
		t.Fatal(err)
	}
	badDue := base.Add(8 * time.Hour)
	badEnd := base.Add(7*time.Hour + 30*time.Minute) // before badDue
	if _, err := d.EditTodo(ctx, "todo_bad_end", TodoEdit{SetDue: true, DueAt: &badDue, SetEnd: true, EndAt: &badEnd},
		base.Add(3*time.Minute)); !errors.Is(err, ErrTodoEndBeforeDue) {
		t.Fatalf("both-sent end-before-due must be ErrTodoEndBeforeDue, got %v", err)
	}

	// A coherent pair sent on both ends is accepted.
	goodEnd := base.Add(9 * time.Hour)
	if _, err := d.EditTodo(ctx, "todo_bad_end", TodoEdit{SetDue: true, DueAt: &badDue, SetEnd: true, EndAt: &goodEnd},
		base.Add(4*time.Minute)); err != nil {
		t.Fatalf("coherent both-end edit must succeed: %v", err)
	}
}
