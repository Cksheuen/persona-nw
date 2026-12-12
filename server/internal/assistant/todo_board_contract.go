package assistant

import (
	"cmp"
	"context"
	"slices"

	"github.com/nwverse/persona/server/internal/assistant/repository"
	"github.com/nwverse/persona/server/internal/assistant/task/workspace"
	"github.com/nwverse/persona/server/internal/assistant/todo/projection"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/wireids"
)

func (s *Service) todoBoardOf(ctx context.Context, rows []listedTodo, p todoProjection, directions map[string]string, options todoBoardOptions) *assistantwire.TodoBoardProjection {
	board := projectTodoBoard(rows, directions, options)
	board.ProjectGroups = boardProjectGroups(rows, p.repos, s.todoProjectTitles(ctx, p.facts))
	board.PendingDecisions = s.pendingBoardDecisions(ctx, rows)
	return board
}

func boardProjectGroups(list []listedTodo, repos map[string][]repository.TaskRepository, titles map[string]string) []assistantwire.TodoBoardProjectGroup {
	return workspace.ProjectGroups(listedBoardRows(list), repos, titles)
}

func (s *Service) pendingBoardDecisions(ctx context.Context, rows []listedTodo) []assistantwire.TodoPendingDecision {
	out := make([]assistantwire.TodoPendingDecision, 0)
	for i := range rows {
		row := &rows[i]
		if row.decisionHidden() || !batchDecisionCandidate(row.Todo, row.Ask) {
			continue
		}
		round, err := s.askRound(ctx, row.ID, row.Ask.AskedAt.Format(timeKeyLayout))
		if err != nil {
			rejectTodoListCache(ctx)
		}
		if err != nil || round == nil {
			continue
		}
		out = append(out, assistantwire.TodoPendingDecision{
			TodoID: wireids.TodoID(row.ID), AskID: assistantwire.TodoAskID(projection.DecisionAskID(round.AskedAt)),
			AskedAt: round.AskedAt, Ask: row.Ask.TodoDecisionAsk,
		})
	}
	slices.SortFunc(out, func(a, b assistantwire.TodoPendingDecision) int {
		return cmp.Or(a.AskedAt.Compare(b.AskedAt), cmp.Compare(a.TodoID, b.TodoID))
	})
	return out
}
