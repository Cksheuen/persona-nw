package assistant

import (
	"github.com/nwverse/persona/server/internal/assistant/turnrecovery"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/proto"
)

// desyncRetryAllowed: a runtime step desync is continued once per input. retries counts the continues sent since
// (carryCounts carries it only from a desync turn, and a stop resets it: the next turn can only come from an input).
func desyncRetryAllowed(c proto.Session, retries int) bool {
	return !runtimeStepDesync(c) || retries < 1
}

// desyncCarries: a desync turn carries the continue count only from a desync turn before it, so earlier transient
// errors of another kind do not use up its one continue.
func desyncCarries(c proto.Session, lastWait string) bool {
	return !runtimeStepDesync(c) || turnrecovery.DesyncWords(lastWait)
}

func desyncStoppedLine(l i18n.Lang, errText string) string {
	return clip(oneLine(workT(l, "runtime_step_desync_stopped", i18n.Args{"error": errText})), 120)
}
