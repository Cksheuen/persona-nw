package assistant

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/nwverse/persona/server/internal/assistant/repository"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/modapi"
)

// personalTodoPort exposes checklist operations on the shared to-do book.
type personalTodoPort struct{ s *Service }

type personalTodoStore interface {
	CreatePersonalTodo(ctx context.Context, row db.TodoRow) error
	PersonalTodoCaptures(ctx context.Context, ids []string) (map[string]bool, error)
	Transaction(context.Context, func(pgx.Tx) error) error
}

var _ modapi.PersonalTodoPort = personalTodoPort{}
var _ personalTodoStore = (*db.DB)(nil)

func (p personalTodoPort) load(ctx context.Context) error {
	if err := p.s.ensureTodosLoaded(ctx); err != nil {
		return fmt.Errorf("%w: %w", modapi.ErrPersonalTodoUnavailable, err)
	}
	return nil
}

func (p personalTodoPort) List(ctx context.Context) ([]modapi.PersonalTodo, error) {
	if err := p.load(ctx); err != nil {
		return nil, err
	}
	b := &p.s.todos
	b.mu.RLock()
	rows := make([]Todo, 0, len(b.todos))
	for _, t := range b.todos {
		rows = append(rows, copyTodoLocked(t))
	}
	b.mu.RUnlock()
	items, err := p.project(ctx, rows)
	if err != nil {
		return nil, err
	}
	if base, principal, ok := p.s.evaPersonalEndpoint(ctx); ok {
		if remote, rerr := ListEvaPersonalTodos(ctx, base, principal, "all", 200); rerr == nil && len(remote) > 0 {
			items = mergeEvaPersonalTodos(items, remote)
		}
	}
	return items, nil
}

func (p personalTodoPort) Get(ctx context.Context, id modapi.PersonalTodoID) (modapi.PersonalTodo, error) {
	if err := p.load(ctx); err != nil {
		return modapi.PersonalTodo{}, err
	}
	t, ok := p.s.todoNow(string(id))
	if !ok {
		if remote, found := p.s.evaLookupTodo(ctx, id); found {
			return remote, nil
		}
		return modapi.PersonalTodo{}, modapi.ErrPersonalTodoNotFound
	}
	return p.projectOne(ctx, t)
}

func (p personalTodoPort) project(ctx context.Context, rows []Todo) ([]modapi.PersonalTodo, error) {
	out := make([]modapi.PersonalTodo, 0, len(rows))
	if len(rows) == 0 {
		return out, nil
	}
	ids := make([]string, len(rows))
	for i, t := range rows {
		ids[i] = t.ID
	}
	st := p.s.store()
	var captures map[string]bool
	if store, ok := st.(personalTodoStore); ok {
		var err error
		captures, err = store.PersonalTodoCaptures(ctx, ids)
		if err != nil {
			return nil, err
		}
	}
	var repositories map[string][]repository.TaskRepository
	if store, ok := st.(todoRepositoryBatchStore); ok {
		var err error
		repositories, err = store.ListTodoRepositories(ctx, ids)
		if err != nil {
			return nil, err
		}
	}
	for _, t := range rows {
		if isAskTodo(t.ID) || t.isConcern() {
			continue
		}
		itemType := strings.TrimSpace(t.ItemType)
		t.ItemType = "" // a legacy personal label does not erase linked execution work
		task := itemType == db.ItemTypeTask || t.ExternalRun != nil ||
			effectiveTodoItemType(t, len(repositories[t.ID]) > 0) == db.ItemTypeTask
		if !task {
			// The brief book also holds history that has no agent or plan on the to-do row.
			_, task = p.s.briefOfTodo(t.ID)
		}
		personal := captures[t.ID] || itemType == db.ItemTypePersonal || t.DueAt != nil ||
			t.DueDate != "" || t.RemindAt != nil || t.Priority != ""
		if !task || personal {
			out = append(out, personalTodoItem(t, task))
		}
	}
	return out, nil
}

func (p personalTodoPort) projectOne(ctx context.Context, t Todo) (modapi.PersonalTodo, error) {
	items, err := p.project(ctx, []Todo{t})
	if err != nil {
		return modapi.PersonalTodo{}, err
	}
	if len(items) == 0 {
		return modapi.PersonalTodo{}, modapi.ErrPersonalTodoNotFound
	}
	return items[0], nil
}

