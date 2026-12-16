package evawatch

import (
	"slices"
	"strings"
	"time"
)

// Notice kinds are the stable ids' prefixes (<kind>:<runId>) and the spec
// table's rows. They are plain string constants: no named primitive type, so
// the application package keeps its zero app-named-primitive ratchet.
const (
	KindFailed     = "run_failed"
	KindStalled    = "run_stalled"
	KindNoReport   = "run_ended_no_report"
	KindDone       = "run_done"
	KindRunning    = "run_running" // briefing-only: running but under the stall threshold
	SeverityHigh   = "high"
	SeverityMedium = "medium"
	SeverityLow    = "low"
	PushLevelP1    = "P1"
	PushTitle      = "eva"
	settingGateKey = "assistant.eva_watch_gate"
)

// Run kinds as reported by the core tasks payload.
const (
	RunKindQueue  = "queue"
	RunKindChild  = "child"
	RunKindDirect = "direct"
)

// Thresholds mirror scripts/cc/eva-cc-notices.mjs and spec-humanlike.md §2.
const (
	StallMinDefault    = 120
	NoReportMinDefault = 15
	MaxAgeDefault      = 24 * time.Hour

	// TaskFetchWindow is how far back the Tick's task fetch reaches. The core
	// applies `since` to the task's last_activity_at rather than the run's
	// activity, so a run stuck running on a task with no other op for >24 h
	// would fall out of a 24 h fetch before the rules ever see it. Fetch seven
	// days and leave the 24 h MaxAge cut in the rules (stalls are cut at
	// detection time, so a long-stuck run still warns once). s3-18 low #1.
	TaskFetchWindow = 7 * 24 * time.Hour

	// CoalesceGap is the window within which high notices belong to one push.
	CoalesceGap = 10 * time.Minute
	// CrossTaskEventWindow is the strict finishedAt skew inside which the same
	// kind+report event collapses to one notice, everywhere (same task or not;
	// s3-16 one-event rule). A gap of exactly the window stays two (eva's
	// CROSS_TASK_EVENT_WINDOW_MS).
	CrossTaskEventWindow = 60 * time.Second
	// Push cap: at most four groups per rolling hour and twelve per rolling day.
	HourlyCap  = 4
	DailyCap   = 12
	hourWindow = time.Hour
	dayWindow  = 24 * time.Hour

	// Gate retention: receipts older than seven days are pruned unless their
	// notice is derived again in the current tick (a run still running is
	// re-derived as a stall every tick; s3-18 low #2). Once the run leaves the
	// derivation the ordinary age cut applies.
	gatePruneAge = 7 * 24 * time.Hour
	gateCap      = 300

	BriefTaskLinesMax = 5
	DigestExamplesMax = 3
	textClipRunes     = 80
	titleClipRunes    = 24
	lineClipRunes     = 200
)

// isoTime decodes the core's RFC3339 timestamps and tolerates the empty string
// and a space-separated variant. An unparseable value stays zero instead of
// failing the whole page: one odd timestamp must not hide every run.
type isoTime time.Time

func (t *isoTime) UnmarshalJSON(b []byte) error {
	s := strings.Trim(strings.TrimSpace(string(b)), `"`)
	if s == "" || s == "null" {
		return nil
	}
	for _, layout := range []string{time.RFC3339Nano, time.RFC3339, "2006-01-02 15:04:05", "2006-01-02T15:04:05"} {
		if v, err := time.Parse(layout, s); err == nil {
			*t = isoTime(v)
			return nil
		}
	}
	return nil
}

func (t isoTime) time() (time.Time, bool) {
	v := time.Time(t)
	return v, !v.IsZero()
}

// taskWire is one task row of GET /v1/agent-sessions/tasks.
type taskWire struct {
	TaskID         string    `json:"taskId"`
	Title          string    `json:"title"`
	Status         string    `json:"status"`
	Project        string    `json:"project"`
	LastActivityAt isoTime   `json:"lastActivityAt"`
	Runs           []runWire `json:"runs"`
}

// runWire is one run of a task. Field names and json tags are the core contract.
type runWire struct {
	RunID            string  `json:"runId"`
	ParentRunID      string  `json:"parentRunId"`
	Name             string  `json:"name"`
	Kind             string  `json:"kind"`
	Status           string  `json:"status"`
	BriefPath        string  `json:"briefPath"`
	ReportPath       string  `json:"reportPath"`
	StartedAt        isoTime `json:"startedAt"`
	RunningSince     isoTime `json:"runningSince"`
	ScheduledStartAt isoTime `json:"scheduledStartAt"`
	FinishedAt       isoTime `json:"finishedAt"`
	UpdatedAt        isoTime `json:"updatedAt"`
}

type tasksResponse struct {
	Tasks []taskWire `json:"tasks"`
}

