package schedule

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/assistant/models"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/kb"
	"github.com/nwverse/persona/server/internal/proto"
)

// routineTierFixture is the root's (testkit_schedule_test.go), whose TestRoutineTierOnCreate keeps it there: one
// computer with launchers alpha and beta, Main chat on alpha, and two profiles. Economy (in use) has only core, on
// alpha; performance has core on beta and deep. The root's fixture also kept the hub's hello free of the fake model
// (ownModels), which nothing here reads.
func routineTierFixture(t *testing.T) (*Component, *hubST) {
	t.Helper()
	f := newFakeHubST().withMachine()
	f.launcherList = []proto.Launcher{{Name: "alpha", Source: "zshrc", Agent: "claude"}, {Name: "beta", Source: "zshrc", Agent: "claude"}}
	s := newTestServiceST(t, f)
	setTasks(s)
	efforts := []string{"low", "medium", "high", "xhigh", "max"}
	f.answerNode(assistantwire.DeviceLaunchersModels, func(string, json.RawMessage) (any, error) {
		return proto.LauncherModels{Agent: "claude", Models: []proto.AgentModel{
			{ID: "default", Resolved: "m-default", Default: true, Efforts: efforts},
			{ID: "m-fast", Efforts: efforts},
			{ID: "m-deep", Efforts: efforts},
		}}, nil
	})
	setModel(t, s, "assistant", assistantwire.ModelBinding{Provider: "launcher.alpha", Model: "m-fast", Effort: "low"})
	putTierProfiles(t, s, "economy",
		map[string]models.ModelTier{"core": {Launcher: "alpha", Model: "m-fast", Effort: "medium"}},
		map[string]models.ModelTier{"core": {Launcher: "beta", Model: "m-deep", Effort: "high"}, "deep": {Launcher: "beta", Effort: "xhigh"}})
	return s, f
}

// putTierProfiles is the root's (testkit_models_test.go): two profiles (economy in use, unless active says otherwise)
// stored as a hub that has used them has.
func putTierProfiles(t *testing.T, s *Component, active string, economy, performance map[string]models.ModelTier) {
	t.Helper()
	ctx := context.Background()
	ps := models.ModelProfiles{Revision: 1, Profiles: []models.ModelProfile{
		{ID: "economy", Name: "Economy", Tiers: economy},
		{ID: "performance", Name: "Performance", Tiers: performance},
	}}
	if err := s.host.Store().PutSetting(ctx, models.ModelProfilesKey, ps); err != nil {
		t.Fatal(err)
	}
	if err := s.host.Store().PutSetting(ctx, models.ModelProfileStateKey, models.ModelProfileState{Active: active}); err != nil {
		t.Fatal(err)
	}
}

func TestScheduleTierWithUnreadableLauncherCatalog(t *testing.T) {
	s, f := routineTierFixture(t)
	f.answerNode(assistantwire.DeviceLaunchersList, func(string, json.RawMessage) (any, error) {
		return map[string]any{}, nil
	})
	ctx := models.WithLauncherRefresh(t.Context())
	if _, err := s.ResolveTaskTier(ctx, "core", "server", true); err == nil || !strings.Contains(err.Error(), "core") {
		t.Fatalf("binding a new tier without a launcher catalog: %v", err)
	}
	if got, err := s.TaskTierBinding(ctx, "core", "server"); err != nil || got.Provider != "launcher.alpha" {
		t.Fatalf("running the saved tier with temporarily unavailable discovery: %+v, %v", got, err)
	}
}

func TestTraexAssistantLauncherScope(t *testing.T) {
	s, _ := routineTierFixture(t)
	for _, tc := range []struct {
		id            string
		capable, want bool
	}{
		{"assistant", true, true}, {"schedule", true, true}, {"task.report", true, true},
		{"assistant", false, false}, {models.PurposeAgent, false, true}, {kb.PurposeMeetingRoom, true, false}, {models.PurposeLarkAgent, true, false},
	} {
		p := models.ModelPurpose{ID: tc.id, Kind: "launcher", MachineID: "server"}
		l := assistantwire.ConfiguredLauncher{Launcher: proto.Launcher{Name: "traex", Agent: "traex", Source: "zshrc", Assistant: tc.capable}}
		if got := s.host.Models().ModelLauncherCompatible(p, l, nil); got != tc.want {
			t.Errorf("%s capable=%v: got %v", tc.id, tc.capable, got)
		}
	}
}