func personalTodoItem(t Todo, scheduleOnly bool) modapi.PersonalTodo {
	return modapi.PersonalTodo{ID: modapi.PersonalTodoID(t.ID), Title: t.Title, Notes: t.Notes,
		CreatedAt: t.CreatedAt, UpdatedAt: t.UpdatedAt, DoneAt: modapi.PersonalTodoTimeOf(t.DoneAt),
		DueAt: modapi.PersonalTodoTimeOf(t.DueAt), DueDate: t.DueDate, RemindAt: modapi.PersonalTodoTimeOf(t.RemindAt),
		RemindedAt: modapi.PersonalTodoTimeOf(t.RemindedAt), Priority: t.Priority,
		SomedayUntil: modapi.PersonalTodoTimeOf(t.SomedayUntil), RestoredAt: modapi.PersonalTodoTimeOf(t.RestoredAt),
		ScheduleOnly: scheduleOnly}
}

// legacyTodoDate keeps omission distinct from explicit null when handing dates to the existing plan parser.
func legacyTodoDate(input modapi.TodoDateInput) json.RawMessage {
	if input.IsZero() {
		return nil
	}
	raw, _ := input.MarshalJSON() // a string or null
	return raw
}

func personalTodoPlan(plan modapi.PersonalTodoPlan, e *db.TodoEdit) error {
	in := todoPlanIn{DueAt: legacyTodoDate(plan.DueAt), DueDate: legacyTodoDate(plan.DueDate),
		RemindAt: legacyTodoDate(plan.RemindAt), Priority: plan.Priority}
	if err := in.edit(e); err != nil {
		return fmt.Errorf("%w: %w", modapi.ErrPersonalTodoInvalid, err)
	}
	return nil
}

func (p personalTodoPort) Create(ctx context.Context, title, notes string, plan modapi.PersonalTodoPlan) (modapi.PersonalTodo, error) {
	title = strings.TrimSpace(title)
	if title == "" {
		return modapi.PersonalTodo{}, modapi.ErrPersonalTodoInvalid
	}
	var edit db.TodoEdit
	if err := personalTodoPlan(plan, &edit); err != nil {
		return modapi.PersonalTodo{}, err
	}
	if err := p.load(ctx); err != nil {
		return modapi.PersonalTodo{}, err
	}
	store, ok := p.s.store().(personalTodoStore)
	if !ok {
		return modapi.PersonalTodo{}, modapi.ErrPersonalTodoUnavailable
	}
	row := newPlannedTodo(title, notes, edit)
	p.s.setCreatedDirection(ctx, &row)
	if err := store.CreatePersonalTodo(ctx, row); err != nil {
		return modapi.PersonalTodo{}, err
	}
	p.s.todos.mu.Lock()
	t := p.s.addTodoRowLocked(row)
	p.s.todos.mu.Unlock()
	p.s.todosChanged(ctx)
	item := personalTodoItem(t, false)
	p.s.evaMirrorTodoCreate(ctx, item)
	return item, nil
}

func (p personalTodoPort) Edit(ctx context.Context, id modapi.PersonalTodoID, in modapi.PersonalTodoEdit) (modapi.PersonalTodo, error) {
	edit := db.TodoEdit{Notes: in.Notes}
	switch in.Done {
	case modapi.PersonalTodoComplete:
		edit.Done = new(true)
	case modapi.PersonalTodoReopen:
		edit.Done = new(false)
	}
	if in.Title != nil {
		title := strings.TrimSpace(*in.Title)
		if title == "" {
			return modapi.PersonalTodo{}, modapi.ErrPersonalTodoInvalid
		}
		edit.Title = &title
	}
	if err := personalTodoPlan(in.PersonalTodoPlan, &edit); err != nil {
		return modapi.PersonalTodo{}, err
	}
	if err := p.load(ctx); err != nil {
		return modapi.PersonalTodo{}, err
	}
	scheduleOnly := false
	check := func(t Todo) error {
		item, err := p.projectOne(ctx, t)
		if err != nil {
			return err
		}
		scheduleOnly = item.ScheduleOnly
		if scheduleOnly && (edit.Title != nil || edit.Notes != nil || edit.Done != nil) {
			return modapi.ErrPersonalTodoConflict
		}
		return nil
	}
	t, err := p.s.editTodoChecked(ctx, string(id), edit, false, nil, check)
	if errors.Is(err, db.ErrTodoNotFound) {
		if updated, ok := p.s.evaMirrorTodoEdit(ctx, id, in); ok {
			return evaPersonalTodoToModAPI(*updated), nil
		}
	}
	if err == nil {
		_, _ = p.s.evaMirrorTodoEdit(ctx, id, in)
	}
	return personalTodoItem(t, scheduleOnly), personalTodoError(err)
}

