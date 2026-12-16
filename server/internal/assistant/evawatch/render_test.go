package evawatch

import (
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/i18n"
)

func mkNotice(kind, name string, mod func(*Notice)) Notice {
	n := Notice{id: kind + ":x", kind: kind, name: name, severity: SeverityLow, at: time.Now()}
	if mod != nil {
		mod(&n)
	}
	return n
}

func TestRenderNoticeZhExact(t *testing.T) {
	cases := []struct {
		name string
		n    Notice
		want string
	}{
		{
			"failed with title",
			mkNotice(KindFailed, "build", func(n *Notice) { n.title = "Ship it" }),
			"build 失败（Ship it）",
		},
		{
			"failed without title",
			mkNotice(KindFailed, "build", nil),
			"build 失败",
		},
		{
			"stalled duration",
			mkNotice(KindStalled, "long-run", func(n *Notice) { n.age = 2*time.Hour + 10*time.Minute }),
			"long-run 已运行 2h10m 仍未结束",
		},
		{
			"stalled under hour",
			mkNotice(KindStalled, "r", func(n *Notice) { n.age = 45 * time.Minute }),
			"r 已运行 45m 仍未结束",
		},
		{
			"no report",
			mkNotice(KindNoReport, "quiet", nil),
			"quiet 结束但没有报告",
		},
		{
			"done with report",
			mkNotice(KindDone, "ok", func(n *Notice) { n.reportPath = "/tmp/out.md" }),
			"ok 完成，报告：/tmp/out.md",
		},
		{
			"done without report",
			mkNotice(KindDone, "ok", nil),
			"ok 完成",
		},
		{
			"still running",
			mkNotice(KindRunning, "work", func(n *Notice) { n.age = 30 * time.Minute }),
			"work 仍在运行（已运行 30m）",
		},
		{
			"still running without duration",
			mkNotice(KindRunning, "queue-x", func(n *Notice) { n.durationless = true }),
			"queue-x 仍在运行",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := RenderNotice(i18n.ZhHans, tc.n); got != tc.want {
				t.Fatalf("RenderNotice = %q want %q", got, tc.want)
			}
		})
	}
}

func TestRenderRunningNoDurationAllLangs(t *testing.T) {
	n := mkNotice(KindRunning, "queue-x", func(n *Notice) { n.durationless = true })
	want := map[i18n.Lang]string{
		i18n.ZhHans: "queue-x 仍在运行",
		i18n.En:     "queue-x is still running",
		i18n.Ja:     "queue-x はまだ実行中",
	}
	for l, w := range want {
		if got := RenderNotice(l, n); got != w {
			t.Errorf("%s: %q want %q", l, got, w)
		}
	}
}

func TestRenderGroupZh(t *testing.T) {
	single := Group{id: "eva:run_failed:r1", notices: []Notice{
		mkNotice(KindFailed, "solo", func(n *Notice) { n.title = "T" }),
	}}
	if got := RenderGroup(i18n.ZhHans, single); got != "solo 失败（T）" {
		t.Fatalf("singleton group must be one line: %q", got)
	}

	failed := Group{id: "eva:group:abcdef012345", notices: []Notice{
		mkNotice(KindFailed, "a", nil),
		mkNotice(KindFailed, "b", nil),
	}}
	want := "2 个 run 失败：\na 失败\nb 失败"
	if got := RenderGroup(i18n.ZhHans, failed); got != want {
		t.Fatalf("failed group = %q want %q", got, want)
	}

	stalled := Group{notices: []Notice{
		mkNotice(KindStalled, "a", func(n *Notice) { n.age = 130 * time.Minute }),
		mkNotice(KindStalled, "b", func(n *Notice) { n.age = 120 * time.Minute }),
	}}
	if got := RenderGroup(i18n.ZhHans, stalled); !strings.HasPrefix(got, "2 个 run 运行过久：\n") {
		t.Fatalf("stalled header wrong: %q", got)
	}

	mixed := Group{notices: []Notice{
		mkNotice(KindFailed, "a", nil),
		mkNotice(KindNoReport, "b", nil),
	}}
	if got := RenderGroup(i18n.ZhHans, mixed); !strings.HasPrefix(got, "2 个 run 有新情况：\n") {
		t.Fatalf("mixed header wrong: %q", got)
	}

	if got := RenderGroup(i18n.ZhHans, Group{}); got != "" {
		t.Fatalf("empty group must render empty: %q", got)
	}
}

