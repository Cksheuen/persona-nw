package evawatch

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"testing"
	"time"
)

// memSettingStore is the durable SettingStore double: JSON round-trip like the
// real settings KV, so restart persistence is exercised for real.
type memSettingStore struct {
	mu sync.Mutex
	m  map[string]json.RawMessage
}

func newMemStore() *memSettingStore { return &memSettingStore{m: map[string]json.RawMessage{}} }

func (s *memSettingStore) Setting(_ context.Context, key string, out any) (bool, error) {
	s.mu.Lock()
	raw, ok := s.m[key]
	s.mu.Unlock()
	if !ok {
		return false, nil
	}
	if err := json.Unmarshal(raw, out); err != nil {
		return false, err
	}
	return true, nil
}

func (s *memSettingStore) PutSetting(_ context.Context, key string, v any) error {
	raw, err := json.Marshal(v)
	if err != nil {
		return err
	}
	s.mu.Lock()
	s.m[key] = raw
	s.mu.Unlock()
	return nil
}

func testNotice(id string, at time.Time) Notice {
	runID := id
	if _, rid, ok := strings.Cut(id, ":"); ok {
		runID = rid
	}
	return Notice{id: id, runID: runID, kind: KindFailed, severity: SeverityHigh, name: "run-" + runID, at: at}
}

// testRunNotice builds a high notice of an explicit kind for one run id.
func testRunNotice(kind, runID string, at time.Time) Notice {
	return Notice{id: idFor(kind, runID), runID: runID, kind: kind, severity: SeverityHigh, name: "run-" + runID, at: at}
}

func TestGateOncePerIDAndRestart(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC)
	st := newMemStore()
	g := NewGate(func() time.Time { return now })

	n := testNotice("run_failed:r1", now.Add(-time.Minute))
	push, dropped := g.Plan([]Notice{n}, now)
	if len(push) != 1 || len(dropped) != 0 {
		t.Fatalf("first plan: push=%d dropped=%d", len(push), len(dropped))
	}
	if push[0].ID() != "eva:run_failed:r1" {
		t.Fatalf("singleton group id = %q", push[0].ID())
	}
	g.CommitPushed(push[0], now)
	if err := g.Save(ctx, st); err != nil {
		t.Fatal(err)
	}

	// A fresh gate backed by the same store (a process restart) must not push again.
	g2 := NewGate(func() time.Time { return now })
	if err := g2.Load(ctx, st); err != nil {
		t.Fatal(err)
	}
	push2, _ := g2.Plan([]Notice{n}, now)
	if len(push2) != 0 {
		t.Fatalf("restart re-pushed %d groups", len(push2))
	}
	if r, ok := g2.Seen("run_failed:r1"); !ok || !r.Pushed {
		t.Fatalf("receipt not restored: %+v ok=%v", r, ok)
	}
}

func TestGatePlanIsReadOnlyUntilCommit(t *testing.T) {
	now := time.Now()
	g := NewGate(time.Now)
	n := testNotice("run_failed:r1", now)
	p1, _ := g.Plan([]Notice{n}, now)
	p2, _ := g.Plan([]Notice{n}, now)
	if len(p1) != 1 || len(p2) != 1 {
		t.Fatal("Plan must not settle ids before commit")
	}
}

func TestGateCoalesceWithinTenMinutes(t *testing.T) {
	now := time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC)
	cases := []struct {
		gap     time.Duration
		groups  int
		notices int
	}{
		{5 * time.Minute, 1, 2},
		{10 * time.Minute, 1, 2}, // exactly the gap stays together
		{10*time.Minute + time.Second, 2, 1},
		{11 * time.Minute, 2, 1},
	}
	for _, tc := range cases {
		t.Run(tc.gap.String(), func(t *testing.T) {
			g := NewGate(time.Now)
			ns := []Notice{
				testNotice("run_failed:a", now.Add(-tc.gap)),
				testNotice("run_failed:b", now),
			}
			push, _ := g.Plan(ns, now)
			if len(push) != tc.groups {
				t.Fatalf("groups=%d want %d", len(push), tc.groups)
			}
			if tc.groups == 1 && len(push[0].Notices()) != tc.notices {
				t.Fatalf("group held %d notices", len(push[0].Notices()))
			}
			if tc.groups == 1 {
				if !strings.HasPrefix(push[0].ID(), "eva:group:") {
					t.Fatalf("multi group id = %q want eva:group: prefix", push[0].ID())
				}
				if len(push[0].ID()) != len("eva:group:")+12 {
					t.Fatalf("group hash should be 12 hex chars (6 bytes), got %q", push[0].ID())
				}
			}
		})
	}
}

