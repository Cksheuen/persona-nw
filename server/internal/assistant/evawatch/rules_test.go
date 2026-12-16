package evawatch

import (
	"context"
	"encoding/json"
	"slices"
	"testing"
	"time"
)

func tISO(t time.Time) isoTime { return isoTime(t.UTC()) }

func runWith(mod func(*runWire)) runWire {
	r := runWire{RunID: "r1", Status: "failed", Kind: "direct"}
	if mod != nil {
		mod(&r)
	}
	return r
}

func tasksWith(runs ...runWire) []taskWire {
	return []taskWire{{TaskID: "t1", Title: "Build something", Runs: runs}}
}

func kindsOf(ns []Notice) []string {
	out := make([]string, 0, len(ns))
	for _, n := range ns {
		out = append(out, n.kind)
	}
	return out
}

func TestRulesFailed(t *testing.T) {
	now := time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC)
	finished := now.Add(-3 * time.Minute)
	r := runWith(func(r *runWire) { r.FinishedAt = tISO(finished) })
	ns := Notices(tasksWith(r), now)
	if len(ns) != 1 {
		t.Fatalf("got %d notices %+v", len(ns), ns)
	}
	n := ns[0]
	if n.ID() != "run_failed:r1" || n.Kind() != KindFailed || n.Severity() != SeverityHigh || !n.High() {
		t.Fatalf("failed notice mismatch: %+v", n)
	}
	if !n.At().Equal(finished) {
		t.Fatalf("event at = %v want %v", n.At(), finished)
	}
	// Title is clipped and one-lined; the name falls back to runId.
	if n.Name() != "r1" || n.Title() != "Build something" {
		t.Fatalf("name/title = %q/%q", n.Name(), n.Title())
	}
}

func TestRulesStallBoundaries(t *testing.T) {
	now := time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		name    string
		age     time.Duration
		stalled bool
	}{
		{"119 minutes is not a stall", 119 * time.Minute, false},
		{"119m59s is not a stall", 119*time.Minute + 59*time.Second, false},
		{"exactly 120 minutes is a stall", 120 * time.Minute, true},
		{"121 minutes is a stall", 121 * time.Minute, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := runWith(func(r *runWire) {
				r.Status = "running"
				// The stall clock is the real runningSince stamp; startedAt is
				// only the launch/enqueue time.
				r.StartedAt = tISO(now.Add(-tc.age - time.Hour))
				r.RunningSince = tISO(now.Add(-tc.age))
			})
			ns := Notices(tasksWith(r), now)
			if tc.stalled {
				if len(ns) != 1 || ns[0].Kind() != KindStalled {
					t.Fatalf("want one stall, got %+v", ns)
				}
				if ns[0].ID() != "run_stalled:r1" || !ns[0].High() {
					t.Fatalf("stall identity/severity wrong: %+v", ns[0])
				}
			} else if len(ns) != 0 {
				t.Fatalf("want no push notice, got %+v", ns)
			}
		})
	}
}

// A run without runningSince never stalls, even when startedAt is hours old
// (a delayed direct launch carries startedAt = launch time). The briefing-only
// running row still exists via derive with IncludeRunning.
func TestRulesStallRequiresRunningSince(t *testing.T) {
	now := time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC)
	for _, kind := range []string{RunKindDirect, RunKindChild} {
		t.Run(kind+" old startedAt alone is not a stall", func(t *testing.T) {
			r := runWith(func(r *runWire) {
				r.Status = "running"
				r.Kind = kind
				r.StartedAt = tISO(now.Add(-5 * time.Hour))
			})
			if ns := Notices(tasksWith(r), now); len(ns) != 0 {
				t.Fatalf("without runningSince want no push notice, got %+v", ns)
			}
			ns := derive(tasksWith(r), rulesConfig{Now: now, IncludeRunning: true})
			if len(ns) != 1 || ns[0].Kind() != KindRunning || !ns[0].durationless {
				t.Fatalf("briefing row must be anchorless/no-duration: %+v", ns)
			}
		})
	}
}

// Fix s3-10 #5: a stall whose anchor is older than the 24 h window is still
// raised on first sight; detection time, not the anchor, feeds the cut. The
// anchor survives only as the duration label.
func TestRulesStallCutUsesDetectionTime(t *testing.T) {
	now := time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC)
	r := runWith(func(r *runWire) {
		r.Status = "running"
		r.Kind = RunKindDirect
		r.StartedAt = tISO(now.Add(-26 * time.Hour))
		r.RunningSince = tISO(now.Add(-26 * time.Hour))
	})
	ns := Notices(tasksWith(r), now)
	if len(ns) != 1 || ns[0].Kind() != KindStalled {
		t.Fatalf("a 26h-old run first seen now must yield one stall, got %+v", ns)
	}
	if !ns[0].At().Equal(now) {
		t.Fatalf("stall event time for the cut = %v want detection time %v", ns[0].At(), now)
	}
	if got := DurationLabel(ns[0].Age()); got != "26h0m" {
		t.Fatalf("stall duration label = %q want 26h0m", got)
	}
}