func TestDigestLinesZh(t *testing.T) {
	// Counts are the core's whole-window totals (computed before the entries
	// cap), so they deliberately exceed the few entries below.
	d := &Digest{
		writtenCount:    9,
		supersededCount: 4,
		forgottenCount:  5,
		entries: []DigestEntry{
			{action: "written", content: ""}, // a null content decodes to "" and is skipped
			{action: "written", content: "偏好深色"},
			{action: "dropped", content: "丢弃的一条不得出现"},
			{action: "written", content: "第二条"},
			{action: "written", content: "第三条"},
			{action: "written", content: "第四条"},
			{action: "restored", content: "恢复的一条不得出现"},
			{action: "superseded", content: "改掉习惯"},
			{action: "forgotten", content: "忘掉旧地址"},
			{action: "forgotten", content: "第二条忘"},
		},
	}
	lines := digestLines(i18n.ZhHans, d)
	// One headline + up to three learned examples + one changed (old wording).
	// Forgotten entries contribute their count to the headline but never a line.
	if len(lines) != 1+3+1 {
		t.Fatalf("lines = %d %v", len(lines), lines)
	}
	wantHead := "这段时间我记住了 9 条 / 改掉了 4 条 / 忘掉了 5 条"
	if lines[0] != wantHead {
		t.Fatalf("summary = %q want %q", lines[0], wantHead)
	}
	if lines[1] != "记住：偏好深色" || lines[2] != "记住：第二条" || lines[3] != "记住：第三条" {
		t.Fatalf("learned example lines wrong: %v", lines)
	}
	if lines[4] != "旧说法（已改掉）：改掉习惯" {
		t.Fatalf("changed example must label the old text: %q", lines[4])
	}
	// Only three examples per category survive; dropped/restored/null never render.
	for _, l := range lines {
		if strings.Count(l, "第四条") > 0 {
			t.Fatalf("fourth learned example must be capped: %v", lines)
		}
		if strings.Contains(l, "不得出现") {
			t.Fatalf("dropped/restored entries must be ignored: %v", lines)
		}
		// Forgotten content is private: the deleted/suppressed texts must never appear.
		if strings.Contains(l, "忘掉旧地址") || strings.Contains(l, "第二条忘") || strings.Contains(l, "忘掉：") {
			t.Fatalf("forgotten text must be count-only: %v", lines)
		}
	}
	if !strings.Contains(lines[0], "忘掉了 5 条") {
		t.Fatalf("forgotten count must remain in the headline: %q", lines[0])
	}

	if got := digestLines(i18n.ZhHans, &Digest{}); got != nil {
		t.Fatalf("zero digest must render nil, got %v", got)
	}
	if got := digestLines(i18n.ZhHans, nil); got != nil {
		t.Fatalf("nil digest must render nil, got %v", got)
	}
}

func TestBriefWindowStart(t *testing.T) {
	now := time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC) // Wednesday
	loc := time.UTC
	// A valid past checkpoint wins.
	cp := now.Add(-2 * time.Hour)
	if got := BriefWindowStart(cp, now, loc); !got.Equal(cp) {
		t.Fatalf("valid checkpoint = %v want %v", got, cp)
	}
	// Zero / future checkpoint falls back to 24 h.
	if got := BriefWindowStart(time.Time{}, now, loc); !got.Equal(now.Add(-24 * time.Hour)) {
		t.Fatalf("zero checkpoint = %v want 24h", got)
	}
	future := now.Add(time.Hour)
	if got := BriefWindowStart(future, now, loc); !got.Equal(now.Add(-24 * time.Hour)) {
		t.Fatalf("future checkpoint = %v want 24h", got)
	}
	// Monday in the supplied loc uses 7 d.
	monday := time.Date(2026, 12, 14, 10, 0, 0, 0, time.UTC)
	if monday.Weekday() != time.Monday {
		t.Fatalf("fixture weekday = %v", monday.Weekday())
	}
	if got := BriefWindowStart(time.Time{}, monday, loc); !got.Equal(monday.Add(-7 * 24 * time.Hour)) {
		t.Fatalf("monday window = %v want 7d", got)
	}
	// Monday with a recent Sunday checkpoint: take the earlier of checkpoint
	// and now-7d, which is now-7d, so the weekend is still covered.
	sunday := monday.Add(-24 * time.Hour)
	if sunday.Weekday() != time.Sunday {
		t.Fatalf("sunday fixture weekday = %v", sunday.Weekday())
	}
	if got := BriefWindowStart(sunday, monday, loc); !got.Equal(monday.Add(-7 * 24 * time.Hour)) {
		t.Fatalf("sunday checkpoint on monday = %v want %v", got, monday.Add(-7*24*time.Hour))
	}
	// Monday with an older checkpoint (>7d): the checkpoint itself is earlier.
	oldCP := monday.Add(-10 * 24 * time.Hour)
	if got := BriefWindowStart(oldCP, monday, loc); !got.Equal(oldCP) {
		t.Fatalf("old checkpoint on monday = %v want %v", got, oldCP)
	}
	// A future checkpoint on Monday falls back to now-7d.
	if got := BriefWindowStart(monday.Add(time.Hour), monday, loc); !got.Equal(monday.Add(-7 * 24 * time.Hour)) {
		t.Fatalf("future monday checkpoint = %v want 7d", got)
	}
	// nil loc must not panic and defaults to Local (same 24 h rule).
	if got := BriefWindowStart(time.Time{}, now, nil); got.IsZero() {
		t.Fatal("nil loc must resolve a non-zero window")
	}
}

