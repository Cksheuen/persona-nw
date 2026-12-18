package briefingadapt

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/modapi"
)

// evaTasks wraps the shared fake tasks and adds the optional evaBriefSource
// port without modifying the shared fake.
type evaTasks struct {
	*fakeTasks
	lines   []string
	gotLang string
	gotNow  time.Time
}

func (e *evaTasks) EvaBriefLines(_ context.Context, lang string, now time.Time, _ *time.Location) []string {
	e.gotLang = lang
	e.gotNow = now
	return e.lines
}

func TestEvaSectionReadWiresOptionalPort(t *testing.T) {
	now := time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC)
	lines := []string{"alpha 失败（Build）", "这段时间我记住了 2 条 / 改掉了 0 条 / 忘掉了 0 条"}
	wrapper := &evaTasks{fakeTasks: &fakeTasks{lang: "zh-Hans", loc: time.UTC, fleetReady: true}, lines: lines}

	read := hostFacts{tasks: wrapper}.read(context.Background(), now, "morning")
	if got := read.snapshot.Eva; len(got) != len(lines) || got[0] != lines[0] {
		t.Fatalf("facts.Eva = %v want %v", got, lines)
	}
	if wrapper.gotLang != "zh-Hans" {
		t.Fatalf("lang passed = %q", wrapper.gotLang)
	}
	if !wrapper.gotNow.Equal(now) {
		t.Fatalf("now passed = %v want %v", wrapper.gotNow, now)
	}
}

func TestEvaSectionAbsentWithoutPort(t *testing.T) {
	read := hostFacts{tasks: &fakeTasks{lang: "en", fleetReady: true}}.read(context.Background(), time.Now(), "evening")
	if read.snapshot.Eva != nil {
		t.Fatalf("tasks without the optional port must leave Eva nil: %v", read.snapshot.Eva)
	}
}

func TestEvaLinesMapIntoModelFacts(t *testing.T) {
	fp := &fakePrompts{}
	r := &Runner{prompts: fp}
	snap := &modapi.BriefSnapshot{Lang: "zh-Hans", Eva: []string{"one eva line"}}
	r.ModelText(snap)
	if len(fp.lastBrief.Eva) != 1 || fp.lastBrief.Eva[0] != "one eva line" {
		t.Fatalf("lastBrief.Eva = %v", fp.lastBrief.Eva)
	}
}

func TestEvaSectionRenderedInCardPlain(t *testing.T) {
	r := &Runner{}
	snap := &modapi.BriefSnapshot{
		Lang: "zh-Hans",
		Eva:  []string{"watch-run 失败（Ship eva watch）"},
	}
	_, plain, _ := r.RenderCards(snap, "Morning brief", "", "", "", "")
	if !strings.Contains(plain, "**eva**") {
		t.Fatalf("plain text missing eva heading:\n%s", plain)
	}
	if !strings.Contains(plain, "watch-run 失败（Ship eva watch）") {
		t.Fatalf("plain text missing eva line:\n%s", plain)
	}
}

func TestEvaSectionOmittedWhenEmpty(t *testing.T) {
	r := &Runner{}
	snap := &modapi.BriefSnapshot{Lang: "zh-Hans"}
	_, plain, _ := r.RenderCards(snap, "Morning brief", "", "", "", "")
	if strings.Contains(plain, "**eva**") {
		t.Fatalf("empty Eva must omit the heading:\n%s", plain)
	}
}
