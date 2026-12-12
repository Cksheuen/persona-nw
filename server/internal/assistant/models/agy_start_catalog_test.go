package models

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"testing"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/rpc"
)

func TestAgyPickerAndExplicitTurnsUseRuntimeIDs(t *testing.T) {
	const name, extra, current, added = "example-agy", "gemini-test-extra", "gemini-test-current", "gemini-test-added"
	ch := StoredChannel{Name: "example", Models: []proto.ChannelModel{{Canonical: extra}, {Canonical: current}}}
	alias := ch.Alias(ChannelRun{ChannelAliasName: ChannelAliasName{Name: name, Runtime: "agy"}, Protocol: proto.ProtocolGeminiNative, BaseURL: "https://gateway.example.com"})
	ctx := context.WithValue(WithLauncherPurpose(t.Context(), "assistant"), ManagedSnapshotKey{}, []StoredLauncher{alias})
	c, h, _ := modelService(t)
	h.launcherList = []proto.Launcher{{Name: "agy", Agent: "agy", Source: "builtin", Assistant: true, BuiltinCompanion: true}}
	if !c.managedChannelOffersModel(ctx, name, extra) {
		t.Fatal("fixture must advertise the gateway-only model")
	}
	var calls []bool
	var empty, failRead, failRefresh bool
	h.answerNode(assistantwire.DeviceLaunchersModels, func(_ string, raw json.RawMessage) (any, error) {
		var req struct {
			Name, Purpose string
			Refresh       bool
		}
		if err := json.Unmarshal(raw, &req); err != nil || req.Name != name || req.Purpose != "assistant" {
			t.Fatalf("catalog request %s: %v", raw, err)
		}
		calls = append(calls, req.Refresh)
		if failRead || (req.Refresh && failRefresh) {
			return nil, context.DeadlineExceeded
		}
		rows := []proto.AgentModel{{ID: current}}
		if req.Refresh {
			rows = append(rows, proto.AgentModel{ID: added})
		} else if empty {
			rows = nil
		}
		return proto.LauncherModels{Agent: "agy", Models: rows}, nil
	})
	picker, err := c.AskLauncherModels(ctx, "server", name, false)
	if err != nil || len(picker.Models) != 1 || picker.Models[0].ID != current || picker.ModelPolicy != proto.ModelPolicyFixed {
		t.Fatalf("picker: %+v, %v", picker, err)
	}
	for _, send := range []bool{false, true} {
		check := func(model, wire string, refuse bool, want ...bool) {
			t.Helper()
			calls = nil
			p := map[string]any{"launcher": name, "model": model, "exec": proto.ExecTurn{Spec: proto.ExecutionSpec{Runtime: "agy", Model: model}, WireModel: wire}}
			var err error
			if send {
				err = c.FinishAndCheckSendModel(ctx, "server", PurposeMain, p, true, true)
			} else {
				err = c.CheckPickedStartModel(ctx, "server", name, model, p)
			}
			if !slices.Equal(calls, want) {
				t.Fatalf("send=%v model=%q wire=%q refresh calls %v, want %v: %v", send, model, wire, calls, want, err)
			}
			if !refuse {
				if err != nil {
					t.Fatalf("send=%v model=%q wire=%q: %v", send, model, wire, err)
				}
				return
			}
			var re *rpc.Error
			if !errors.As(err, &re) || re.Code != proto.CodeModelNotOffered {
				t.Fatalf("send=%v model=%q: %v", send, model, err)
			}
			var data struct {
				Available []string `json:"available_models"`
				Delivered string
			}
			if json.Unmarshal(re.Data, &data) != nil || data.Delivered != "none" || !slices.Equal(data.Available, []string{current, added}) {
				t.Fatalf("refusal: %s", re.Data)
			}
		}
		check(current, "", false, false)
		check(extra, current, false, false)
		check(current, extra, true, false, true)
		check(extra, "", true, false, true)
		check("route/"+current, "", true, false, true)
		check(added, "", false, false, true)
		empty = true
		check(current, "", false, false, true)
		failRefresh = true
		check(current, "", false, false, true)
		empty, failRefresh = false, false
		failRead = true
		check(current, "", false, false)
		failRead = false
	}
}

func TestAssistantCatalogLeavesAgyPicksToLauncher(t *testing.T) {
	ch := proto.ChannelSupply{Name: "example", Kind: proto.ChannelManaged, Runtimes: []string{"agy", "codex"}, ModelPolicy: &proto.ModelPolicy{Mode: proto.ModelPolicyPassthrough}}
	d := ExecDecl{purpose: "assistant", Channels: map[string]proto.ChannelSupply{ch.Name: ch}}
	got := d.executionCatalog("", i18n.En)
	if len(got.Channels) != 1 || !slices.Equal(got.Channels[0].Runtimes, []string{"codex"}) || !slices.Equal(ch.Runtimes, []string{"agy", "codex"}) {
		t.Fatalf("channels: %+v, source: %+v", got.Channels, ch)
	}
}

func TestAgyEmptyCatalogAfterRefreshKeepsNoModelRefusal(t *testing.T) {
	c, h, _ := modelService(t)
	var calls []bool
	h.answerNode(assistantwire.DeviceLaunchersModels, func(_ string, raw json.RawMessage) (any, error) {
		var req struct{ Refresh bool }
		if err := json.Unmarshal(raw, &req); err != nil {
			return nil, err
		}
		calls = append(calls, req.Refresh)
		return proto.LauncherModels{Agent: "agy", Models: []proto.AgentModel{}}, nil
	})
	const model = "gemini-test-empty"
	err := c.CheckPickedStartModel(t.Context(), "server", "agy", model, map[string]any{"model": model})
	var pick *PickError
	var msg *i18n.Message
	if !errors.As(err, &pick) || pick.Status != http.StatusBadRequest || !errors.As(err, &msg) || msg.Key != "assistant-model_pick.err_no_model" {
		t.Fatalf("empty catalog should refuse model selection with HTTP 400, got %v", err)
	}
	if !slices.Equal(calls, []bool{false, true}) {
		t.Fatalf("refresh flags = %v, want [false true]", calls)
	}
}
