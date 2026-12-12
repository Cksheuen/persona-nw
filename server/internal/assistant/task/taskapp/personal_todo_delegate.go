package taskapp

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/modapi"
)

// DelegatePersonalTodo serializes delegation on the source row and stores the current receipts with its task link.
// A candidate task with an empty ID represents a historical source that is already a task.
func DelegatePersonalTodo(ctx context.Context, tx pgx.Tx, id modapi.PersonalTodoID, task *db.TodoRow) (modapi.PersonalTodoDelegation, bool, error) {
	result := modapi.PersonalTodoDelegation{}
	source, err := db.LockTodoTx(ctx, tx, string(id))
	if err != nil {
		return result, false, err
	}
	raw, err := db.PersonalTodoMaterialReceiptsTx(ctx, tx, source.ID)
	if err != nil {
		return result, false, err
	}
	result.MaterialReceipts, err = PersonalTodoMaterials(source.Title, source.Notes, raw)
	if err != nil {
		return result, false, err
	}
	links := db.TaskLinksTx(tx)
	role := db.TaskLinkReference()
	previous, err := links.ListForExternalRef(ctx, db.PersonalTodoLinkKind, source.ID, &role)
	if err != nil {
		return result, false, err
	}
	for _, link := range previous {
		if link.TaskID == source.ID {
			continue
		}
		result.TaskID = assistantwire.TaskID(link.TaskID)
		return result, false, refreshPersonalTodoLinkMaterials(ctx, links, link, result.MaterialReceipts)
	}
	if task.ID == "" {
		result.TaskID = assistantwire.TaskID(source.ID)
		for _, link := range previous {
			return result, false, refreshPersonalTodoLinkMaterials(ctx, links, link, result.MaterialReceipts)
		}
		if len(result.MaterialReceipts) == 0 {
			return result, false, nil
		}
		return result, false, createPersonalTodoTaskLink(ctx, links, source.ID, source, result.MaterialReceipts)
	}
	if err := createDelegatedPersonalTodo(ctx, tx, links, source, task, result.MaterialReceipts); err != nil {
		return result, false, err
	}
	for _, link := range previous {
		if err := links.DeleteLink(ctx, source.ID, link.ID); err != nil {
			return result, false, err
		}
	}
	result.TaskID = assistantwire.TaskID(task.ID)
	return result, true, nil
}

func createPersonalTodoTaskLink(ctx context.Context, links db.TaskLinkStore, sourceID string, task *db.TodoRow, receipts []modapi.PersonalTodoMaterialReceipt) error {
	link := db.TaskLinkRow{
		ID: "link_" + randomTaskID(), TaskID: task.ID, Kind: db.PersonalTodoLinkKind, ExternalRef: sourceID,
		TaskLinkAttributes: db.TaskLinkAttributes{Role: db.TaskLinkReference()}, CreatedAt: task.CreatedAt, UpdatedAt: task.CreatedAt,
	}
	if _, err := personalTodoLinkMaterials(&link, receipts); err != nil {
		return err
	}
	_, err := links.CreateLink(ctx, link)
	return err
}

func createDelegatedPersonalTodo(ctx context.Context, tx pgx.Tx, links db.TaskLinkStore, source, task *db.TodoRow, receipts []modapi.PersonalTodoMaterialReceipt) error {
	task.Title, task.Notes = source.Title, source.Notes
	task.OwnerRequested, task.OwnerPriorityOverride = source.OwnerRequested, source.OwnerPriorityOverride
	if err := db.CreateTodoTx(ctx, tx, *task); err != nil {
		return err
	}
	return createPersonalTodoTaskLink(ctx, links, source.ID, task, receipts)
}

func refreshPersonalTodoLinkMaterials(ctx context.Context, links db.TaskLinkStore, link db.TaskLinkRow, receipts []modapi.PersonalTodoMaterialReceipt) error {
	changed, err := personalTodoLinkMaterials(&link, receipts)
	if err != nil || !changed {
		return err
	}
	_, err = links.UpdateLink(ctx, link.TaskID, link.ID, link.TaskLinkAttributes, time.Now().UTC())
	return err
}
