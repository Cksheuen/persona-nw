package evawatch

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"
)

// SettingStore is the minimal durable surface the gate needs. It is satisfied
// by assistant.Store (and by the in-memory test double).
type SettingStore interface {
	Setting(ctx context.Context, key string, out any) (bool, error)
	PutSetting(ctx context.Context, key string, v any) error
}

const gateStateVersion = 1

// receipt is one settled notice id: pushed, or suppressed by a cap (it stays
// briefing-only and must never retry into a push). RunID is the notice's run
// so one run is settled at most once across all of its notice kinds (stalled,
// then failed must not produce a second push).
type receipt struct {
	At     time.Time `json:"at"`
	Group  string    `json:"group,omitempty"`
	Pushed bool      `json:"pushed"`
	RunID  string    `json:"runId,omitempty"`
}

// gateState is the JSON envelope persisted under settingGateKey. It is an
// unexported type with exported JSON fields, so it adds no app record count.
type gateState struct {
	Version int                `json:"version"`
	Seen    map[string]receipt `json:"seen,omitempty"`
	Times   []time.Time        `json:"times,omitempty"`
}

func (s *gateState) init() {
	if s.Seen == nil {
		s.Seen = map[string]receipt{}
	}
}

// Group is one coalesced push: the stable collapse id and its notices.
type Group struct {
	id      string
	notices []Notice
	at      time.Time
}

// ID is the stable notification/collapse id for the group.
func (g Group) ID() string { return g.id }

// Notices returns the group's notices in coalesced order.
func (g Group) Notices() []Notice { return slices.Clone(g.notices) }

// At is the oldest event time in the group.
func (g Group) At() time.Time { return g.at }

// Gate keeps the once-per-id receipts and the rolling push counters. All
// mutation is serialized; persistence is the caller's Save after delivery.
type Gate struct {
	mu  sync.Mutex
	now func() time.Time
	st  gateState

	// liveKeys holds the receipt keys the most recent Plan's candidates
	// represent (own ids and every collapsed member key). Pruning during the
	// same tick must not age them out: a run still running is re-derived every
	// tick, so deleting its old receipt would make Plan treat it as fresh and
	// re-push (s3-18 low #2). Nil when no Plan has run (direct Commit tests).
	liveKeys map[string]struct{}
}

// NewGate builds an empty gate. now defaults to time.Now when nil.
func NewGate(now func() time.Time) *Gate {
	if now == nil {
		now = time.Now
	}
	return &Gate{now: now}
}

// Load reads the persisted book. A missing key leaves the empty gate; a read
// error is returned so the caller can decide (the loop logs and skips).
func (g *Gate) Load(ctx context.Context, st SettingStore) error {
	if st == nil {
		return nil
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	var loaded gateState
	ok, err := st.Setting(ctx, settingGateKey, &loaded)
	if err != nil {
		return err
	}
	if ok {
		loaded.init()
		g.st = loaded
	}
	return nil
}

// Save persists the book.
func (g *Gate) Save(ctx context.Context, st SettingStore) error {
	if st == nil {
		return nil
	}
	g.mu.Lock()
	g.st.Version = gateStateVersion
	// Deep-copy under the lock: PutSetting marshals asynchronously from the
	// caller's goroutine while Plan/Commit may mutate the book later.
	cp := gateState{Version: g.st.Version}
	if g.st.Seen != nil {
		cp.Seen = make(map[string]receipt, len(g.st.Seen))
		for id, r := range g.st.Seen {
			cp.Seen[id] = r
		}
	}
	if g.st.Times != nil {
		cp.Times = slices.Clone(g.st.Times)
	}
	g.mu.Unlock()
	return st.PutSetting(ctx, settingGateKey, cp)
}

// Plan settles the candidate high notices into groups. Already-seen ids and
// notices whose run already has a pushed/suppressed receipt are dropped (one
// push per run). The rest are clustered by event time (consecutive gaps ≤
// 10 min), oldest first; groups the rolling caps refuse are returned as dropped
// so the caller records them as briefing-only. Plan does not mutate the book.
//
// Cross-tick coalescing: if a push was committed within CoalesceGap, every
// fresh group is held rather than planned (returned in neither slice). Held
// ids are not settled, so the caller re-derives them next tick and they survive
// a restart. At the first plan at/after the window the groups are released and
// coalesced/capped normally.
func (g *Gate) Plan(candidates []Notice, now time.Time) (push, dropped []Group) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.st.init()
	g.liveKeys = receiptKeySet(candidates)
	g.pruneLocked(now)

	fresh := make([]Notice, 0, len(candidates))
	for _, n := range candidates {
		if g.noticeSettledLocked(n) {
			continue
		}
		fresh = append(fresh, n)
	}
	groups := coalesce(fresh, now)

	if last := g.lastPushLocked(); !last.IsZero() && now.Before(last.Add(CoalesceGap)) {
		return nil, nil
	}

	times := slices.Clone(g.st.Times)
	for _, grp := range groups {
		if rateAllows(times, now) {
			push = append(push, grp)
			times = append(times, now)
		} else {
			dropped = append(dropped, grp)
		}
	}
	return push, dropped
}

