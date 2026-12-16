package evawatch

import (
	"sort"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/i18n"
)

// RenderNotice renders one notice as the localized line. The zh-Hans values are
// the canonical Chinese lines of scripts/cc/eva-cc-notices.mjs.
func RenderNotice(l i18n.Lang, n Notice) string {
	switch n.Kind() {
	case KindFailed:
		if n.Title() != "" {
			return i18n.T(l, "assistant-eva.failed_with_title", i18n.Args{"name": n.Name(), "title": n.Title()})
		}
		return i18n.T(l, "assistant-eva.failed", i18n.Args{"name": n.Name()})
	case KindStalled:
		return i18n.T(l, "assistant-eva.stalled", i18n.Args{"name": n.Name(), "duration": DurationLabel(n.Age())})
	case KindNoReport:
		return i18n.T(l, "assistant-eva.no_report", i18n.Args{"name": n.Name()})
	case KindDone:
		if n.ReportPath() != "" {
			return i18n.T(l, "assistant-eva.done_with_report", i18n.Args{"name": n.Name(), "path": n.ReportPath()})
		}
		return i18n.T(l, "assistant-eva.done", i18n.Args{"name": n.Name()})
	case KindRunning:
		if n.durationless {
			return i18n.T(l, "assistant-eva.still_running_no_duration", i18n.Args{"name": n.Name()})
		}
		return i18n.T(l, "assistant-eva.still_running", i18n.Args{"name": n.Name(), "duration": DurationLabel(n.Age())})
	default:
		return n.Name()
	}
}

// RenderGroup renders one coalesced push: a count header for a multi-notice
// group, then the self-contained lines.
func RenderGroup(l i18n.Lang, g Group) string {
	ns := g.Notices()
	if len(ns) == 0 {
		return ""
	}
	if len(ns) == 1 {
		return RenderNotice(l, ns[0])
	}
	allKind := ns[0].Kind()
	same := true
	for _, n := range ns[1:] {
		if n.Kind() != allKind {
			same = false
			break
		}
	}
	var header string
	switch {
	case same && allKind == KindFailed:
		header = i18n.T(l, "assistant-eva.group_failed", i18n.Args{"count": len(ns)})
	case same && allKind == KindStalled:
		header = i18n.T(l, "assistant-eva.group_stalled", i18n.Args{"count": len(ns)})
	default:
		header = i18n.T(l, "assistant-eva.group_mixed", i18n.Args{"count": len(ns)})
	}
	lines := []string{header}
	for _, n := range ns {
		lines = append(lines, RenderNotice(l, n))
	}
	return strings.Join(lines, "\n")
}

// briefTaskLines renders the task part of the briefing section, at most
// BriefTaskLinesMax lines. High-severity anomalies win the cap; within a
// severity the newest event first.
func briefTaskLines(l i18n.Lang, notices []Notice, now time.Time) []string {
	ranked := slicesClone(notices)
	sort.SliceStable(ranked, func(i, j int) bool {
		ri, rj := severityRank(ranked[i].Severity()), severityRank(ranked[j].Severity())
		if ri != rj {
			return ri < rj
		}
		return eventTime(ranked[i], now).After(eventTime(ranked[j], now))
	})
	if len(ranked) > BriefTaskLinesMax {
		ranked = ranked[:BriefTaskLinesMax]
	}
	lines := make([]string, 0, len(ranked))
	for _, n := range ranked {
		line := clipRunes(RenderNotice(l, n), lineClipRunes)
		if strings.TrimSpace(line) != "" {
			lines = append(lines, line)
		}
	}
	return lines
}

func severityRank(severity string) int {
	switch severity {
	case SeverityHigh:
		return 0
	case SeverityMedium:
		return 1
	default:
		return 2
	}
}

// digestLines renders the memory-digest part: the authoritative counts line
// (counts.written/superseded/forgotten, summed before the entries cap and so
// able to exceed len(entries)) followed by up to three examples for learned and
// changed items. Forgotten items are count-only: their content may be deleted
// or suppressed private memory and must never be printed. Changed examples
// show the superseded (old) text, so the label frames it as replaced. Dropped/
// restored are ignored, and null/blank content is skipped. A digest with no
// told counts contributes nothing (an empty section is omitted).
func digestLines(l i18n.Lang, d *Digest) []string {
	if d == nil {
		return nil
	}
	learned, changed, forgotten := d.writtenCount, d.supersededCount, d.forgottenCount
	if learned+changed+forgotten == 0 {
		return nil
	}
	lines := []string{i18n.T(l, "assistant-eva.digest_summary", i18n.Args{
		"learned": learned, "changed": changed, "forgotten": forgotten,
	})}
	addExamples := func(key, action string) {
		shown := 0
		for _, e := range d.entries {
			if e.action != action || shown >= DigestExamplesMax {
				continue
			}
			text := clipRunes(oneLine(e.content), textClipRunes)
			if text == "" {
				continue
			}
			lines = append(lines, i18n.T(l, key, i18n.Args{"text": text}))
			shown++
		}
	}
	addExamples("assistant-eva.digest_learned_example", "written")
	addExamples("assistant-eva.digest_changed_example", "superseded")
	return lines
}

func slicesClone(in []Notice) []Notice {
	out := make([]Notice, len(in))
	copy(out, in)
	return out
}