// digestCountsWire is the core's whole-window action totals. They are summed
// before the entries cap, so they are authoritative for the summary and can
// exceed the number of entries returned.
type digestCountsWire struct {
	Written    int `json:"written"`
	Superseded int `json:"superseded"`
	Forgotten  int `json:"forgotten"`
	Dropped    int `json:"dropped"`
	Restored   int `json:"restored"`
}

// digestEvidenceWire is one evidence reference on a digest entry.
type digestEvidenceWire struct {
	Kind  string `json:"kind"`
	RefID string `json:"refId"`
}

// digestEntryWire is one row of S2's GET /v1/memory/digest entries (newest
// first, capped by limit). Nullable scalars are pointers so a null content is
// distinguishable from an empty string.
type digestEntryWire struct {
	EntryID      string               `json:"entryId"`
	At           isoTime              `json:"at"`
	Action       string               `json:"action"`
	MemoryID     *string              `json:"memoryId"`
	CandidateID  *string              `json:"candidateId"`
	Kind         *string              `json:"kind"`
	Content      *string              `json:"content"`
	Confidence   *float64             `json:"confidence"`
	EvidenceRefs []digestEvidenceWire `json:"evidenceRefs"`
	Source       *string              `json:"source"`
	Reason       string               `json:"reason"`
	SupersededBy *string              `json:"supersededBy"`
	Replaces     []string             `json:"replaces"`
	Undoable     bool                 `json:"undoable"`
}

type digestResponse struct {
	PrincipalID string            `json:"principalId"`
	Since       isoTime           `json:"since"`
	Until       isoTime           `json:"until"`
	Counts      digestCountsWire  `json:"counts"`
	Entries     []digestEntryWire `json:"entries"`
}

// Digest is the decoded memory digest. It carries no exported fields so the
// application package keeps its record ratchet; rendering reads them in-package.
// The three counts are the authoritative totals, not len(entries).
type Digest struct {
	writtenCount    int
	supersededCount int
	forgottenCount  int
	entries         []DigestEntry
}

// DigestEntry is one digest row of a told action (written/superseded/forgotten).
type DigestEntry struct {
	action  string
	content string
	at      time.Time
}

// Notice is one derived eva condition. A notice is immutable after derivation.
// All fields are unexported: the rules produce it, renderers and the gate read
// it through accessors.
type Notice struct {
	id         string
	kind       string
	severity   string
	taskID     string
	runID      string
	name       string
	title      string
	reportPath string
	age        time.Duration // age at derivation (stalled / still-running)
	at         time.Time     // event time; zero when the core gave no usable time

	// runKind/parentRunID carry the raw run identity for queue/child
	// de-duplication. durationless marks a running row with no honest start
	// anchor, so it renders without a duration.
	runKind      string
	parentRunID  string
	durationless bool

	// Dedup clocks mirror eva's deriveNotices: survivorTime is finishedAt
	// else updatedAt (a zero value sorts last in compareSurvivor);
	// finishedAt alone admits a run to the 60 s event window.
	survivorTime time.Time
	finishedAt   time.Time

	// memberRunIDs lists every run id the dedupe collapsed into this
	// survivor, including its own. The gate settles the notice when any
	// member has a receipt and Commit* writes receipts for all members
	// (s3-16 stable survivor). Empty for a singleton: the gate then uses
	// RunID.
	memberRunIDs []string
}

// ID is the stable identity "<kind>:<runId>".
func (n Notice) ID() string { return n.id }

// MemberRunIDs returns the run ids of every member collapsed into this
// notice, including the survivor's own run. A singleton returns just its
// run id.
func (n Notice) MemberRunIDs() []string {
	if len(n.memberRunIDs) > 0 {
		return slices.Clone(n.memberRunIDs)
	}
	if n.runID == "" {
		return nil
	}
	return []string{n.runID}
}

// Kind is one of the Kind* constants.
func (n Notice) Kind() string { return n.kind }

// Severity is high/medium/low.
func (n Notice) Severity() string { return n.severity }

// TaskID is the owning task (may be empty).
func (n Notice) TaskID() string { return n.taskID }

// RunID is the eva run id.
func (n Notice) RunID() string { return n.runID }

// Name is the resolved run name (run.name, brief basename or runId).
func (n Notice) Name() string { return n.name }

// Title is the owning task title, one-lined and clipped.
func (n Notice) Title() string { return n.title }

// ReportPath is the run's report path when present.
func (n Notice) ReportPath() string { return n.reportPath }

// Age is the run's age at derivation for duration-bearing kinds.
func (n Notice) Age() time.Duration { return n.age }

// At is the event time used for the age cut and clustering; zero when unknown.
func (n Notice) At() time.Time { return n.at }

// High reports whether the notice is push-worthy (failure or stall).
func (n Notice) High() bool { return n.severity == SeverityHigh }
