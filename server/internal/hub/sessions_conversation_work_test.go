package hub

import (
	"encoding/json"
	"testing"

	"github.com/nwverse/persona/server/internal/proto"
)

func TestRuntimeSummaryCarriesConversationWorkAndRunningSubagents(t *testing.T) {
	row := runtimeSummary(proto.Session{
		SessionID: "conversation",
		Assistant: true,
		Work:      &proto.WorkState{Running: 3, NeedsYou: 1, Failed: 2, DoneRecent: 4},
		Subagents: []proto.Subagent{{ID: "a", Running: true}, {ID: "b"}},
	})
	raw, err := json.Marshal(row)
	if err != nil {
		t.Fatal(err)
	}
	var got struct {
		Work struct {
			Running    int `json:"running"`
			NeedsYou   int `json:"needs_you"`
			Failed     int `json:"failed"`
			DoneRecent int `json:"done_recent"`
		} `json:"work"`
		RunningSubagents int `json:"running_subagents"`
	}
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatal(err)
	}
	if got.Work.Running != 3 || got.Work.NeedsYou != 1 || got.Work.Failed != 2 || got.Work.DoneRecent != 4 {
		t.Fatalf("work = %+v", got.Work)
	}
	if got.RunningSubagents != 1 {
		t.Fatalf("running_subagents = %d, want 1", got.RunningSubagents)
	}
}
