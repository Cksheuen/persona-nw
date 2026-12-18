package node

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/rpc"
)

// Eva × Persona Phase 0a acceptance #6 (v3.1): both send paths — Claude's content → p.writeInput and Codex's
// cx.deliver — send byte-identical payloads with the Eva shadow metadata on and off, from the same hub answer.
func TestEvaShadowMetadataLeavesBothSendPathsByteIdentical(t *testing.T) {
	claude := func(meta bool) string {
		evaShadowMeta = meta
		t.Cleanup(func() { evaShadowMeta = true })
		n := codexTestNode(t)
		fh := withFakeHub(t, n)
		fh.mu.Lock()
		fh.context = viewErrorsAnswer
		fh.mu.Unlock()
		in := &stdinBuf{}
		p := viewErrorsClaude(t, n, in)
		if _, err := n.assistantSend(context.Background(), testThread, p.cwd, "claude", "check experiment 72538703", nil, "", ""); err != nil {
			t.Fatal(err)
		}
		for line := range strings.SplitSeq(strings.TrimSpace(in.String()), "\n") {
			if strings.Contains(line, `"type":"user"`) {
				var msg struct {
					Message json.RawMessage `json:"message"`
				}
				_ = json.Unmarshal([]byte(line), &msg)
				return string(msg.Message) // the message as sent, without the per-attempt envelope id
			}
		}
		t.Fatal("no user message written")
		return ""
	}
	codex := func(meta bool) string {
		evaShadowMeta = meta
		t.Cleanup(func() { evaShadowMeta = true })
		n := codexTestNode(t)
		fh := withFakeHub(t, n)
		fh.mu.Lock()
		fh.context = viewErrorsAnswer
		fh.mu.Unlock()
		const launcher = "cx_evashadow"
		probeCache.Lock()
		probeCache.at[launcher], probeCache.got[launcher] = time.Now(), proto.LauncherDetail{Agent: "codex"}
		probeCache.Unlock()
		t.Cleanup(func() {
			probeCache.Lock()
			delete(probeCache.at, launcher)
			probeCache.Unlock()
		})
		cwd := t.TempDir()
		p, c, f := newFakeCodex(t, n, cwd)
		p.launcher = launcher
		p.fingerprint = n.executionFingerprint(launcher, modelExecution{})
		f.results["thread/start"] = map[string]any{"thread": map[string]any{"id": testThread}}
		if err := c.start(context.Background(), "", cwd, false); err != nil {
			t.Fatal(err)
		}
		n.mu.Lock()
		n.processes.Register(testThread, "", p)
		n.mu.Unlock()
		n.state.put(testThread, sessionState{Launcher: launcher, Cwd: cwd, StartedAt: time.Now().UTC()})
		f.mu.Lock()
		f.results["turn/start"] = map[string]any{"turn": map[string]any{"id": "turn-1", "status": "inProgress"}}
		f.mu.Unlock()
		if _, err := n.assistantSend(context.Background(), testThread, cwd, launcher, "check experiment 72538703", nil, "", ""); err != nil {
			t.Fatal(err)
		}
		ts := f.sent("turn/start")
		var turn struct {
			Input json.RawMessage `json:"input"`
		}
		_ = json.Unmarshal(ts[len(ts)-1].Params, &turn)
		return string(turn.Input)
	}
	if off, on := claude(false), claude(true); off != on || off == "" {
		t.Fatalf("Claude write_input differs with the shadow metadata:\noff %s\non  %s", off, on)
	}
	if off, on := codex(false), codex(true); off != on || off == "" {
		t.Fatalf("Codex deliver differs with the shadow metadata:\noff %s\non  %s", off, on)
	}
}

// assistant.context carries source, seq (per session, counting) and the foreground fields; the query is unchanged.
func TestEvaShadowMetadataOnAssistantContext(t *testing.T) {
	n := codexTestNode(t)
	ctx, cancel := context.WithCancel(context.Background())
	n2hR, n2hW := io.Pipe()
	h2nR, h2nW := io.Pipe()
	peer := rpc.New("n", n2hW)
	hub := rpc.New("h", h2nW)
	n.peer = peer
	var mu sync.Mutex
	var calls []map[string]any
	var activity []map[string]any
	hub.OnRequest = func(_ context.Context, method string, raw json.RawMessage) (any, error) {
		var body map[string]any
		_ = json.Unmarshal(raw, &body)
		mu.Lock()
		defer mu.Unlock()
		switch method {
		case "assistant.context":
			calls = append(calls, body)
			return map[string]any{"text": "- 现在：测试时间"}, nil
		case evaActivityMethod:
			activity = append(activity, body)
		}
		return map[string]any{}, nil
	}
	go peer.Serve(ctx, h2nR)
	go hub.Serve(ctx, n2hR)
	t.Cleanup(func() {
		cancel()
		_ = n2hW.Close()
		_ = h2nW.Close()
		_ = n2hR.Close()
		_ = h2nR.Close()
	})
	go n.evaForegroundLoop(ctx, peer)
	_ = n.assistantContextForCwd("s1", "/tmp", "继续")
	_ = n.assistantContextForCwd("s1", "/tmp", "<task-notification>done</task-notification>")
	n.evaForegroundStarted()
	waitFor(t, "the activity report", func() bool { mu.Lock(); defer mu.Unlock(); return len(activity) > 0 })
	mu.Lock()
	defer mu.Unlock()
	if len(calls) != 2 || calls[0]["query"] != "继续" || calls[0]["source"] != "user" || calls[1]["source"] != "notification" {
		t.Fatalf("calls %v", calls)
	}
	if calls[0]["seq"] != float64(1) || calls[1]["seq"] != float64(2) {
		t.Fatalf("seq %v %v", calls[0]["seq"], calls[1]["seq"])
	}
	if _, ok := calls[0]["fg_in_flight"]; !ok {
		t.Fatalf("no fg_in_flight: %v", calls[0])
	}
	if activity[0]["started"] != true {
		t.Fatalf("activity %v", activity[0])
	}
}

