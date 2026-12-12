package prompts

// The direct prompt profile (docs/assistant/assistant.md "Prompt profiles"): under assistant.orchestration_policy =
// autonomous, unless assistant.prompt_direct is stored false, Persona is only the medium between the main
// conversation's model and the owner's devices and data. The main conversation gets a minimal instruction file
// (assistant/direct_claude_md), a short supervision pointer in place of its role policy (assistant/supervision_pointer,
// the complete policy written beside it as SupervisionReferenceFile), and a per-turn context that keeps only the time,
// the conversation marker and what needs the owner now (assistant/context_direct, assistant/snapshot_direct). The
// standard profile renders none of these.

// SupervisionReferenceFile is the file in the main conversation's directory that holds its complete supervision
// policy under the direct profile; the node writes it from assistant.prepare's supervision_reference.
const SupervisionReferenceFile = ".persona-supervision.md"

type supervisionPointer struct {
	File       string
	Autonomous bool
}

// RenderSupervisionPointer is what the direct profile's main conversation gets in its system prompt instead of the
// supervision policy p would render: where the complete policy is and the two calls every supervision turn ends with.
func RenderSupervisionPointer(p SupervisionParts) string {
	return render("assistant/supervision_pointer", supervisionPointer{File: SupervisionReferenceFile, Autonomous: p.Autonomous})
}

type snapshotDirect struct {
	Snapshot
	Language string
}

// RenderSnapshotDirect is the direct profile's per-turn snapshot of s: the time, sources that need signing in again,
// and the Agents, questions, approvals and plans waiting on the owner. Everything else is left to the tools. language
// is the owner's by its own name ("" is Chinese).
func RenderSnapshotDirect(s Snapshot, language string) string {
	return render("assistant/snapshot_direct", snapshotDirect{Snapshot: s, Language: language})
}