func TestRulesRunningOnlyWithInclude(t *testing.T) {
	now := time.Now()
	// A runningSince stamp anchors the row and carries a duration.
	r := runWith(func(r *runWire) {
		r.Status = "running"
		r.RunningSince = tISO(now.Add(-30 * time.Minute))
	})
	ns := derive(tasksWith(r), rulesConfig{Now: now, IncludeRunning: true})
	if len(ns) != 1 || ns[0].Kind() != KindRunning || ns[0].Severity() != SeverityLow {
		t.Fatalf("want briefing running row, got %+v", ns)
	}
	if ns[0].durationless || ns[0].Age() != 30*time.Minute {
		t.Fatalf("runningSince row must carry duration: %+v", ns[0])
	}
	// A running row without a parseable anchor is still sayable, but without
	// a duration (the no-duration variant).
	r2 := runWith(func(r *runWire) { r.Status = "running" })
	ns2 := derive(tasksWith(r2), rulesConfig{Now: now, IncludeRunning: true})
	if len(ns2) != 1 || ns2[0].Kind() != KindRunning || !ns2[0].durationless {
		t.Fatalf("anchorless running should be a durationless briefing row: %+v", ns2)
	}
}

func TestRulesStallAnchorByKind(t *testing.T) {
	now := time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC)
	old := now.Add(-3 * time.Hour)
	recent := now.Add(-100 * time.Minute) // under the 120m stall threshold
	cases := []struct {
		name     string
		mod      func(*runWire)
		wantKind string // "" means no push notice
		wantAt   time.Time
	}{
		{
			name:     "queue never stalls from old startedAt",
			mod:      func(r *runWire) { r.Status = "running"; r.Kind = "queue"; r.StartedAt = tISO(old) },
			wantKind: "",
		},
		{
			name: "queue never stalls even with old runningSince",
			mod: func(r *runWire) {
				r.Status = "running"
				r.Kind = "queue"
				r.StartedAt = tISO(old)
				r.RunningSince = tISO(old)
			},
			wantKind: "",
		},
		{
			name:     "direct without runningSince never stalls from old startedAt",
			mod:      func(r *runWire) { r.Status = "running"; r.Kind = "direct"; r.StartedAt = tISO(old) },
			wantKind: "",
		},
		{
			name: "scheduledStartAt alone does not anchor a stall",
			mod: func(r *runWire) {
				r.Status = "running"
				r.Kind = "direct"
				r.StartedAt = tISO(old)
				r.ScheduledStartAt = tISO(recent)
			},
			wantKind: "",
		},
		{
			name: "old scheduledStartAt without runningSince still no stall",
			mod: func(r *runWire) {
				r.Status = "running"
				r.Kind = "direct"
				r.StartedAt = tISO(old)
				r.ScheduledStartAt = tISO(now.Add(-4 * time.Hour))
			},
			wantKind: "",
		},
		{
			name: "direct runningSince under threshold is not a stall",
			mod: func(r *runWire) {
				r.Status = "running"
				r.Kind = "direct"
				r.StartedAt = tISO(old)
				r.RunningSince = tISO(recent)
			},
			wantKind: "",
		},
		{
			name:     "child without runningSince never stalls from old startedAt",
			mod:      func(r *runWire) { r.Status = "running"; r.Kind = "child"; r.StartedAt = tISO(old) },
			wantKind: "",
		},
		{
			name: "child with old runningSince stalls; event time is detection time",
			mod: func(r *runWire) {
				r.Status = "running"
				r.Kind = "child"
				r.StartedAt = tISO(old)
				r.RunningSince = tISO(old)
			},
			wantKind: KindStalled, wantAt: now,
		},
		{
			name: "direct with old runningSince stalls; event time is detection time",
			mod: func(r *runWire) {
				r.Status = "running"
				r.Kind = "direct"
				r.StartedAt = tISO(old)
				r.RunningSince = tISO(old)
			},
			wantKind: KindStalled, wantAt: now,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := runWith(func(r *runWire) { tc.mod(r) })
			ns := Notices(tasksWith(r), now)
			if tc.wantKind == "" {
				if len(ns) != 0 {
					t.Fatalf("want no push notice, got %+v", ns)
				}
				return
			}
			if len(ns) != 1 || ns[0].Kind() != tc.wantKind {
				t.Fatalf("want %s, got %+v", tc.wantKind, ns)
			}
			if !ns[0].At().Equal(tc.wantAt) {
				t.Fatalf("stall event at = %v want %v", ns[0].At(), tc.wantAt)
			}
			if ns[0].Age() != now.Sub(old) {
				t.Fatalf("stall duration = %v want anchor age %v", ns[0].Age(), now.Sub(old))
			}
		})
	}
}

func TestRulesRunningBriefRowsForQueueAndChild(t *testing.T) {
	now := time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC)
	old := now.Add(-3 * time.Hour)
	for _, kind := range []string{"queue", "child"} {
		t.Run(kind, func(t *testing.T) {
			r := runWith(func(r *runWire) {
				r.Status = "running"
				r.Kind = kind
				r.StartedAt = tISO(old)
			})
			ns := derive(tasksWith(r), rulesConfig{Now: now, IncludeRunning: true})
			if len(ns) != 1 || ns[0].Kind() != KindRunning || ns[0].Severity() != SeverityLow {
				t.Fatalf("%s must stay a low briefing row, got %+v", kind, ns)
			}
			if !ns[0].durationless {
				t.Fatalf("%s row without runningSince must be durationless", kind)
			}
			if !ns[0].At().Equal(old) {
				t.Fatalf("%s event time = %v want startedAt %v", kind, ns[0].At(), old)
			}
		})
	}
}