// A hook-reported Claude Code turn counts as foreground until its Stop.
func TestEvaShadowHookTurnsCountAsForeground(t *testing.T) {
	n := codexTestNode(t)
	now := time.Now()
	n.evaHookTurn("term-1", "UserPromptSubmit", now)
	if got := n.evaInFlight(now); got != 1 {
		t.Fatalf("in flight %d", got)
	}
	n.evaHookTurn("term-1", "Stop", now)
	if got := n.evaInFlight(now); got != 0 {
		t.Fatalf("in flight after Stop %d", got)
	}
	n.evaHookTurn("term-2", "UserPromptSubmit", now)
	if got := n.evaInFlight(now.Add(evaHookTurnTTL)); got != 0 {
		t.Fatalf("a turn with no Stop must expire: %d", got)
	}
}

type fakeEvaPeer struct {
	mu    sync.Mutex
	fail  bool
	calls []map[string]any
}

func (f *fakeEvaPeer) Call(_ context.Context, method string, params, _ any) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, params.(map[string]any))
	if f.fail {
		return errors.New("hub away")
	}
	return nil
}

func (f *fakeEvaPeer) n() int { f.mu.Lock(); defer f.mu.Unlock(); return len(f.calls) }

// Phase 0a fixes #3/#9: one reporter per connection; `reported` moves only after the hub answered (a failed report is
// retried, not forgotten); a heartbeat repeats the state; every report carries boot + an increasing seq; starts
// coalesce; the loop ends with its ctx.
func TestEvaShadowReporterRetriesHeartbeatsAndStops(t *testing.T) {
	n := codexTestNode(t)
	f := &fakeEvaPeer{fail: true}
	now := time.Now()
	n.evaHookTurn("term-1", "UserPromptSubmit", now) // count 1, start pending
	n.evaReportIfDue(context.Background(), f, now)
	if f.n() != 1 || n.eva.reported != 0 || !n.eva.reportedAt.IsZero() {
		t.Fatalf("a failed report moved `reported`: calls %d reported %d", f.n(), n.eva.reported)
	}
	n.evaReportIfDue(context.Background(), f, now.Add(time.Second)) // within evaFgRetry: no hammering
	if f.n() != 1 {
		t.Fatalf("retried before evaFgRetry: %d calls", f.n())
	}
	f.mu.Lock()
	f.fail = false
	f.mu.Unlock()
	n.evaReportIfDue(context.Background(), f, now.Add(evaFgRetry))
	if f.n() != 2 || n.eva.reported != 1 {
		t.Fatalf("not retried after the failure: calls %d reported %d", f.n(), n.eva.reported)
	}
	n.evaReportIfDue(context.Background(), f, now.Add(evaFgRetry+time.Second)) // nothing changed, no heartbeat due
	if f.n() != 2 {
		t.Fatalf("reported without a change or heartbeat: %d", f.n())
	}
	n.evaReportIfDue(context.Background(), f, now.Add(evaFgRetry+evaFgHeartbeat)) // heartbeat
	if f.n() != 3 {
		t.Fatalf("no heartbeat: %d", f.n())
	}
	f.mu.Lock()
	first, last := f.calls[0], f.calls[2]
	f.mu.Unlock()
	if first["boot"] == "" || first["boot"] != last["boot"] || last["seq"].(uint64) <= first["seq"].(uint64) || first["started"] != true || last["in_flight"] != 1 {
		t.Fatalf("reports %v … %v", first, last)
	}
	// the loop: many starts coalesce into few reports; cancelling ctx ends it
	evaFgPollEvery = time.Hour
	t.Cleanup(func() { evaFgPollEvery = 2 * time.Second })
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	before := f.n()
	go func() { n.evaForegroundLoop(ctx, f); close(done) }()
	for range 200 {
		n.evaForegroundStarted()
	}
	waitFor(t, "a start report", func() bool { return f.n() > before })
	time.Sleep(50 * time.Millisecond)
	if got := f.n() - before; got > 50 {
		t.Fatalf("200 starts made %d reports: not coalesced", got)
	}
	cancel()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("the reporter outlived its ctx")
	}
}