func TestBriefTaskLinesCapAndOrder(t *testing.T) {
	now := time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)
	at := func(min int) time.Time { return now.Add(-time.Duration(min) * time.Minute) }
	ns := []Notice{
		mkNotice(KindDone, "low-old", func(n *Notice) { n.severity = SeverityLow; n.at = at(200) }),
		mkNotice(KindNoReport, "med-old", func(n *Notice) { n.severity = SeverityMedium; n.at = at(90) }),
		mkNotice(KindFailed, "high-old", func(n *Notice) { n.severity = SeverityHigh; n.at = at(120) }),
		mkNotice(KindFailed, "high-new", func(n *Notice) { n.severity = SeverityHigh; n.at = at(10) }),
		mkNotice(KindStalled, "high-mid", func(n *Notice) { n.severity = SeverityHigh; n.at = at(40) }),
		mkNotice(KindDone, "low-new", func(n *Notice) { n.severity = SeverityLow; n.at = at(5) }),
	}
	lines := briefTaskLines(i18n.ZhHans, ns, now)
	if len(lines) != BriefTaskLinesMax {
		t.Fatalf("cap = %d lines, want %d: %v", len(lines), BriefTaskLinesMax, lines)
	}
	// Highs first, newest event first among highs: high-new (10m), high-mid (40m), high-old (120m).
	if !strings.Contains(lines[0], "high-new") || !strings.Contains(lines[1], "high-mid") || !strings.Contains(lines[2], "high-old") {
		t.Fatalf("high ordering wrong: %v", lines)
	}
	// Medium then low fill the remaining two slots; low-old (200m) loses to low-new.
	if !strings.Contains(lines[3], "med-old") || !strings.Contains(lines[4], "low-new") {
		t.Fatalf("medium/low ordering wrong: %v", lines)
	}
}

func TestBriefTaskLinesClip(t *testing.T) {
	long := strings.Repeat("字", 300)
	n := mkNotice(KindFailed, long, func(n *Notice) { n.title = long })
	// The name itself is rendered; clipRunes is applied to the whole line.
	lines := briefTaskLines(i18n.ZhHans, []Notice{n}, time.Now())
	if len(lines) != 1 {
		t.Fatalf("want one line, got %v", lines)
	}
	if r := []rune(lines[0]); len(r) > lineClipRunes {
		t.Fatalf("line %d runes exceeds cap %d", len(r), lineClipRunes)
	}
	if !strings.HasSuffix(lines[0], "…") {
		t.Fatalf("clipped line must end with ellipsis: %q", lines[0])
	}
}

func TestRenderEnglishAndJapaneseNoPlaceholders(t *testing.T) {
	n := mkNotice(KindFailed, "build", func(n *Notice) { n.title = "Ship" })
	for _, l := range []i18n.Lang{i18n.En, i18n.Ja} {
		got := RenderNotice(l, n)
		if strings.Contains(got, "{") || strings.Contains(got, "}") {
			t.Errorf("%s: unresolved placeholder in %q", l, got)
		}
		if got == "" || got == "build" {
			t.Errorf("%s: translation missing/fallback: %q", l, got)
		}
	}
	d := &Digest{writtenCount: 1, entries: []DigestEntry{{action: "written", content: "x"}}}
	for _, l := range []i18n.Lang{i18n.En, i18n.Ja} {
		lines := digestLines(l, d)
		for _, line := range lines {
			if strings.Contains(line, "{") {
				t.Errorf("%s: unresolved placeholder in %q", l, line)
			}
		}
	}
}