// Fix s3-10 #4: anchorless running rows are cut by maxAge on updatedAt, else
// startedAt, and render the no-duration variant.
func TestRulesAnchorlessRunningAgeCut(t *testing.T) {
	now := time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC)
	cfg := rulesConfig{Now: now, MaxAge: MaxAgeDefault, IncludeRunning: true}

	t.Run("updatedAt old enough cuts even if startedAt is recent", func(t *testing.T) {
		r := runWith(func(r *runWire) {
			r.Status = "running"
			r.Kind = RunKindChild
			r.StartedAt = tISO(now.Add(-time.Hour))
			r.UpdatedAt = tISO(now.Add(-25 * time.Hour))
		})
		if ns := derive(tasksWith(r), cfg); len(ns) != 0 {
			t.Fatalf("updatedAt 25h old must cut the row: %+v", ns)
		}
	})
	t.Run("updatedAt inside window kept and uses updatedAt", func(t *testing.T) {
		updated := now.Add(-23 * time.Hour)
		r := runWith(func(r *runWire) {
			r.Status = "running"
			r.Kind = RunKindQueue
			r.StartedAt = tISO(now.Add(-48 * time.Hour))
			r.UpdatedAt = tISO(updated)
		})
		ns := derive(tasksWith(r), cfg)
		if len(ns) != 1 || !ns[0].durationless || !ns[0].At().Equal(updated) {
			t.Fatalf("row kept on updatedAt: %+v", ns)
		}
	})
	t.Run("no updatedAt falls back to startedAt", func(t *testing.T) {
		started := now.Add(-25 * time.Hour)
		r := runWith(func(r *runWire) {
			r.Status = "running"
			r.Kind = RunKindChild
			r.StartedAt = tISO(started)
		})
		if ns := derive(tasksWith(r), cfg); len(ns) != 0 {
			t.Fatalf("startedAt 25h old must cut the row: %+v", ns)
		}
	})
	t.Run("exactly maxAge is kept", func(t *testing.T) {
		r := runWith(func(r *runWire) {
			r.Status = "running"
			r.Kind = RunKindChild
			r.UpdatedAt = tISO(now.Add(-MaxAgeDefault))
		})
		if ns := derive(tasksWith(r), cfg); len(ns) != 1 {
			t.Fatalf("exactly 24h must be retained: %+v", ns)
		}
	})
	t.Run("no usable time stays sayable", func(t *testing.T) {
		r := runWith(func(r *runWire) { r.Status = "running"; r.Kind = RunKindChild })
		ns := derive(tasksWith(r), cfg)
		if len(ns) != 1 || !ns[0].durationless {
			t.Fatalf("timeless running row must survive without duration: %+v", ns)
		}
	})
}

// Fix s3-10 #6: a queue wrapper and its child reporting the same outcome must
// collapse to the child's notice only.
func TestRulesDedupesQueueAndChild(t *testing.T) {
	now := time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC)
	finished := now.Add(-3 * time.Minute)
	queue := runWire{
		RunID: "q-pingu", Name: "pingu-dnswatch", Kind: RunKindQueue, Status: "done",
		ReportPath: "/tmp/pingu-report.md", FinishedAt: tISO(finished),
	}
	child := runWire{
		RunID: "c-pingu", Name: "pingu-dnswatch-child", Kind: RunKindChild, ParentRunID: "q-pingu",
		Status: "done", ReportPath: "/tmp/pingu-report.md", FinishedAt: tISO(finished),
	}

	t.Run("same report path and parent link keeps child", func(t *testing.T) {
		ns := Notices(tasksWith(queue, child), now)
		if len(ns) != 1 {
			t.Fatalf("want exactly one notice, got %+v", ns)
		}
		if ns[0].RunID() != "c-pingu" {
			t.Fatalf("survivor must be the child: %+v", ns[0])
		}
	})

	t.Run("same report path without parent link still dedupes", func(t *testing.T) {
		q := queue
		c := child
		c.ParentRunID = ""
		ns := Notices(tasksWith(q, c), now)
		if len(ns) != 1 || ns[0].RunID() != "c-pingu" {
			t.Fatalf("path match alone must drop the queue row: %+v", ns)
		}
	})

	t.Run("parent link same kind without shared path dedupes", func(t *testing.T) {
		q := runWire{
			RunID: "q2", Kind: RunKindQueue, Status: "failed",
			FinishedAt: tISO(finished),
		}
		c := runWire{
			RunID: "c2", Kind: RunKindChild, ParentRunID: "q2", Status: "failed",
			FinishedAt: tISO(finished),
		}
		ns := Notices(tasksWith(q, c), now)
		if len(ns) != 1 || ns[0].RunID() != "c2" {
			t.Fatalf("linked same-kind pair must keep child only: %+v", ns)
		}
	})

	t.Run("different kinds are both kept", func(t *testing.T) {
		q := runWire{
			RunID: "q3", Kind: RunKindQueue, Status: "done",
			ReportPath: "/tmp/a.md", FinishedAt: tISO(finished),
		}
		c := runWire{
			RunID: "c3", Kind: RunKindChild, ParentRunID: "q3", Status: "failed",
			FinishedAt: tISO(finished),
		}
		ns := Notices(tasksWith(q, c), now)
		if len(ns) != 2 {
			t.Fatalf("different kinds must not dedupe: %+v", ns)
		}
	})

	t.Run("empty report paths do not match on path alone", func(t *testing.T) {
		q := runWire{RunID: "q4", Kind: RunKindQueue, Status: "done", FinishedAt: tISO(finished)}
		c := runWire{RunID: "c4", Kind: RunKindChild, Status: "done", FinishedAt: tISO(finished)}
		ns := Notices(tasksWith(q, c), now)
		if len(ns) != 2 {
			t.Fatalf("two report-less done rows must stay distinct: %+v", ns)
		}
	})

	t.Run("different tasks with coincident clocks collapse to the child", func(t *testing.T) {
		tasks := []taskWire{
			{TaskID: "t-a", Runs: []runWire{queue}},
			{TaskID: "t-b", Runs: []runWire{child}},
		}
		ns := Notices(tasks, now)
		if len(ns) != 1 || ns[0].RunID() != "c-pingu" {
			t.Fatalf("coincident cross-task queue/child pair must collapse to the child: %+v", ns)
		}
	})

	t.Run("different tasks two hours apart stay two", func(t *testing.T) {
		// Unrelated rows (no parent link): the cross-task window decides, and
		// a real re-run hours apart is a separate event.
		q := queue
		c := child
		c.ParentRunID = ""
		c.FinishedAt = tISO(finished.Add(-2 * time.Hour))
		tasks := []taskWire{
			{TaskID: "t-a", Runs: []runWire{q}},
			{TaskID: "t-b", Runs: []runWire{c}},
		}
		ns := Notices(tasks, now)
		if len(ns) != 2 {
			t.Fatalf("cross-task rows 2 h apart must stay distinct: %+v", ns)
		}
	})
}