// runSettledLocked reports whether the run already has any settled receipt
// (pushed or cap-suppressed). Caller holds mu.
func (g *Gate) runSettledLocked(runID string) bool {
	if runID == "" {
		return false
	}
	for _, r := range g.st.Seen {
		if r.RunID == runID {
			return true
		}
	}
	return false
}

// noticeSettledLocked reports whether the notice or any run it collapsed
// into already has a receipt. A collapsed group's survivor can change between
// ticks (the earlier-finishing member appears later), so a receipt on any
// member settles the whole event (s3-16 stable survivor). Caller holds mu.
func (g *Gate) noticeSettledLocked(n Notice) bool {
	if _, seen := g.st.Seen[n.ID()]; seen {
		return true
	}
	for _, runID := range n.MemberRunIDs() {
		if g.runSettledLocked(runID) {
			return true
		}
		// Receipts are normally keyed by "<kind>:<runId>"; check the key
		// too so a book written by an older build or a direct test is honored.
		if _, seen := g.st.Seen[idFor(n.Kind(), runID)]; seen {
			return true
		}
	}
	return false
}

// lastPushLocked is the newest committed push time (the rolling cap log).
// Caller holds mu.
func (g *Gate) lastPushLocked() time.Time {
	var last time.Time
	for _, t := range g.st.Times {
		if t.After(last) {
			last = t
		}
	}
	return last
}

// CommitPushed records successful delivery of a group and adds its push time.
// Every run collapsed into each notice gets its own receipt, so a later tick
// whose survivor is another member of the same event is still settled.
func (g *Gate) CommitPushed(grp Group, now time.Time) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.st.init()
	g.st.Times = append(g.st.Times, now)
	for _, n := range grp.notices {
		for _, runID := range n.MemberRunIDs() {
			g.st.Seen[idFor(n.Kind(), runID)] = receipt{At: now, Group: grp.id, Pushed: true, RunID: runID}
		}
	}
	g.pruneLocked(now)
}

// CommitSuppressed records cap-refused groups as settled (briefing-only).
// As with CommitPushed, all collapsed members are receipted.
func (g *Gate) CommitSuppressed(groups []Group, now time.Time) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.st.init()
	for _, grp := range groups {
		for _, n := range grp.notices {
			for _, runID := range n.MemberRunIDs() {
				g.st.Seen[idFor(n.Kind(), runID)] = receipt{At: now, Group: grp.id, Pushed: false, RunID: runID}
			}
		}
	}
	g.pruneLocked(now)
}

// SuppressibleAfterDelivery re-runs the rolling caps for Plan-refused groups
// against the push times actually committed by the finished deliveries. Plan's
// cap split is provisional: it assumes every planned push lands. A group that
// is still over the caps is returned for CommitSuppressed; one that now fits
// (e.g. because deliveries failed and no times were committed) is left
// unsettled so a later tick can push it instead of settling it as suppressed
// forever.
func (g *Gate) SuppressibleAfterDelivery(groups []Group, now time.Time) []Group {
	g.mu.Lock()
	defer g.mu.Unlock()
	times := slices.Clone(g.st.Times)
	out := make([]Group, 0, len(groups))
	for _, grp := range groups {
		if rateAllows(times, now) {
			continue
		}
		out = append(out, grp)
	}
	return out
}

// Seen reports whether an id is already settled (tests/inspection).
func (g *Gate) Seen(id string) (receipt, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	r, ok := g.st.Seen[id]
	return r, ok
}

// PushTimes returns the persisted push timestamps (tests).
func (g *Gate) PushTimes() []time.Time {
	g.mu.Lock()
	defer g.mu.Unlock()
	return slices.Clone(g.st.Times)
}

