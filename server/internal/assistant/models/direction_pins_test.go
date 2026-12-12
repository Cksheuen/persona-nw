package models

import (
	"context"
	"testing"

	"github.com/nwverse/persona/server/internal/assistant/launch/launchadapt"
	"github.com/nwverse/persona/server/internal/assistantwire"
)

type pinLeadHost struct {
	*roleLaunchTestHost
	leads map[string]bool
}

func (h pinLeadHost) IsDirectionLead(_ context.Context, sid string) bool { return h.leads[sid] }

func TestResolveLaunchFollowsTheDirectionPin(t *testing.T) {
	c, h := newRoleLaunchComponent(t)
	putRoleLaunchProfile(t, h, map[string]ModelTier{"dev": {Launcher: "claude", Model: "preset-model"}})
	c.host = pinLeadHost{h, map[string]bool{"lead-1": true}}
	if err := h.MemStore().PutSetting(t.Context(), DirectionPinsKey, map[string]assistantwire.ModelDirectionPin{
		"lead-1": {Provider: "launcher.codex", Model: "pinned-model", Effort: "high"},
		"gone":   {Provider: "launcher.codex", Model: "pinned-model"},
	}); err != nil {
		t.Fatal(err)
	}
	start := func(dir string, draft assistantwire.LaunchDraftInput) assistantwire.ResolvedLaunchWire {
		t.Helper()
		draft.Machine = "box"
		resolved, _, err := c.ResolveLaunch(t.Context(), LaunchResolveReq{Draft: draft, DraftFn: launchadapt.DraftFromAgentStart, DirectionID: dir})
		if err != nil {
			t.Fatalf("start for %q: %v", dir, err)
		}
		return resolved
	}
	before := start("", assistantwire.LaunchDraftInput{})
	if got := start("lead-1", assistantwire.LaunchDraftInput{}); got.LegacyLauncher != "codex" || got.EffectiveModel() != "pinned-model" || got.WireEffort != "high" {
		t.Fatalf("pinned start = %+v", got)
	}
	// No pin, or one left over by a conversation that is no longer a lead: the start is exactly the unpinned one.
	for _, dir := range []string{"other", "gone"} {
		if got := start(dir, assistantwire.LaunchDraftInput{}); got.LegacyLauncher != before.LegacyLauncher || got.EffectiveModel() != before.EffectiveModel() || got.Preset != before.Preset {
			t.Fatalf("start for %q = %+v, want %+v", dir, got, before)
		}
	}
	// A start that chose its own launcher keeps it.
	if got := start("lead-1", assistantwire.LaunchDraftInput{Launcher: "claude"}); got.LegacyLauncher != "claude" {
		t.Fatalf("explicit launcher = %+v", got)
	}
}