func TestGateHourlyCapFour(t *testing.T) {
	now := time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC)
	g := NewGate(time.Now)
	var ns []Notice
	for i := range 5 {
		// >10 min apart so each is its own group; newest first ordering is irrelevant.
		ns = append(ns, testNotice("run_failed:"+string(rune('a'+i)), now.Add(-time.Duration(5-i)*11*time.Minute)))
	}
	push, dropped := g.Plan(ns, now)
	if len(push) != HourlyCap || len(dropped) != 5-HourlyCap {
		t.Fatalf("push=%d dropped=%d want 4/1", len(push), len(dropped))
	}
	// Capped groups are recorded suppressed and never retried.
	g.CommitSuppressed(dropped, now)
	for _, grp := range dropped {
		for _, n := range grp.Notices() {
			if r, ok := g.Seen(n.ID()); !ok || r.Pushed {
				t.Fatalf("capped id %s not marked suppressed: %+v", n.ID(), r)
			}
		}
	}
	// Successful delivery settles the pushed groups too.
	for _, grp := range push {
		g.CommitPushed(grp, now)
	}
	pushAgain, droppedAgain := g.Plan(ns, now)
	if len(pushAgain) != 0 || len(droppedAgain) != 0 {
		t.Fatalf("settled ids retried: push=%d dropped=%d", len(pushAgain), len(droppedAgain))
	}
}

func TestGateDailyCapTwelve(t *testing.T) {
	now := time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC)
	g := NewGate(time.Now)
	// Twelve pushes from five hours ago: outside the rolling hour but inside the day.
	for i := range DailyCap {
		g.st.Times = append(g.st.Times, now.Add(-5*time.Hour+time.Duration(i)*time.Minute))
	}
	push, dropped := g.Plan([]Notice{testNotice("run_failed:new", now)}, now)
	if len(push) != 0 || len(dropped) != 1 {
		t.Fatalf("daily cap: push=%d dropped=%d want 0/1", len(push), len(dropped))
	}
}

func TestGateHourWindowRolls(t *testing.T) {
	now := time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC)
	g := NewGate(time.Now)
	// Four pushes just over an hour ago have aged out of the hour window.
	for i := range HourlyCap {
		g.st.Times = append(g.st.Times, now.Add(-61*time.Minute+time.Duration(i)*time.Minute))
	}
	push, _ := g.Plan([]Notice{testNotice("run_failed:new", now)}, now)
	if len(push) != 1 {
		t.Fatalf("hour window should have rolled: %d push", len(push))
	}
}

func TestGatePrunesOldReceipts(t *testing.T) {
	now := time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC)
	g := NewGate(time.Now)
	g.st.Seen = map[string]receipt{
		"old": {At: now.Add(-gatePruneAge - time.Hour), Pushed: true},
		"new": {At: now.Add(-time.Hour), Pushed: true},
	}
	g.pruneLocked(now)
	if _, ok := g.st.Seen["old"]; ok {
		t.Fatal("receipt older than 7 days should be pruned")
	}
	if _, ok := g.st.Seen["new"]; !ok {
		t.Fatal("recent receipt should survive")
	}
}