// s3-14: the cross-task shared-report rule ports eva's s3-13 collapse. The
// live pingu-dnswatch duplicate (read-only core GET, 2026-12-16) is two child
// runs in two tasks with different parents, the same reportPath and the same
// finishedAt.
func TestRulesCrossTaskSharedReportDedupe(t *testing.T) {
	now := time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC)
	report := "/Users/bytedance/Documents/Pingu/.pingu-briefs/report-dnswatch-fix-1216.md"
	liveFinished := time.Date(2026, 12, 15, 15, 6, 6, 114000000, time.UTC)

	livePair := func() []taskWire {
		return []taskWire{
			{TaskID: "task_ee5ada3297a40842", Title: "pingu-dnswatch", Runs: []runWire{{
				RunID: "run_bfd3ab92db3c9197", ParentRunID: "run_d54b1751a0995820", Name: "pingu-dnswatch",
				Kind: RunKindChild, Status: "done", ReportPath: report, FinishedAt: tISO(liveFinished),
			}}},
			{TaskID: "task_c8423f0976caee6d", Title: "pingu-dnswatch", Runs: []runWire{{
				RunID: "run_4093d05dbe1576b1", ParentRunID: "run_6da2202f19acc54e", Name: "pingu-dnswatch",
				Kind: RunKindChild, Status: "done", ReportPath: report, FinishedAt: tISO(liveFinished),
			}}},
		}
	}

	t.Run("live pair in two tasks collapses to one", func(t *testing.T) {
		ns := Notices(livePair(), now)
		if len(ns) != 1 {
			t.Fatalf("live duplicate must yield one notice, got %+v", ns)
		}
		// Equal finishedAt and both children: smallest runId wins (byte order).
		if ns[0].ID() != "run_done:run_4093d05dbe1576b1" || ns[0].TaskID() != "task_c8423f0976caee6d" {
			t.Fatalf("tiebreak survivor wrong: %+v", ns[0])
		}
		if !ns[0].At().Equal(liveFinished) {
			t.Fatalf("survivor event at = %v want %v", ns[0].At(), liveFinished)
		}
	})

	t.Run("same report two hours apart in different tasks stays two", func(t *testing.T) {
		tasks := []taskWire{
			{TaskID: "task_t2", Runs: []runWire{{
				RunID: "run_late", Kind: RunKindChild, Status: "done", ReportPath: report,
				FinishedAt: tISO(now),
			}}},
			{TaskID: "task_t1", Runs: []runWire{{
				RunID: "run_early", Kind: RunKindChild, Status: "done", ReportPath: report,
				FinishedAt: tISO(now.Add(-2 * time.Hour)),
			}}},
		}
		ns := Notices(tasks, now)
		ids := map[string]bool{}
		for _, n := range ns {
			ids[n.ID()] = true
		}
		if len(ns) != 2 || !ids["run_done:run_early"] || !ids["run_done:run_late"] {
			t.Fatalf("far-apart cross-task runs must stay two, got %+v", ns)
		}
	})

	t.Run("missing finishedAt blocks cross-task collapse", func(t *testing.T) {
		closeAt := now.Add(-30 * time.Minute)
		tasks := []taskWire{
			{TaskID: "task_t1", Runs: []runWire{{
				RunID: "run_a", Kind: RunKindChild, Status: "done", ReportPath: report,
				FinishedAt: tISO(closeAt),
			}}},
			{TaskID: "task_t2", Runs: []runWire{{
				// updatedAt equals the other run's finishedAt, but the cross-task
				// clock is finishedAt alone: missing it must keep both.
				RunID: "run_b", Kind: RunKindChild, Status: "done", ReportPath: report,
				UpdatedAt: tISO(closeAt), StartedAt: tISO(now.Add(-time.Hour)),
			}}},
		}
		ns := Notices(tasks, now)
		ids := map[string]bool{}
		for _, n := range ns {
			ids[n.ID()] = true
		}
		if len(ns) != 2 || !ids["run_done:run_a"] || !ids["run_done:run_b"] {
			t.Fatalf("missing finishedAt must leave both notices, got %+v", ns)
		}
	})

	t.Run("within one task a two hour gap stays two (s3-16 one event rule)", func(t *testing.T) {
		tasks := []taskWire{{TaskID: "task_t1", Runs: []runWire{
			{RunID: "run_old", Kind: RunKindChild, Status: "done", ReportPath: report,
				FinishedAt: tISO(now.Add(-2 * time.Hour))},
			{RunID: "run_new", Kind: RunKindChild, Status: "done", ReportPath: report,
				FinishedAt: tISO(now.Add(-time.Minute))},
		}}}
		ns := Notices(tasks, now)
		ids := map[string]bool{}
		for _, n := range ns {
			ids[n.ID()] = true
		}
		if len(ns) != 2 || !ids["run_done:run_old"] || !ids["run_done:run_new"] {
			t.Fatalf("a hours-apart re-run inside one task is a new event, got %+v", ns)
		}
	})

	// s3-16 high #1: the owner re-runs the same brief in one task three hours
	// later and the re-run fails too. Both failures must be planned as pushes.
	t.Run("same task three hour failed re-run stays two", func(t *testing.T) {
		tasks := []taskWire{{TaskID: "task_t1", Runs: []runWire{
			{RunID: "run_first", Kind: RunKindChild, Status: "failed", ReportPath: report,
				FinishedAt: tISO(now.Add(-3*time.Hour - time.Minute))},
			{RunID: "run_second", Kind: RunKindChild, Status: "failed", ReportPath: report,
				FinishedAt: tISO(now.Add(-time.Minute))},
		}}}
		ns := Notices(tasks, now)
		if len(ns) != 2 {
			t.Fatalf("two failed re-runs 3 h apart must yield two notices, got %+v", ns)
		}
		g := NewGate(func() time.Time { return now })
		push, dropped := g.Plan(ns, now)
		if len(push) != 2 || len(dropped) != 0 {
			t.Fatalf("the two re-runs must plan two pushes, got push=%d dropped=%d", len(push), len(dropped))
		}
	})

	t.Run("within one task inside the window still collapses", func(t *testing.T) {
		tasks := []taskWire{{TaskID: "task_t1", Runs: []runWire{
			{RunID: "run_a", Kind: RunKindChild, Status: "failed", ReportPath: report,
				FinishedAt: tISO(now.Add(-59 * time.Second))},
			{RunID: "run_b", Kind: RunKindChild, Status: "failed", ReportPath: report,
				FinishedAt: tISO(now)},
		}}}
		ns := Notices(tasks, now)
		if len(ns) != 1 || ns[0].ID() != "run_failed:run_a" {
			t.Fatalf("same-task pair inside 60 s must collapse to earliest, got %+v", ns)
		}
		if want := []string{"run_a", "run_b"}; !slices.Equal(ns[0].memberRunIDs, want) {
			t.Fatalf("survivor members = %v want %v", ns[0].memberRunIDs, want)
		}
	})

	t.Run("exactly 60 s apart across tasks stays two", func(t *testing.T) {
		tasks := []taskWire{
			{TaskID: "task_t1", Runs: []runWire{{
				RunID: "run_a", Kind: RunKindChild, Status: "done", ReportPath: report,
				FinishedAt: tISO(now.Add(-3 * time.Minute)),
			}}},
			{TaskID: "task_t2", Runs: []runWire{{
				RunID: "run_b", Kind: RunKindChild, Status: "done", ReportPath: report,
				FinishedAt: tISO(now.Add(-2 * time.Minute)),
			}}},
		}
		if ns := Notices(tasks, now); len(ns) != 2 {
			t.Fatalf("exactly the window must stay two, got %+v", ns)
		}
	})

	t.Run("one second inside the window collapses", func(t *testing.T) {
		tasks := []taskWire{
			{TaskID: "task_t1", Runs: []runWire{{
				RunID: "run_a", Kind: RunKindChild, Status: "done", ReportPath: report,
				FinishedAt: tISO(now.Add(-59 * time.Second)),
			}}},
			{TaskID: "task_t2", Runs: []runWire{{
				RunID: "run_b", Kind: RunKindChild, Status: "done", ReportPath: report,
				FinishedAt: tISO(now),
			}}},
		}
		ns := Notices(tasks, now)
		if len(ns) != 1 || ns[0].ID() != "run_done:run_a" {
			t.Fatalf("inside the window must collapse to the earliest, got %+v", ns)
		}
	})
}

