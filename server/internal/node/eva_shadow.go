package node

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/nwverse/persona/server/internal/prompts"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/transcript"
)

// evaShadowMeta: tests turn the shadow metadata off to compare what a send writes with and without it.
var evaShadowMeta = true

// evaPayloadSHA (PERSONA_EVA_PAYLOAD_SHA=1, read once): log the sha256 of what each send path actually sends, for the
// Phase 0a byte-equality recording (off vs shadow over the same messages). Off by default; never logs the text.
var evaPayloadSHA = sync.OnceValue(func() bool { return os.Getenv("PERSONA_EVA_PAYLOAD_SHA") == "1" })

func (n *Node) evaPayloadDigest(path, id string, parts ...any) {
	if !evaPayloadSHA() {
		return
	}
	b, err := json.Marshal(parts)
	if err != nil {
		return
	}
	n.logger.Printf("eva payload %s %s sha256=%x", path, short(id), sha256.Sum256(b))
}

// Eva shadow metadata on the node side (assistant/eva_shadow.go, Eva × Persona Phase 0a "v3.1" #3/#5): what the hub's
// shadow worker needs and the node alone knows, kept in memory only and never part of any prompt.
//   - seq: a per-session counter of assistant.context asks (not persisted; ≤ evaSeqMax sessions, reset beyond)
//   - foreground: turns in flight on this node — busy headless assistant processes plus Claude Code sessions between
//     a UserPromptSubmit and its Stop hook (≤ evaHookTurnsMax, each forgotten after evaHookTurnTTL) — and when the
//     last one started. Every assistant.context carries the count; ONE reporter per hub connection (evaForegroundLoop,
//     bound to Serve's ctx) sends assistant.eva_activity: at once on a start (coalesced: starts while a report is
//     going out make one more report), when the count changes (checked every evaFgPollEvery), and as a heartbeat
//     every evaFgHeartbeat. Reports carry this process's boot id and a sequence number; the hub ignores an overtaken
//     one and treats a machine it has not heard from for 3 heartbeats as unknown (selector not allowed). `reported`
//     moves only after the hub answered; a failed report is retried after evaFgRetry. A lost report only makes the
//     shadow wait or skip; it never changes a send.
const (
	evaActivityMethod = "assistant.eva_activity"
	evaSeqMax         = 4096
	evaHookTurnsMax   = 256
	evaHookTurnTTL    = 10 * time.Minute
	evaReportTimeout  = 2 * time.Second
)

// the reporter's cadence (vars: tests shorten them)
var (
	evaFgPollEvery  = 2 * time.Second
	evaFgHeartbeat  = 10 * time.Second
	evaFgRetry      = 10 * time.Second
	evaReportMethod = evaActivityMethod
)

type evaShadowNode struct {
	mu           sync.Mutex
	seq          map[string]uint64
	hookTurns    map[string]time.Time
	lastStartAt  time.Time
	reported     int       // in-flight count the hub last acknowledged
	reportedAt   time.Time // when (zero: never)
	cached       int       // in-flight count as the reporter last counted it: what assistant.context asks carry (no locks there)
	startPending bool      // a start not yet reported
	reportSeq    uint64
	nextTry      time.Time // after a failed report
	bootOnce     sync.Once
	boot         string
	kickOnce     sync.Once
	kick         chan struct{} // cap 1: coalesces starts into one report
}

func (e *evaShadowNode) kicker() chan struct{} {
	e.kickOnce.Do(func() { e.kick = make(chan struct{}, 1) })
	return e.kick
}

func (e *evaShadowNode) bootID() string {
	e.bootOnce.Do(func() {
		var b [8]byte
		_, _ = rand.Read(b[:])
		e.boot = hex.EncodeToString(b[:])
	})
	return e.boot
}

// evaContextMeta adds the shadow metadata to an assistant.context ask's params (query is the turn's text).
func (n *Node) evaContextMeta(id, query string, params map[string]any) {
	if !evaShadowMeta {
		return
	}
	e := &n.eva
	e.mu.Lock()
	if e.seq == nil {
		e.seq = map[string]uint64{}
	}
	if _, ok := e.seq[id]; !ok && len(e.seq) >= evaSeqMax {
		e.seq = map[string]uint64{}
	}
	e.seq[id]++
	seq := e.seq[id]
	last, inFlight := e.lastStartAt, e.cached
	e.mu.Unlock()
	params["seq"] = seq
	if query != "" {
		params["source"] = evaPromptSource(query)
	}
	// the reporter's count (≤ evaFgPollEvery old): this path takes no process or node lock
	params["fg_in_flight"] = inFlight
	if !last.IsZero() {
		params["fg_last_start_ms"] = max(1, time.Since(last).Milliseconds())
	}
}