// s3-18 low #2: a stall re-derived every tick while its run stays running
// must keep its old receipt past the 7 d prune. Otherwise Plan treats it as
// fresh and re-pushes. The receipt is pruned only once the id leaves the
// current derivation (the run ended).
func TestGatePruneKeepsReceiptForLiveNotice(t *testing.T) {
	now := time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC)
	old := now.Add(-gatePruneAge - time.Hour)
	g := NewGate(time.Now)
	stall := testRunNotice(KindStalled, "r1", now)
	g.st.Seen = map[string]receipt{
		idFor(KindStalled, "r1"): {At: old, Pushed: true, RunID: "r1"},
		"run_failed:gone":        {At: old, Pushed: true, RunID: "gone"},
	}

	// Plan derives the still-running stall: its receipt is protected from the
	// age cut and settles the notice, so nothing is pushed.
	push, dropped := g.Plan([]Notice{stall}, now)
	if len(push) != 0 || len(dropped) != 0 {
		t.Fatalf("live stall must stay settled: push=%d dropped=%d", len(push), len(dropped))
	}
	if r, ok := g.Seen(idFor(KindStalled, "r1")); !ok || !r.At.Equal(old) {
		t.Fatalf("live stall receipt must survive with original At: %+v ok=%v", r, ok)
	}
	if _, ok := g.Seen("run_failed:gone"); ok {
		t.Fatal("an absent old receipt must still be pruned")
	}

	// The tick's no-op suppression commit re-prunes with the same live set and
	// must not delete the protected receipt.
	g.CommitSuppressed(nil, now)
	if _, ok := g.Seen(idFor(KindStalled, "r1")); !ok {
		t.Fatal("CommitSuppressed must honor the current Plan's live set")
	}

	// Next tick the run ended: no candidate carries the stall id, so the age
	// cut applies and the old receipt goes away.
	g.Plan(nil, now.Add(time.Minute))
	if _, ok := g.Seen(idFor(KindStalled, "r1")); ok {
		t.Fatal("receipt absent from the derivation must be pruned by age as before")
	}
}

// s3-18 low #2 cap path: a live receipt is evicted only after every absent
// receipt has been dropped; the hard cap still bounds the book.
func TestGateCapPrefersNonLiveReceipts(t *testing.T) {
	now := time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC)
	g := NewGate(time.Now)
	live := testRunNotice(KindStalled, "live", now)
	// The live receipt is also the oldest (8 d), exactly the cap victim the
	// pre-fix ordering would have evicted first.
	g.st.Seen = map[string]receipt{
		idFor(KindStalled, "live"): {At: now.Add(-8 * 24 * time.Hour), Pushed: true, RunID: "live"},
	}
	for i := range gateCap {
		id := "run_failed:old" + string(rune('a'+i%26)) + string(rune('a'+(i/26)%26)) + string(rune('a'+i/676))
		g.st.Seen[id] = receipt{At: now.Add(-time.Duration(i+1) * time.Minute), Pushed: true, RunID: id}
	}
	g.liveKeys = receiptKeySet([]Notice{live})
	g.pruneLocked(now)
	if len(g.st.Seen) != gateCap {
		t.Fatalf("cap = %d want %d", len(g.st.Seen), gateCap)
	}
	if _, ok := g.st.Seen[idFor(KindStalled, "live")]; !ok {
		t.Fatal("the live receipt must be preferred over absent ones during cap eviction")
	}
}

func TestGateOnePushPerRun(t *testing.T) {
	ctx := context.Background()
	t1 := time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC)
	st := newMemStore()
	g := NewGate(func() time.Time { return t1 })

	// The run first stalls (high), then fails a few minutes later.
	stalled := testRunNotice(KindStalled, "r1", t1.Add(-121*time.Minute))
	push, _ := g.Plan([]Notice{stalled}, t1)
	if len(push) != 1 {
		t.Fatalf("stalled plan push=%d want 1", len(push))
	}
	g.CommitPushed(push[0], t1)
	if err := g.Save(ctx, st); err != nil {
		t.Fatal(err)
	}

	failed := testRunNotice(KindFailed, "r1", t1.Add(4*time.Minute))
	if push2, dropped2 := g.Plan([]Notice{failed}, t1.Add(4*time.Minute)); len(push2) != 0 || len(dropped2) != 0 {
		t.Fatalf("run already pushed must be skipped: push=%d dropped=%d", len(push2), len(dropped2))
	}

	// The run-level settlement survives a restart via the persisted runId.
	g2 := NewGate(func() time.Time { return t1 })
	if err := g2.Load(ctx, st); err != nil {
		t.Fatal(err)
	}
	if push2, _ := g2.Plan([]Notice{failed}, t1.Add(4*time.Minute)); len(push2) != 0 {
		t.Fatalf("after restart the same run must still be skipped, got %d push", len(push2))
	}

	// A run settled only by a cap-suppressed receipt is also done.
	g3 := NewGate(time.Now)
	suppressed := testRunNotice(KindFailed, "r2", t1)
	grp := Group{id: suppressed.ID(), notices: []Notice{suppressed}, at: t1}
	g3.CommitSuppressed([]Group{grp}, t1)
	lateStall := testRunNotice(KindStalled, "r2", t1.Add(time.Minute))
	if push, dropped := g3.Plan([]Notice{lateStall}, t1.Add(time.Minute)); len(push) != 0 || len(dropped) != 0 {
		t.Fatalf("suppressed run must not re-push: push=%d dropped=%d", len(push), len(dropped))
	}
}