// s3-16 #3: a collapsed notice carries the run ids of every member. When the
// earlier-finishing member only appears on a later tick and takes over as
// survivor, the gate still settles the event through the member receipt.
func TestRulesCollapsedNoticeCarriesAllMemberRunIDs(t *testing.T) {
	now := time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC)
	report := "/Users/bytedance/Documents/Pingu/.pingu-briefs/report-dnswatch-fix-1216.md"
	bFinished := now.Add(-2 * time.Minute)
	aFinished := bFinished.Add(-5 * time.Second) // A is 5 s earlier

	tasks := []taskWire{
		{TaskID: "task_a", Runs: []runWire{{
			RunID: "run_a", Kind: RunKindChild, Status: "failed", ReportPath: report,
			FinishedAt: tISO(aFinished),
		}}},
		{TaskID: "task_b", Runs: []runWire{{
			RunID: "run_b", Kind: RunKindChild, Status: "failed", ReportPath: report,
			FinishedAt: tISO(bFinished),
		}}},
	}
	ns := Notices(tasks, now)
	if len(ns) != 1 {
		t.Fatalf("the 5 s pair must collapse to one notice, got %+v", ns)
	}
	// Earliest finishedAt wins, so A is the survivor.
	if ns[0].RunID() != "run_a" || ns[0].ID() != "run_failed:run_a" {
		t.Fatalf("survivor must be the earlier A: %+v", ns[0])
	}
	if want := []string{"run_a", "run_b"}; !slices.Equal(ns[0].memberRunIDs, want) {
		t.Fatalf("member run ids = %v want %v", ns[0].memberRunIDs, want)
	}
}

