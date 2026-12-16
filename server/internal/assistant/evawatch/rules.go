package evawatch

import (
	"path"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Rules is the pure derivation of spec-humanlike.md §2. It is deliberately
// independent of HTTP, the clock source and persistence: now is supplied and
// every threshold is a parameter so the boundary tests are exact.

// rulesConfig tunes the thresholds (production uses the spec defaults). It is
// unexported on purpose: a new application package starts at a zero
// app-exported-record ratchet, so exported configuration may not carry
// exported fields. Tests live in-package.
type rulesConfig struct {
	Now            time.Time
	StallMin       int
	NoReportMin    int
	MaxAge         time.Duration // 0 disables the age cut
	IncludeRunning bool          // add briefing-only running (not stalled) entries
}

// defaultRulesConfig is the production threshold set.
func defaultRulesConfig(now time.Time) rulesConfig {
	return rulesConfig{Now: now, StallMin: StallMinDefault, NoReportMin: NoReportMinDefault, MaxAge: MaxAgeDefault}
}

// Notices derives the push/notice rows from the core tasks payload. It applies
// the 24 h age cut and returns the four spec kinds; callers that also need
// still-running rows use derive with IncludeRunning.
func Notices(tasks []taskWire, now time.Time) []Notice {
	return derive(tasks, defaultRulesConfig(now))
}

// derive is Notices with explicit thresholds and the optional running row.
func derive(tasks []taskWire, cfg rulesConfig) []Notice {
	now := cfg.Now
	if now.IsZero() {
		now = time.Now()
	}
	stallMin := cfg.StallMin
	if stallMin <= 0 {
		stallMin = StallMinDefault
	}
	noReportMin := cfg.NoReportMin
	if noReportMin <= 0 {
		noReportMin = NoReportMinDefault
	}
	maxAge := cfg.MaxAge
	items := make([]Notice, 0)
	for _, task := range tasks {
		for _, run := range task.Runs {
			if run.RunID == "" {
				continue
			}
			n, ok := deriveOne(task, run, now, stallMin, noReportMin, maxAge, cfg.IncludeRunning)
			if !ok {
				continue
			}
			items = append(items, n)
		}
	}
	// Collapse the same artifact/event across sibling runs and tasks (eva's
	// deriveNotices rules); the parent-link rule is global as well.
	return dedupeNotices(items)
}

func deriveOne(task taskWire, run runWire, now time.Time, stallMin, noReportMin int, maxAge time.Duration, includeRunning bool) (Notice, bool) {
	name := runNameOf(run)
	title := clipRunes(oneLine(task.Title), titleClipRunes)
	status := strings.TrimSpace(run.Status)
	finishedAt, finishedPresent := run.FinishedAt.time()
	startedAt, startedPresent := run.StartedAt.time()
	updatedAt, _ := run.UpdatedAt.time()
	n := Notice{
		runID:      run.RunID,
		taskID:     task.TaskID,
		name:       name,
		title:      title,
		reportPath: oneLine(run.ReportPath),
		finishedAt: finishedAt,
	}

	var kind, severity string
	var eventAt time.Time
	var age time.Duration

	switch status {
	case "failed":
		kind, severity = KindFailed, SeverityHigh
		eventAt = firstTime(run.FinishedAt, run.UpdatedAt, run.StartedAt)
	case "running":
		anchor, canStall := stallAnchor(run)
		if canStall {
			age = now.Sub(anchor)
			if age >= time.Duration(stallMin)*time.Minute {
				kind, severity = KindStalled, SeverityHigh
				// The anchor feeds only the duration label. The 24 h cut uses
				// detection time: a run already past the window when first
				// seen must still raise one stall.
				eventAt = now
			} else if includeRunning {
				kind, severity = KindRunning, SeverityLow
				eventAt = anchor
			} else {
				return Notice{}, false
			}
		} else {
			if !includeRunning {
				return Notice{}, false
			}
			// No trustworthy execution anchor (a queue wrapper, or a run the
			// core has not stamped runningSince): keep the briefing-only row
			// but never call the run stalled and render no duration. Its age
			// cut uses the last update, falling back to the start.
			kind, severity = KindRunning, SeverityLow
			eventAt = firstTime(run.UpdatedAt, run.StartedAt)
			n.durationless = true
		}
	case "finished":
		// s3-16 #2: `finished` already means the run ended and the named
		// report is not ready (a ready report reaches `done`, see eva
		// eva-cc-tasks.mjs refresh). The rule therefore keys on the report
		// path the brief named: fire only when one is present and the run
		// has been finished for at least NoReportMin. A run with no
		// reportPath was never supposed to produce a report and stays
		// silent; briefPath is not required.
		//
		// s3-17: a queue child created later from an older log can carry
		// finishedAt before startedAt (an impossible clock; its old report
		// predates the record's start). Such records never raise this
		// notice. The guard needs both clocks and is strict: equal clocks
		// are not inverted. (eva additionally stats the named report file;
		// Persona stays pure and applies only the shared clock rule.)
		endAt := firstTime(run.FinishedAt, run.UpdatedAt)
		clockInverted := startedPresent && finishedPresent && finishedAt.Before(startedAt)
		if run.Kind != "queue" && oneLine(run.ReportPath) != "" &&
			!clockInverted &&
			!endAt.IsZero() && now.Sub(endAt) >= time.Duration(noReportMin)*time.Minute {
			kind, severity = KindNoReport, SeverityMedium
			eventAt = endAt
		} else {
			return Notice{}, false
		}
	case "done":
		kind, severity = KindDone, SeverityLow
		eventAt = firstTime(run.FinishedAt, run.UpdatedAt, run.StartedAt)
	default:
		return Notice{}, false
	}

	// Ignore runs whose relevant time is older than maxAge. Exactly maxAge is
	// still fresh (the canonical replay uses a strict greater-than cut).
	if maxAge > 0 && !eventAt.IsZero() && now.Sub(eventAt) > maxAge {
		return Notice{}, false
	}

	n.kind, n.severity, n.at, n.age = kind, severity, eventAt, age
	n.id = idFor(kind, run.RunID)
	n.runKind = strings.TrimSpace(run.Kind)
	n.parentRunID = oneLine(run.ParentRunID)
	// Survivor clock: finishedAt, else updatedAt (never startedAt). The
	// cross-task window uses finishedAt alone (n.finishedAt above).
	if !finishedAt.IsZero() {
		n.survivorTime = finishedAt
	} else {
		n.survivorTime = updatedAt
	}
	return n, true
}

// stallAnchor resolves when a running run actually began executing and
// whether a stall may be judged from it. A queue wrapper never stalls: it
// spans the whole queue and its startedAt is launch time. Every other run
// stalls only from a runningSince stamp, because startedAt is the launch or
// enqueue time and may precede the real run (a delayed direct launch such as
// `sleep 5400 && cus run …`, or a queue child waiting for its turn).
// scheduledStartAt is still decoded for the future core contract but never
// acts as the stall anchor on its own.
func stallAnchor(run runWire) (time.Time, bool) {
	if run.Kind == RunKindQueue {
		return time.Time{}, false
	}
	if since, ok := run.RunningSince.time(); ok {
		return since, true
	}
	return time.Time{}, false
}

// dedupeNotices collapses notices that describe one event, porting the
// current scripts/cc/eva-cc-notices.mjs deriveNotices rules (s3-11 parent
// link; s3-12 shared-report siblings; s3-13 cross-task window; s3-16 one
// event rule). There is one report pass everywhere: same kind + same
// non-empty reportPath + both finishedAt present and |Δ| < 60 s → one,
// whether the runs share a task or not. A re-run hours later is a separate
// event even inside one task. The parent-link rule is global as well.
// Suppression is additive; the returned slice keeps input order.
func dedupeNotices(items []Notice) []Notice {
	drop := make(map[int]bool)

	// pickSurvivor returns the index that compareSurvivor ranks first.
	pickSurvivor := func(group []int) int {
		winner := group[0]
		for _, idx := range group[1:] {
			if compareSurvivor(items[idx], items[winner]) < 0 {
				winner = idx
			}
		}
		return winner
	}
	collapse := func(group []int) {
		if len(group) < 2 {
			return
		}
		winner := pickSurvivor(group)
		// Carry every member run id on the survivor so the gate can settle
		// the event when an earlier/later member was already receipted
		// (s3-16 stable survivor). Sorted for a canonical persisted book.
		members := make([]string, 0, len(group))
		for _, idx := range group {
			members = append(members, items[idx].runID)
		}
		sort.Strings(members)
		items[winner].memberRunIDs = members
		for _, idx := range group {
			if idx != winner {
				drop[idx] = true
			}
		}
	}

	// One event rule (s3-16): the same named report inside the strict 60 s
	// finishedAt window is one event in every task topology. Only runs with
	// both the report path and a finishedAt clock take part; a missing
	// finishedAt never collapses (updatedAt is not a substitute).
	groups := make(map[string][]int)
	for i, n := range items {
		if n.reportPath == "" || n.finishedAt.IsZero() {
			continue
		}
		key := n.kind + "\x00" + n.reportPath
		groups[key] = append(groups[key], i)
	}
	for _, group := range groups {
		if len(group) < 2 {
			continue
		}
		ordered := append([]int(nil), group...)
		sort.Slice(ordered, func(i, j int) bool {
			a, b := items[ordered[i]], items[ordered[j]]
			if !a.finishedAt.Equal(b.finishedAt) {
				return a.finishedAt.Before(b.finishedAt)
			}
			return a.runID < b.runID
		})
		// Greedy diameter clustering: with sorted clocks a cluster spans
		// less than the window; a point at/beyond start+window starts a new
		// event. The comparison is strict, so exactly 60 s stays two notices.
		cluster := []int{ordered[0]}
		clusterStart := items[ordered[0]].finishedAt
		for _, idx := range ordered[1:] {
			n := items[idx]
			if n.finishedAt.Sub(clusterStart) < CrossTaskEventWindow {
				cluster = append(cluster, idx)
				continue
			}
			collapse(cluster)
			cluster = []int{idx}
			clusterStart = n.finishedAt
		}
		collapse(cluster)
	}

	// s3-11 #3 parent-link rule (kept): a queue run repeats the child's signal
	// when a same-kind notice's parentRunId points at the queue run. Only
	// queue notices are dropped; the linked notice always survives. The scan
	// covers every item, including ones an earlier pass suppressed.
	for qi, q := range items {
		if q.runKind != RunKindQueue {
			continue
		}
		for ci, c := range items {
			if qi == ci || c.kind != q.kind {
				continue
			}
			if c.parentRunID != "" && c.parentRunID == q.runID {
				drop[qi] = true
				break
			}
		}
	}

	out := make([]Notice, 0, len(items))
	for i, n := range items {
		if !drop[i] {
			out = append(out, n)
		}
	}
	return out
}

// compareSurvivor orders a shared-report group winner, porting eva's
// compareSurvivor. It returns a negative value when a wins:
//  1. non-queue beats queue;
//  2. earliest survivor clock (finishedAt, else updatedAt; a missing clock
//     sorts after a known one);
//  3. smallest runId (byte order, independent of locale).
func compareSurvivor(a, b Notice) int {
	aQueue, bQueue := 0, 0
	if a.runKind == RunKindQueue {
		aQueue = 1
	}
	if b.runKind == RunKindQueue {
		bQueue = 1
	}
	if diff := aQueue - bQueue; diff != 0 {
		return diff
	}
	aHas, bHas := !a.survivorTime.IsZero(), !b.survivorTime.IsZero()
	if aHas && bHas && !a.survivorTime.Equal(b.survivorTime) {
		if a.survivorTime.Before(b.survivorTime) {
			return -1
		}
		return 1
	}
	if aHas && !bHas {
		return -1
	}
	if !aHas && bHas {
		return 1
	}
	if a.runID < b.runID {
		return -1
	}
	if a.runID > b.runID {
		return 1
	}
	return 0
}

// idFor builds the stable notice identity "<kind>:<runId>".
func idFor(kind, runID string) string { return kind + ":" + runID }

func firstTime(values ...isoTime) time.Time {
	for _, v := range values {
		if t, ok := v.time(); ok {
			return t
		}
	}
	return time.Time{}
}

// runNameOf resolves the display name exactly as the canonical hook does:
// run.name, then the brief file's basename without .md, then the runId.
func runNameOf(run runWire) string {
	if name := oneLine(run.Name); name != "" {
		return name
	}
	if brief := oneLine(run.BriefPath); brief != "" {
		base := path.Base(brief)
		if strings.HasSuffix(strings.ToLower(base), ".md") {
			base = base[:len(base)-3]
		}
		if base != "" && base != "." && base != "/" {
			return base
		}
	}
	if run.RunID != "" {
		return run.RunID
	}
	return "run"
}

// oneLine collapses whitespace to one space and trims.
func oneLine(text string) string {
	return strings.Join(strings.Fields(text), " ")
}

// clipRunes clips on rune boundaries and appends a trailing ellipsis, matching
// the canonical clipRunes.
func clipRunes(text string, max int) string {
	runes := []rune(text)
	if len(runes) <= max {
		return text
	}
	if max <= 1 {
		return "…"
	}
	return string(runes[:max-1]) + "…"
}

// DurationLabel renders an age as "45m" under an hour and "2h10m" otherwise;
// minutes are floored.
func DurationLabel(age time.Duration) string {
	totalMin := int64(max(0, age.Milliseconds()) / 60000)
	h := totalMin / 60
	m := totalMin % 60
	if h <= 0 {
		return strconv.FormatInt(totalMin, 10) + "m"
	}
	return strconv.FormatInt(h, 10) + "h" + strconv.FormatInt(m, 10) + "m"
}

// BriefWindowStart resolves the eva briefing window start from the stored
// digest checkpoint: a valid checkpoint (non-zero and not in the future) wins
// except on Monday, where the earlier of the checkpoint and now−7d is used so
// a recent (e.g. Sunday) checkpoint still looks back across the weekend. With
// no valid checkpoint the window is 24 h back, or seven days back on Monday.
// It is pure: the caller supplies the checkpoint, now and the location (a nil
// loc means time.Local).
func BriefWindowStart(checkpoint, now time.Time, loc *time.Location) time.Time {
	if loc == nil {
		loc = time.Local
	}
	weekAgo := now.Add(-7 * 24 * time.Hour)
	if now.In(loc).Weekday() == time.Monday {
		// Earlier of the checkpoint and now-7d; an old checkpoint is kept.
		if !checkpoint.IsZero() && !checkpoint.After(now) && checkpoint.Before(weekAgo) {
			return checkpoint
		}
		return weekAgo
	}
	if !checkpoint.IsZero() && !checkpoint.After(now) {
		return checkpoint
	}
	return now.Add(-MaxAgeDefault)
}