func TestGateCoalesceAcrossTicks(t *testing.T) {
	base := time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC)
	g := NewGate(time.Now)

	// 10:00: leading edge pushes immediately, alone.
	r1 := testRunNotice(KindFailed, "r1", base)
	push, _ := g.Plan([]Notice{r1}, base)
	if len(push) != 1 || len(push[0].Notices()) != 1 {
		t.Fatalf("leading edge: push groups=%d", len(push))
	}
	g.CommitPushed(push[0], base)

	// 10:06: a second failure inside the gap is held and not settled.
	t6 := base.Add(6 * time.Minute)
	r2 := testRunNotice(KindFailed, "r2", t6)
	if p, d := g.Plan([]Notice{r2}, t6); len(p) != 0 || len(d) != 0 {
		t.Fatalf("10:06 inside gap must be held: push=%d dropped=%d", len(p), len(d))
	}
	if _, ok := g.Seen(r2.ID()); ok {
		t.Fatal("held notice must not be settled")
	}

	// 10:09: still before the 10:10 boundary, another held notice waits too.
	t9 := base.Add(9 * time.Minute)
	r3 := testRunNotice(KindFailed, "r3", t9)
	if p, _ := g.Plan([]Notice{r2, r3}, t9); len(p) != 0 {
		t.Fatalf("10:09 still inside window: %d push", len(p))
	}

	// 10:10 (first tick at/after the boundary): held notices release as one group.
	t10 := base.Add(CoalesceGap)
	push10, dropped10 := g.Plan([]Notice{r2, r3}, t10)
	if len(dropped10) != 0 {
		t.Fatalf("release should not drop: %d", len(dropped10))
	}
	if len(push10) != 1 {
		t.Fatalf("release must be one group, got %d", len(push10))
	}
	if got := push10[0].Notices(); len(got) != 2 {
		t.Fatalf("release group must carry both held notices, got %d", len(got))
	}

	// Committing the release opens a fresh window: a 10:12 notice is held
	// until 10:20, so two pushes never land inside one 10-minute window.
	g.CommitPushed(push10[0], t10)
	r4 := testRunNotice(KindFailed, "r4", base.Add(12*time.Minute))
	if p, _ := g.Plan([]Notice{r4}, base.Add(12*time.Minute)); len(p) != 0 {
		t.Fatalf("10:12 must be held by the new window: %d push", len(p))
	}
	if p, _ := g.Plan([]Notice{r4}, base.Add(20*time.Minute)); len(p) != 1 {
		t.Fatalf("10:20 must release r4: %d push", len(p))
	}
}

func TestGateHeldReleaseStillAppliesCaps(t *testing.T) {
	base := time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC)
	g := NewGate(time.Now)
	// Four pushes already in the rolling hour, the newest at 10:00.
	for _, at := range []time.Time{
		base.Add(-30 * time.Minute),
		base.Add(-20 * time.Minute),
		base.Add(-10 * time.Minute),
		base,
	} {
		g.st.Times = append(g.st.Times, at)
	}
	// A push at 10:00 opens the hold window.
	r := testRunNotice(KindFailed, "r2", base.Add(6*time.Minute))
	if p, _ := g.Plan([]Notice{r}, base.Add(6*time.Minute)); len(p) != 0 {
		t.Fatal("within the gap the notice must be held even with cap headroom")
	}
	// At 10:10 the window ends but the hour cap is exhausted: suppress.
	push, dropped := g.Plan([]Notice{r}, base.Add(10*time.Minute))
	if len(push) != 0 || len(dropped) != 1 {
		t.Fatalf("release must honor the hourly cap: push=%d dropped=%d", len(push), len(dropped))
	}
	if dropped[0].Notices()[0].RunID() != "r2" {
		t.Fatalf("dropped group run mismatch: %+v", dropped[0].Notices()[0])
	}
}