// Gate-level stable survivor: B is pushed first; when A (the earlier
// finisher) arrives with the group's member list, any-member receipt blocks
// the push, including after a store reload. Committing a collapsed group
// writes receipts for all members.
func TestGateStableSurvivorMemberReceipts(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC)
	st := newMemStore()
	g := NewGate(func() time.Time { return now })

	bOnly := testRunNotice(KindFailed, "run_b", now.Add(-2*time.Minute))
	push, _ := g.Plan([]Notice{bOnly}, now)
	if len(push) != 1 {
		t.Fatalf("tick 1: want one push, got %d", len(push))
	}
	g.CommitPushed(push[0], now)
	if err := g.Save(ctx, st); err != nil {
		t.Fatal(err)
	}

	// Tick 2: A finished 5 s earlier and collapses with B into A's notice.
	aEarlier := testRunNotice(KindFailed, "run_a", now.Add(-2*time.Minute-5*time.Second))
	aEarlier.memberRunIDs = []string{"run_a", "run_b"}
	if push2, _ := g.Plan([]Notice{aEarlier}, now.Add(11*time.Minute)); len(push2) != 0 {
		t.Fatalf("tick 2: any-member receipt must block the survivor flip, got %d", len(push2))
	}

	// After a store reload the member receipt still blocks it.
	g2 := NewGate(func() time.Time { return now.Add(12 * time.Minute) })
	if err := g2.Load(ctx, st); err != nil {
		t.Fatal(err)
	}
	if push3, _ := g2.Plan([]Notice{aEarlier}, now.Add(12*time.Minute)); len(push3) != 0 {
		t.Fatalf("reload: member receipt must still block, got %d pushes", len(push3))
	}

	// A genuinely fresh collapsed group commits receipts for every member.
	g3 := NewGate(func() time.Time { return now })
	collapsed := testRunNotice(KindFailed, "run_c", now)
	collapsed.memberRunIDs = []string{"run_c", "run_d"}
	push4, _ := g3.Plan([]Notice{collapsed}, now)
	if len(push4) != 1 {
		t.Fatalf("fresh collapsed group should plan one push, got %d", len(push4))
	}
	g3.CommitPushed(push4[0], now)
	for _, id := range []string{"run_failed:run_c", "run_failed:run_d"} {
		if _, ok := g3.Seen(id); !ok {
			t.Fatalf("commit must write receipt for all members, missing %s", id)
		}
	}
	// Either member's standalone notice is then settled.
	for _, member := range []string{"run_c", "run_d"} {
		n := testRunNotice(KindFailed, member, now)
		if p, _ := g3.Plan([]Notice{n}, now); len(p) != 0 {
			t.Fatalf("member %s receipt must settle the run, got %d push", member, len(p))
		}
	}
}

func TestRunWireDecodesOptionalTimingFields(t *testing.T) {
	raw := []byte(`{"runId":"r9","kind":"child","status":"running",` +
		`"startedAt":"2026-12-15T07:00:00Z","runningSince":"2026-12-15T09:00:00Z",` +
		`"scheduledStartAt":"2026-12-15T08:30:00Z"}`)
	var r runWire
	if err := json.Unmarshal(raw, &r); err != nil {
		t.Fatal(err)
	}
	if got, ok := r.RunningSince.time(); !ok || !got.Equal(time.Date(2026, 12, 15, 9, 0, 0, 0, time.UTC)) {
		t.Fatalf("runningSince = %v ok=%v", got, ok)
	}
	if got, ok := r.ScheduledStartAt.time(); !ok || !got.Equal(time.Date(2026, 12, 15, 8, 30, 0, 0, time.UTC)) {
		t.Fatalf("scheduledStartAt = %v ok=%v", got, ok)
	}
	if anchor, ok := stallAnchor(r); !ok || !anchor.Equal(time.Date(2026, 12, 15, 9, 0, 0, 0, time.UTC)) {
		t.Fatalf("runningSince must win as anchor: %v ok=%v", anchor, ok)
	}
}