// receiptKeySet collects every receipt key the given notices represent: the
// notice id itself plus `<kind>:<runId>` for every collapsed member run (the
// keys CommitPushed/CommitSuppressed write).
func receiptKeySet(notices []Notice) map[string]struct{} {
	keep := make(map[string]struct{})
	for _, n := range notices {
		if n.ID() != "" {
			keep[n.ID()] = struct{}{}
		}
		for _, runID := range n.MemberRunIDs() {
			if runID != "" {
				keep[idFor(n.Kind(), runID)] = struct{}{}
			}
		}
	}
	return keep
}

// pruneLocked drops old receipts/times and caps the map. Receipts whose key is
// in the current tick's live set (g.liveKeys from Plan) survive the age cut:
// their notice is derived again this tick, so pruning them would re-push a
// long-running stall. Caller holds mu.
func (g *Gate) pruneLocked(now time.Time) {
	for id, r := range g.st.Seen {
		if _, live := g.liveKeys[id]; live {
			continue
		}
		if now.Sub(r.At) > gatePruneAge {
			delete(g.st.Seen, id)
		}
	}
	kept := g.st.Times[:0]
	for _, t := range g.st.Times {
		if now.Sub(t) <= dayWindow {
			kept = append(kept, t)
		}
	}
	g.st.Times = kept
	if len(g.st.Seen) <= gateCap {
		return
	}
	type entry struct {
		id string
		at time.Time
	}
	entries := make([]entry, 0, len(g.st.Seen))
	for id, r := range g.st.Seen {
		entries = append(entries, entry{id, r.At})
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].at.Before(entries[j].at) })
	// Evict oldest non-live receipts first so a live run keeps its slot even
	// past the cap; only a book with more than gateCap live receipts falls
	// back to evicting live ones to honor the hard bound.
	excess := len(entries) - gateCap
	for _, e := range entries {
		if excess <= 0 {
			break
		}
		if _, live := g.liveKeys[e.id]; live {
			continue
		}
		delete(g.st.Seen, e.id)
		excess--
	}
	for _, e := range entries {
		if excess <= 0 {
			break
		}
		if _, ok := g.st.Seen[e.id]; !ok {
			continue
		}
		delete(g.st.Seen, e.id)
		excess--
	}
}

// rateAllows applies the rolling 4/hour and 12/day caps.
func rateAllows(times []time.Time, now time.Time) bool {
	hour, day := 0, 0
	hourCut := now.Add(-hourWindow)
	dayCut := now.Add(-dayWindow)
	for _, t := range times {
		if !t.Before(hourCut) {
			hour++
		}
		if !t.Before(dayCut) {
			day++
		}
	}
	return hour < HourlyCap && day < DailyCap
}

// coalesce clusters notices whose consecutive event times are within
// CoalesceGap. Unknown event times use now. The result is oldest-first.
func coalesce(notices []Notice, now time.Time) []Group {
	if len(notices) == 0 {
		return nil
	}
	ordered := slices.Clone(notices)
	sort.SliceStable(ordered, func(i, j int) bool {
		return eventTime(ordered[i], now).Before(eventTime(ordered[j], now))
	})
	groups := make([]Group, 0)
	var cur []Notice
	var last time.Time
	flush := func() {
		if len(cur) == 0 {
			return
		}
		at := eventTime(cur[0], now)
		groups = append(groups, Group{id: groupID(cur), notices: cur, at: at})
		cur = nil
	}
	for _, n := range ordered {
		t := eventTime(n, now)
		if len(cur) == 0 || t.Sub(last) > CoalesceGap {
			flush()
		}
		cur = append(cur, n)
		last = t
	}
	flush()
	return groups
}

func eventTime(n Notice, fallback time.Time) time.Time {
	if !n.at.IsZero() {
		return n.at
	}
	return fallback
}

// groupID is the stable collapse id for a set: the notice id alone for a
// singleton, a content hash for a coalesced group.
func groupID(notices []Notice) string {
	if len(notices) == 1 {
		return "eva:" + notices[0].ID()
	}
	ids := make([]string, 0, len(notices))
	for _, n := range notices {
		ids = append(ids, n.ID())
	}
	sort.Strings(ids)
	sum := sha256.Sum256([]byte(strings.Join(ids, "|")))
	return "eva:group:" + hex.EncodeToString(sum[:6])
}
