package assistant

import (
	"context"

	"github.com/nwverse/persona/server/internal/assistant/models"
	"github.com/nwverse/persona/server/internal/assistantwire"
)

var _ models.SwitchAllConversationHost = modelsHost{}

// SwitchAllConversation tells Switch all models what conversation sid on machine is: its title, its role and the
// purpose whose default it follows without a model of its own.
func (h modelsHost) SwitchAllConversation(ctx context.Context, machine, sid string) (string, assistantwire.ModelConversationRole, string) {
	s, cfg := h.s, h.s.settings(ctx)
	role := assistantwire.ModelConversationRoleOther
	switch {
	case cfg.Main != "" && sid == cfg.Main:
		role = assistantwire.ModelConversationRoleMain
	case s.isLeader(ctx, sid):
		role = assistantwire.ModelConversationRoleSupervisor
	}
	return s.conversationTitle(ctx, machine, sid), role, s.conversationModelPurpose(ctx, machine, sid)
}