func evaPromptSource(prompt string) string {
	if inner, ok := transcript.WholePaste(prompt); ok {
		prompt = inner
	}
	if src := prompts.ItemSource(proto.Item{Role: "user", Kind: proto.KindText, Text: prompt}); src != nil && src.Kind != "" {
		return src.Kind
	}
	if strings.Contains(prompt, "<task-notification>") {
		return "notification"
	}
	if prompts.IsSideConversation(prompt) {
		return proto.SourceSideConversation
	}
	return "user"
}

// evaInFlight counts this node's foreground turns now. Locks: n.mu, then each process's own lock, one at a time.
func (n *Node) evaInFlight(now time.Time) int {
	n.mu.Lock()
	procs := make([]*assistantProc, 0, n.processes.Count())
	for _, p := range n.processes.Active() {
		procs = append(procs, p)
	}
	n.mu.Unlock()
	count := 0
	for _, p := range procs {
		p.mu.Lock()
		if p.busy {
			count++
		}
		p.mu.Unlock()
	}
	e := &n.eva
	e.mu.Lock()
	for id, at := range e.hookTurns {
		if now.Sub(at) >= evaHookTurnTTL {
			delete(e.hookTurns, id)
			continue
		}
		count++
	}
	e.mu.Unlock()
	return count
}

// evaForegroundStarted notes a foreground turn starting (a send delivered, or a UserPromptSubmit hook) and wakes the
// reporter: no goroutine, no waiting (a full kick channel means a report is already due).
func (n *Node) evaForegroundStarted() {
	if !evaShadowMeta {
		return
	}
	e := &n.eva
	e.mu.Lock()
	e.lastStartAt = time.Now()
	e.startPending = true
	e.mu.Unlock()
	select {
	case e.kicker() <- struct{}{}:
	default:
	}
}

// evaHookTurn tracks a hook-reported Claude Code turn (recordHookTurn).
func (n *Node) evaHookTurn(session, event string, now time.Time) {
	e := &n.eva
	switch event {
	case "UserPromptSubmit":
		e.mu.Lock()
		if e.hookTurns == nil {
			e.hookTurns = map[string]time.Time{}
		}
		if _, ok := e.hookTurns[session]; ok || len(e.hookTurns) < evaHookTurnsMax {
			e.hookTurns[session] = now
		}
		e.mu.Unlock()
		n.evaForegroundStarted()
	case "Stop":
		e.mu.Lock()
		delete(e.hookTurns, session)
		e.mu.Unlock()
	}
}

// evaForegroundLoop is the one reporter of a hub connection; it ends with ctx (Serve's). Every report it sends is
// bounded by evaReportTimeout and by ctx.
func (n *Node) evaForegroundLoop(ctx context.Context, peer evaPeer) {
	if !evaShadowMeta || peer == nil {
		return
	}
	e := &n.eva
	kick := e.kicker()
	t := time.NewTicker(evaFgPollEvery)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		case <-kick:
		}
		n.evaReportIfDue(ctx, peer, time.Now())
	}
}

// evaPeer is the part of the hub connection the reporter uses.
type evaPeer interface {
	Call(ctx context.Context, method string, params, result any) error
}

func (n *Node) evaReportIfDue(ctx context.Context, peer evaPeer, now time.Time) {
	count := n.evaInFlight(now)
	e := &n.eva
	e.mu.Lock()
	e.cached = count
	started := e.startPending
	due := started || e.reportedAt.IsZero() || count != e.reported || now.Sub(e.reportedAt) >= evaFgHeartbeat
	if !due || (!started && now.Before(e.nextTry)) {
		e.mu.Unlock()
		return
	}
	e.startPending = false
	e.reportSeq++
	seq := e.reportSeq
	ago := int64(-1)
	if !e.lastStartAt.IsZero() {
		ago = now.Sub(e.lastStartAt).Milliseconds()
	}
	e.mu.Unlock()
	rctx, cancel := context.WithTimeout(ctx, evaReportTimeout)
	// an older hub answers an unknown method with an error: retried only after evaFgRetry
	err := peer.Call(rctx, evaReportMethod, map[string]any{"in_flight": count, "last_start_ms_ago": ago, "started": started, "boot": e.bootID(), "seq": seq}, nil)
	cancel()
	e.mu.Lock()
	defer e.mu.Unlock()
	if err != nil {
		e.nextTry = now.Add(evaFgRetry)
		return
	}
	e.reported, e.reportedAt, e.nextTry = count, now, time.Time{}
}