func (p personalTodoPort) Delete(ctx context.Context, id modapi.PersonalTodoID) error {
	if err := p.load(ctx); err != nil {
		return err
	}
	err := p.s.deleteTodoChecked(ctx, string(id), func(t Todo) error {
		item, err := p.projectOne(ctx, t)
		if err == nil && item.ScheduleOnly {
			return modapi.ErrPersonalTodoConflict
		}
		return err
	})
	if errors.Is(err, db.ErrTodoNotFound) {
		if _, ok := p.s.evaMirrorTodoStatus(ctx, id, "dismissed", nil); ok {
			return nil
		}
	}
	if err == nil {
		_, _ = p.s.evaMirrorTodoStatus(ctx, id, "dismissed", nil)
	}
	return personalTodoError(err)
}

func (p personalTodoPort) Someday(ctx context.Context, id modapi.PersonalTodoID, until modapi.PersonalTodoTime) (modapi.PersonalTodo, error) {
	at := db.SomedayNoDate
	if !until.IsZero() {
		at = until.Time().UTC()
		if !at.After(time.Now()) || at.After(db.SomedayNoDate) {
			return modapi.PersonalTodo{}, modapi.ErrPersonalTodoInvalid
		}
	}
	return p.setSomeday(ctx, id, &at)
}

func (p personalTodoPort) ClearSomeday(ctx context.Context, id modapi.PersonalTodoID) (modapi.PersonalTodo, error) {
	return p.setSomeday(ctx, id, nil)
}

func (p personalTodoPort) setSomeday(ctx context.Context, id modapi.PersonalTodoID, until *time.Time) (modapi.PersonalTodo, error) {
	item, err := p.Get(ctx, id)
	if err != nil {
		return modapi.PersonalTodo{}, err
	}
	status := "open"
	if until != nil {
		status = "snoozed"
	}
	t, err := p.s.setTodoSomeday(ctx, string(id), until)
	if errors.Is(err, db.ErrTodoNotFound) {
		if updated, ok := p.s.evaMirrorTodoStatus(ctx, id, status, until); ok {
			return evaPersonalTodoToModAPI(*updated), nil
		}
	}
	if err == nil {
		_, _ = p.s.evaMirrorTodoStatus(ctx, id, status, until)
	}
	return personalTodoItem(t, item.ScheduleOnly), personalTodoError(err)
}

func (p personalTodoPort) Restore(ctx context.Context, id modapi.PersonalTodoID) (modapi.PersonalTodo, error) {
	item, err := p.Get(ctx, id)
	if err != nil {
		return modapi.PersonalTodo{}, err
	}
	t, err := p.s.restoreTodo(ctx, string(id))
	if errors.Is(err, db.ErrTodoNotFound) {
		if updated, ok := p.s.evaMirrorTodoStatus(ctx, id, "open", nil); ok {
			return evaPersonalTodoToModAPI(*updated), nil
		}
	}
	if err == nil {
		_, _ = p.s.evaMirrorTodoStatus(ctx, id, "open", nil)
	}
	return personalTodoItem(t, item.ScheduleOnly), personalTodoError(err)
}

func (p personalTodoPort) ImportReminders(ctx context.Context, items []modapi.ImportedReminder) (modapi.ReminderImportResult, error) {
	if len(items) > importBatchMax {
		return modapi.ReminderImportResult{}, modapi.ErrPersonalTodoInvalid
	}
	if err := p.load(ctx); err != nil {
		return modapi.ReminderImportResult{}, err
	}
	imports := make([]importedReminder, len(items))
	for i, item := range items {
		imports[i] = importedReminder{ExternalID: string(item.ExternalID), Title: item.Title, Notes: item.Notes,
			DueAt: legacyTodoDate(item.DueAt), DueDate: legacyTodoDate(item.DueDate)}
	}
	out, err := p.s.importReminders(ctx, imports)
	if _, ok := errors.AsType[*badImport](err); ok {
		err = fmt.Errorf("%w: %w", modapi.ErrPersonalTodoInvalid, err)
	}
	return modapi.ReminderImportResult(out), err
}

func (p personalTodoPort) Location(ctx context.Context) *time.Location { return p.s.location(ctx) }

func (p personalTodoPort) RunReminders(ctx context.Context) error {
	p.s.remindLoop(ctx)
	return nil
}

func personalTodoError(err error) error {
	switch {
	case errors.Is(err, db.ErrTodoNotFound):
		return modapi.ErrPersonalTodoNotFound
	case errors.Is(err, db.ErrTodoCompleted), errors.Is(err, errOutsideDecisionPending):
		return fmt.Errorf("%w: %w", modapi.ErrPersonalTodoConflict, err)
	default:
		return err
	}
}