// s3-16 #2: `finished` means ended with the named report not ready, so the
// rule keys on a non-empty reportPath (the path the brief named) and a
// ≥15 min age. A run with no reportPath was never meant to report and is
// silent; briefPath is no longer required.
func TestRulesNoReportBoundariesAndQueue(t *testing.T) {
	now := time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC)
	base := func(mod func(*runWire)) runWire {
		return runWith(func(r *runWire) {
			r.Status = "finished"
			r.Kind = "direct"
			// The report path the brief named; `finished` proves it is missing.
			r.ReportPath = "/tmp/report.md"
			r.FinishedAt = tISO(now.Add(-time.Minute))
			mod(r)
		})
	}
	// 14 minutes: too fresh.
	if ns := Notices(tasksWith(base(func(r *runWire) { r.FinishedAt = tISO(now.Add(-14 * time.Minute)) })), now); len(ns) != 0 {
		t.Fatalf("14m should be excluded: %+v", ns)
	}
	// Exactly 15 minutes: included, medium.
	ns := Notices(tasksWith(base(func(r *runWire) { r.FinishedAt = tISO(now.Add(-15 * time.Minute)) })), now)
	if len(ns) != 1 || ns[0].Kind() != KindNoReport || ns[0].Severity() != SeverityMedium || ns[0].High() {
		t.Fatalf("15m no-report mismatch: %+v", ns)
	}
	// Queue runs are excluded even when old and report-bearing.
	if ns := Notices(tasksWith(base(func(r *runWire) {
		r.Kind = "queue"
		r.FinishedAt = tISO(now.Add(-2 * time.Hour))
	})), now); len(ns) != 0 {
		t.Fatalf("queue run must be excluded: %+v", ns)
	}
	// No reportPath means the brief named no report: never a notice, even
	// with a briefPath and an old finish.
	if ns := Notices(tasksWith(base(func(r *runWire) {
		r.ReportPath = ""
		r.BriefPath = "/tmp/brief.md"
		r.FinishedAt = tISO(now.Add(-2 * time.Hour))
	})), now); len(ns) != 0 {
		t.Fatalf("report-less finished run must be excluded: %+v", ns)
	}
	// A reportPath fires without a briefPath: the path itself is the signal.
	if ns := Notices(tasksWith(base(func(r *runWire) {
		r.BriefPath = ""
		r.FinishedAt = tISO(now.Add(-2 * time.Hour))
	})), now); len(ns) != 1 || ns[0].Kind() != KindNoReport {
		t.Fatalf("reportPath without briefPath must still fire: %+v", ns)
	}
	// Child kind is still eligible (only queue is excluded).
	if ns := Notices(tasksWith(base(func(r *runWire) {
		r.Kind = "child"
		r.FinishedAt = tISO(now.Add(-20 * time.Minute))
	})), now); len(ns) != 1 || ns[0].Kind() != KindNoReport {
		t.Fatalf("child kind should be eligible: %+v", ns)
	}
	// Missing end clock cannot meet the 15 min threshold.
	if ns := Notices(tasksWith(base(func(r *runWire) {
		r.FinishedAt = isoTime{}
		r.UpdatedAt = isoTime{}
	})), now); len(ns) != 0 {
		t.Fatalf("finished run without any end clock must be excluded: %+v", ns)
	}
}

// s3-17: the new rule fired twice on live queue children whose finishedAt
// predates startedAt (a queue child created later from an older log). Both
// records are replayed exactly as the core GET returned them.
func TestRulesNoReportImpossibleClockLiveRecords(t *testing.T) {
	now := time.Date(2026, 12, 15, 18, 35, 0, 0, time.UTC) // 2026-12-16 02:35 CST
	raw := []byte(`{"tasks":[
		{"taskId":"eva-tasks2","title":"eva-tasks2","runs":[{
			"runId":"eva-tasks2-child","name":"eva-tasks2","kind":"child","status":"finished",
			"briefPath":"/logs/eva-tasks2/brief.md","reportPath":"/logs/eva-tasks2/report.md",
			"startedAt":"2026-12-15T14:03:26.314Z","finishedAt":"2026-12-15T13:25:00.000Z"
		}]},
		{"taskId":"pingu-verify","title":"pingu-verify","runs":[{
			"runId":"pingu-verify-child","name":"pingu-verify","kind":"child","status":"finished",
			"briefPath":"/logs/pingu-verify/brief.md","reportPath":"/logs/pingu-verify/report.md",
			"startedAt":"2026-12-15T14:38:36.576Z","finishedAt":"2026-12-15T07:30:12.000Z"
		}]}
	]}`)
	var payload tasksResponse
	if err := json.Unmarshal(raw, &payload); err != nil {
		t.Fatal(err)
	}
	if ns := Notices(payload.Tasks, now); len(ns) != 0 {
		t.Fatalf("inverted-clock live records must produce no notices, got %+v", ns)
	}

	// A normal run (finished after started, report named but absent, ≥15 min)
	// still fires exactly one.
	normal := runWith(func(r *runWire) {
		r.Status = "finished"
		r.Kind = "child"
		r.ReportPath = "/tmp/eva-s3-17-normal-report.md"
		r.StartedAt = tISO(now.Add(-2 * time.Hour))
		r.FinishedAt = tISO(now.Add(-30 * time.Minute))
	})
	if ns := Notices(tasksWith(normal), now); len(ns) != 1 || ns[0].Kind() != KindNoReport {
		t.Fatalf("normal finished run should fire one no-report notice: %+v", ns)
	}

	// The inversion guard is strict and needs both clocks: equal timestamps
	// are not inverted, and a missing startedAt leaves the rule active.
	equal := runWith(func(r *runWire) {
		r.Status = "finished"
		r.Kind = "direct"
		r.ReportPath = "/tmp/eva-s3-17-equal.md"
		r.StartedAt = tISO(now.Add(-30 * time.Minute))
		r.FinishedAt = tISO(now.Add(-30 * time.Minute))
	})
	if ns := Notices(tasksWith(equal), now); len(ns) != 1 || ns[0].Kind() != KindNoReport {
		t.Fatalf("equal started/finished clocks must still fire: %+v", ns)
	}
	missingStart := runWith(func(r *runWire) {
		r.Status = "finished"
		r.Kind = "direct"
		r.ReportPath = "/tmp/eva-s3-17-nostart.md"
		r.StartedAt = isoTime{}
		r.FinishedAt = tISO(now.Add(-30 * time.Minute))
	})
	if ns := Notices(tasksWith(missingStart), now); len(ns) != 1 || ns[0].Kind() != KindNoReport {
		t.Fatalf("missing startedAt must not suppress the rule: %+v", ns)
	}
}

