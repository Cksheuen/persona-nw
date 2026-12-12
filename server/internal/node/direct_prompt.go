package node

import (
	"os"
	"path/filepath"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/prompts"
)

// The manager's direct prompt profile (assistant.orchestration_policy autonomous, docs/assistant/assistant.md "Prompt
// profiles") as this node applies it to the roles directRole names: the complete supervision
// policy is kept beside the instructions (writeSupervisionReference), and their Claude process gets Claude Code's whole
// built-in tool set and bundled skills (claudeAssistantMCPFlags, assistantCompactionSettings). Hooks, MCP servers,
// allow rules, the health directory's denials, the command gate and every other conversation stay as they are. Only the
// manager says which profile a directory has: a directory it has not prepared since this node started is standard.

// promptProfileDirect is assistant.prepare's prompt_profile for the direct profile.
const promptProfileDirect = "direct"

// directBuiltinTools is --tools under the direct profile: every Claude Code built-in tool.
const directBuiltinTools = "default"

// writeSupervisionReference keeps the main conversation's complete supervision policy beside its instructions under
// the direct profile (prompts.SupervisionReferenceFile, which the supervision pointer names), and removes it otherwise.
func writeSupervisionReference(dir, profile, reference string) error {
	path := filepath.Join(dir, prompts.SupervisionReferenceFile)
	if profile == promptProfileDirect && reference != "" {
		return writeIfChanged(path, []byte(reference))
	}
	if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}

// directPrompt reports whether the manager last prepared cwd with the direct profile.
func (n *Node) directPrompt(cwd string) bool {
	key := assistantPrepareDir(cwd)
	if key == "" {
		return false
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.assistantPrepared[key].direct
}

// directRole reports whether a conversation with these marks takes the direct launch in a direct directory: the main
// conversation, or a direction leader the manager names for it (directLeader: its leaderDirectOn, which leaves out a
// scheduled task's own conversation and an Inbox conversation). An Inbox-origin leader keeps the standard launch here
// too, whatever the manager sent. Side chats, the background supervisor and task Agents keep the standard launch.
func directRole(isMain bool, role assistantwire.SupervisionRole, directLeader, inbox bool) bool {
	return isMain || (role == assistantwire.SupervisionRoleLeader && directLeader && !inbox)
}