func TestRulesDone(t *testing.T) {
	now := time.Now()
	r := runWith(func(r *runWire) {
		r.Status = "done"
		r.ReportPath = "/tmp/out.md"
		r.FinishedAt = tISO(now.Add(-time.Minute))
	})
	ns := Notices(tasksWith(r), now)
	if len(ns) != 1 || ns[0].Kind() != KindDone || ns[0].Severity() != SeverityLow {
		t.Fatalf("done mismatch: %+v", ns)
	}
	if ns[0].ReportPath() != "/tmp/out.md" {
		t.Fatalf("report path not carried: %q", ns[0].ReportPath())
	}
}

func TestRules24HourCutIsStrict(t *testing.T) {
	now := time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC)
	mk := func(age time.Duration) []Notice {
		r := runWith(func(r *runWire) {
			r.Status = "failed"
			r.FinishedAt = tISO(now.Add(-age))
		})
		return Notices(tasksWith(r), now)
	}
	if ns := mk(24 * time.Hour); len(ns) != 1 {
		t.Fatalf("exactly 24h must be retained, got %d", len(ns))
	}
	if ns := mk(24*time.Hour + time.Second); len(ns) != 0 {
		t.Fatalf("older than 24h must be cut, got %+v", ns)
	}
}

func TestRulesEmptyRunIDAndUnknownStatus(t *testing.T) {
	now := time.Now()
	r := runWith(func(r *runWire) { r.RunID = ""; r.Status = "failed" })
	if ns := Notices(tasksWith(r), now); len(ns) != 0 {
		t.Fatalf("empty runId must be skipped: %+v", ns)
	}
	for _, st := range []string{"queued", "unknown", ""} {
		r := runWith(func(r *runWire) { r.Status = st })
		if ns := Notices(tasksWith(r), now); len(ns) != 0 {
			t.Fatalf("status %q must produce no notice: %+v", st, ns)
		}
	}
}

func TestRunNameResolution(t *testing.T) {
	now := time.Now()
	cases := []struct {
		name string
		run  runWire
		want string
	}{
		{"run.name wins", runWire{RunID: "id", Name: "  My Run  "}, "My Run"},
		{"brief basename", runWire{RunID: "id", BriefPath: "/a/briefs/2026-12-15-do-thing.md"}, "2026-12-15-do-thing"},
		{"runId fallback", runWire{RunID: "run-9"}, "run-9"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tc.run.Status = "done"
			tc.run.FinishedAt = tISO(now)
			ns := Notices(tasksWith(tc.run), now)
			if len(ns) != 1 || ns[0].Name() != tc.want {
				t.Fatalf("name = %q, want %q (ns=%+v)", func() string {
					if len(ns) > 0 {
						return ns[0].Name()
					}
					return ""
				}(), tc.want, ns)
			}
		})
	}
	// The last-resort name is only reachable through runNameOf directly:
	// Derive skips runs with no runId before naming them.
	if got := runNameOf(runWire{}); got != "run" {
		t.Fatalf("empty name fallback = %q want run", got)
	}
}

func TestDurationLabel(t *testing.T) {
	cases := []struct {
		d    time.Duration
		want string
	}{
		{0, "0m"},
		{45 * time.Minute, "45m"},
		{45*time.Minute + 59*time.Second, "45m"}, // floored
		{120 * time.Minute, "2h0m"},
		{130 * time.Minute, "2h10m"},
		{24*time.Hour + 5*time.Minute, "24h5m"},
	}
	for _, tc := range cases {
		if got := DurationLabel(tc.d); got != tc.want {
			t.Errorf("DurationLabel(%v) = %q want %q", tc.d, got, tc.want)
		}
	}
}

func TestIsoTimeToleratesVariants(t *testing.T) {
	for _, raw := range []string{`""`, `"null"`, `"2026-12-15T09:00:00Z"`, `"2026-12-15 09:00:00"`, `"not-a-time"`} {
		var v isoTime
		if err := v.UnmarshalJSON([]byte(raw)); err != nil {
			t.Fatalf("UnmarshalJSON(%s): %v", raw, err)
		}
	}
	var empty isoTime
	if _, ok := empty.time(); ok {
		t.Fatal("zero isoTime must report not-ok")
	}
}
