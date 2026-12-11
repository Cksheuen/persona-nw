package assistant

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/nwverse/persona/server/internal/kb"
)

// fallbackRelaxedOR mirrors kb.fallbackRelaxedOR (unexported): the relaxed any-word bigram stage.
const fallbackRelaxedOR = 2

// kbTestExcerpts pulls the excerpt out of each "- Name (kind/id): excerpt link" row.
func kbTestExcerpts(t *testing.T, body string) []string {
	t.Helper()
	var out []string
	for _, line := range strings.Split(body, "\n") {
		if !strings.HasPrefix(line, "- ") {
			continue
		}
		rest := strings.SplitN(line, "): ", 2)
		if len(rest) != 2 {
			continue // row without an excerpt
		}
		tail := rest[1]
		if i := strings.LastIndex(tail, " /kb/"); i >= 0 {
			tail = tail[:i]
		} else if i := strings.LastIndex(tail, " http"); i >= 0 {
			tail = tail[:i]
		}
		out = append(out, tail)
	}
	return out
}

// kbTestLog redirects the injection telemetry to a temp file for one test. The path is read under kbInjectLogMu by
// the writer, so the swap and restore take the same lock (a stopped injection may still be finishing its write).
func kbTestLog(t *testing.T) string {
	t.Helper()
	kbInjectLogMu.Lock()
	old := kbInjectLogPath
	path := filepath.Join(t.TempDir(), "kb-inject.jsonl")
	kbInjectLogPath = path
	kbInjectLogMu.Unlock()
	t.Cleanup(func() {
		kbInjectLogMu.Lock()
		kbInjectLogPath = old
		kbInjectLogMu.Unlock()
	})
	return path
}

func waitKBInjectLines(t *testing.T, path string, n int) []kbInjectLine {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for {
		if b, err := os.ReadFile(path); err == nil && strings.Count(string(b), "\n") >= n {
			var lines []kbInjectLine
			for _, raw := range strings.Split(strings.TrimSpace(string(b)), "\n") {
				var l kbInjectLine
				if err := json.Unmarshal([]byte(raw), &l); err != nil {
					t.Fatalf("bad telemetry line %q: %v", raw, err)
				}
				lines = append(lines, l)
			}
			return lines
		}
		if time.Now().After(deadline) {
			t.Fatalf("fewer than %d kb-inject telemetry lines in %s", n, path)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// kbInjectTestService builds a KB service whose owner is the main conversation "main" on machine "server".
func kbInjectTestService(t *testing.T) (*Service, *fakeHub) {
	t.Helper()
	f := newFakeHub().withMachine()
	s := newKBService(t, f)
	setSettings(t, s, func(v *Settings) { v.Main, v.MachineID = "main", "server" })
	return s, f
}

func kbInjectBaseParams() ContextParams {
	return ContextParams{SessionID: "main", MachineID: "server", Query: "zephyr atlas migration", Source: "user"}
}

// The switch defaults on and is an explicit *bool (nil = on), like KBTopics.
func TestKBInjectSetting(t *testing.T) {
	if !kbInjectOn(Settings{}) {
		t.Fatal("nil kb_inject must default on")
	}
	off := false
	if kbInjectOn(Settings{KBInject: &off}) {
		t.Fatal("explicit false must turn injection off")
	}
	on := true
	if !kbInjectOn(Settings{KBInject: &on}) {
		t.Fatal("explicit true must stay on")
	}
}

// The four eva message gates: empty query, clean round, background, non-user source; plus the off switch.
func TestKBInjectGating(t *testing.T) {
	kbTestLog(t)
	s, _ := kbInjectTestService(t)
	base := kbInjectBaseParams()
	drain := func(in *kbInjection) { in.stop(); in.wait() } // stop then collect: no goroutine outlives the test
	if in := s.kbInjectStart(context.Background(), base, false, false); in == nil {
		t.Fatal("a user message must start injection")
	} else {
		drain(in)
	}
	for name, mutate := range map[string]func(*ContextParams){
		"empty query":          func(p *ContextParams) { p.Query = "" },
		"notification source":  func(p *ContextParams) { p.Source = "notification" },
		"bot source":           func(p *ContextParams) { p.Source = "bot" },
		"empty source allowed": func(p *ContextParams) { p.Source = "" },
	} {
		p := base
		mutate(&p)
		in := s.kbInjectStart(context.Background(), p, false, false)
		if name == "empty source allowed" {
			if in == nil {
				t.Fatalf("%s must still start injection", name)
			}
			drain(in)
			continue
		}
		if in != nil {
			drain(in)
			t.Fatalf("%s must not start injection", name)
		}
	}
	if in := s.kbInjectStart(context.Background(), base, true, false); in != nil {
		drain(in)
		t.Fatal("a clean schedule round must not start injection")
	}
	if in := s.kbInjectStart(context.Background(), base, false, true); in != nil {
		drain(in)
		t.Fatal("a background session must not start injection")
	}
	off := false
	setSettings(t, s, func(v *Settings) { v.KBInject = &off })
	if in := s.kbInjectStart(context.Background(), base, false, false); in != nil {
		drain(in)
		t.Fatal("kb_inject=false must not start injection")
	}
}

// Item 3: like eva, only the owner's own non-guest conversation on the hub machine runs the search.
func TestKBInjectOwnersPersonalGate(t *testing.T) {
	kbTestLog(t)
	s, _ := kbInjectTestService(t)
	var calls atomic.Int32
	old := kbInjectSearchHook
	kbInjectSearchHook = func(*kb.Engine, string, int) kb.SearchTieredReport {
		calls.Add(1)
		return kb.SearchTieredReport{}
	}
	t.Cleanup(func() { kbInjectSearchHook = old })
	base := kbInjectBaseParams()
	drain := func(in *kbInjection) { in.stop(); in.wait() }

	if in := s.kbInjectStart(context.Background(), base, false, false); in == nil {
		t.Fatal("owner main session must start")
	} else {
		drain(in)
	}
	wrongMachine := base
	wrongMachine.MachineID = "other-machine"
	if in := s.kbInjectStart(context.Background(), wrongMachine, false, false); in != nil {
		drain(in)
		t.Fatal("a message from another machine must not start")
	}
	guest := base
	guest.SessionID = "guest-1"
	s.guests.m["guest-1"] = &guestConv{MachineID: "server", Tools: []string{"x"}, At: time.Now()}
	if in := s.kbInjectStart(context.Background(), guest, false, false); in != nil {
		drain(in)
		t.Fatal("a guest conversation must not start")
	}
	// A non-main owner session is allowed (the sensitive-doc filter narrows it, tested separately).
	other := base
	other.SessionID = "topic-chat-1"
	if in := s.kbInjectStart(context.Background(), other, false, false); in == nil {
		t.Fatal("a non-main owner session must still start")
	} else {
		drain(in)
	}
	if calls.Load() != 2 { // owner main + non-main owner; the two gated cases never searched
		t.Fatalf("search calls %d, want 2", calls.Load())
	}
}

// Context-level gating: the search hook runs only for an eligible user message.
func TestKBInjectContextGating(t *testing.T) {
	path := kbTestLog(t)
	var calls atomic.Int32
	old := kbInjectSearchHook
	kbInjectSearchHook = func(*kb.Engine, string, int) kb.SearchTieredReport {
		calls.Add(1)
		return kb.SearchTieredReport{}
	}
	t.Cleanup(func() { kbInjectSearchHook = old })
	s, _ := kbInjectTestService(t)
	ctx := context.Background()
	eligible := kbInjectBaseParams()
	// The hook returns no hits, so the block is empty; the call count is what the gate assertion checks.
	s.Context(ctx, eligible)
	if calls.Load() != 1 {
		t.Fatalf("eligible message: %d searches, want 1", calls.Load())
	}
	// Drain the one telemetry write before the log-path cleanup restores the default path.
	waitKBInjectLines(t, path, 1)
	for _, p := range []ContextParams{
		{SessionID: "main", MachineID: "server", Query: "zephyr atlas migration", Source: "notification"},
		{SessionID: "main", MachineID: "server", Query: "", Source: "user"},
		{SessionID: "main", MachineID: "server", Query: "zephyr atlas migration", Source: "bot"},
	} {
		before := calls.Load()
		s.Context(ctx, p)
		if calls.Load() != before {
			t.Fatalf("%+v started a search", p)
		}
	}
}

// A real KB hit renders the titled block with framing, id and link into Context.Knowledge — never into Text — and
// writes telemetry.
func TestKBInjectContextAddsBlock(t *testing.T) {
	path := kbTestLog(t)
	s, _ := kbInjectTestService(t)
	e := kbEng(t, s)
	if _, err := e.Apply(kb.KindProject, "zephyr", kb.Update{Name: "Zephyr Atlas", Summary: "The Zephyr Atlas migration moves the release pipeline to the new hub."}); err != nil {
		t.Fatal(err)
	}
	res := s.Context(context.Background(), kbInjectBaseParams())
	for _, want := range []string{kbInjectTitle, kbInjectFraming, "projects/zephyr", "/kb/projects/zephyr", "Zephyr Atlas", "release pipeline"} {
		if !strings.Contains(res.Knowledge, want) {
			t.Fatalf("context knowledge lacks %q:\n%s", want, res.Knowledge)
		}
	}
	if strings.Contains(res.Text, kbInjectTitle) {
		t.Fatalf("KB block must ship outside the snapshot Text:\n%s", res.Text)
	}
	if strings.Contains(res.Text, "Zephyr Atlas") && strings.Contains(res.Text, "release pipeline") {
		t.Fatalf("KB rows leaked into snapshot Text:\n%s", res.Text)
	}
	lines := waitKBInjectLines(t, path, 1)
	if lines[0].Event != "inject" || lines[0].Hits != 1 || lines[0].Tokens == 0 || lines[0].Ms < 0 {
		t.Fatalf("telemetry %+v", lines[0])
	}
	if lines[0].Reason != "" {
		t.Fatalf("successful inject reason %q, want empty", lines[0].Reason)
	}
}

// Item 2: the real tiered search (the kb_search path, any-word + CJK bigrams) hits the required English and Chinese
// sentences on a real engine, while an unrelated sentence yields no block.
func TestKBInjectTieredRealEngine(t *testing.T) {
	hit := func(t *testing.T, query, wantID string) {
		t.Helper()
		s, _ := kbInjectTestService(t)
		kbTestLog(t)
		e := kbEng(t, s)
		seedKBInjectFixtures(t, e)
		out := s.Context(context.Background(), ContextParams{SessionID: "main", MachineID: "server", Query: query, Source: "user"})
		if out.Knowledge == "" {
			t.Fatalf("query %q produced no Knowledge block", query)
		}
		if !strings.Contains(out.Knowledge, wantID) {
			t.Fatalf("query %q block missing %q:\n%s", query, wantID, out.Knowledge)
		}
		if !strings.Contains(out.Knowledge, kbInjectFraming) {
			t.Fatalf("query %q block missing framing:\n%s", query, out.Knowledge)
		}
	}
	t.Run("english sentence", func(t *testing.T) {
		hit(t, "How is the Zephyr Atlas migration rollout going", "projects/atlas-rollout")
	})
	t.Run("chinese zephyr", func(t *testing.T) {
		hit(t, "Zephyr Atlas 迁移进展到哪了", "projects/zephyr-atlas")
	})
	t.Run("chinese pipeline", func(t *testing.T) {
		hit(t, "发布流水线搬到新 hub 的事怎么样了", "projects/pipeline-move")
	})

	// An unrelated sentence against an unrelated KB passes no ratio floor: no block.
	t.Run("unrelated sentence misses", func(t *testing.T) {
		s, _ := kbInjectTestService(t)
		path := kbTestLog(t)
		e := kbEng(t, s)
		if _, err := e.PutUserDoc(kb.DocWrite{ID: "team-lunch", Title: "Team Lunch",
			Body: "Team lunch is at noon near the park; bring your own cup and fruit."}, time.Now()); err != nil {
			t.Fatal(err)
		}
		out := s.Context(context.Background(), ContextParams{SessionID: "main", MachineID: "server",
			Query: "How does the team celebrate birthdays on Fridays?", Source: "user"})
		if out.Knowledge != "" {
			t.Fatalf("unrelated query injected a block:\n%s", out.Knowledge)
		}
		lines := waitKBInjectLines(t, path, 1)
		if lines[0].Reason != "empty" || lines[0].Hits != 0 {
			t.Fatalf("unrelated telemetry %+v, want reason empty hits 0", lines[0])
		}
	})
}

// seedKBInjectFixtures writes the entries the tiered queries are expected to answer.
func seedKBInjectFixtures(t *testing.T, e *kb.Engine) {
	t.Helper()
	for _, p := range []struct {
		id, name, summary string
	}{
		{"zephyr-atlas", "Zephyr Atlas",
			"Zephyr Atlas 迁移进展顺利：数据迁移已完成，新 hub 流水线本周切换到新的发布流水线。"},
		{"pipeline-move", "Pipeline Move",
			"发布流水线已经搬到新 hub，迁移在本周完成，旧流水线已停用，发布审批也接到新的 hub。"},
		{"atlas-rollout", "Atlas Rollout",
			"The Zephyr Atlas move is on track; the rollout to the new hub finished this week."},
	} {
		if _, err := e.Apply(kb.KindProject, p.id, kb.Update{Name: p.name, Summary: p.summary}); err != nil {
			t.Fatal(err)
		}
	}
}

// The ratio floor is real: relaxed OR lines need at least half the expanded terms; AND/proximity reports pass through
// unfiltered even when WordHits metadata is zero.
func TestKBInjectRatioFloor(t *testing.T) {
	or := kb.SearchTieredReport{Fallback: true, FallbackMode: fallbackRelaxedOR,
		Words: []string{"a", "b", "c", "d"},
		Hits: []kb.SearchTieredHit{
			{Hit: kb.Hit{Path: "projects/strong/summary.md", Line: "a b c d"}, WordHits: 2}, // exactly 0.5: kept
			{Hit: kb.Hit{Path: "projects/weak/summary.md", Line: "a"}, WordHits: 1},           // 0.25: dropped
			{Hit: kb.Hit{Path: "projects/strong2/summary.md", Line: "a b c"}, WordHits: 3},  // 0.75: kept
		}}
	kept := kbInjectKeptHits(or)
	if len(kept) != 2 || kept[0].Path != "projects/strong/summary.md" || kept[1].Path != "projects/strong2/summary.md" {
		t.Fatalf("OR floor kept %+v, want strong and strong2", kept)
	}
	and := kb.SearchTieredReport{Fallback: false, Hits: []kb.SearchTieredHit{
		{Hit: kb.Hit{Path: "projects/and/summary.md", Line: "all terms"}, WordHits: 0},
	}}
	if got := kbInjectKeptHits(and); len(got) != 1 {
		t.Fatalf("strict AND hits must not be ratio-filtered, got %d", len(got))
	}
}

// Path parsing groups every known entry layout and rejects unknown/outside-store paths.
func TestKBInjectPathKey(t *testing.T) {
	cases := map[string][2]string{
		"projects/zephyr/summary.md":        {"projects", "zephyr"},
		"chats/abc/messages/2026-12-10.md":  {"chats", "abc"},
		"docs/runbook.json":                 {"docs", "runbook"},
		"meetings/m-1.json":                 {"meetings", "m-1"},
		"recordings/r-1/transcript.md":      {"recordings", "r-1"},
		"/extra/notes/meeting.md":           {"", ""},
		"README.md":                         {"", ""},
		".search/index.json":                {"", ""},
		"projects/.dedupe.json":             {"", ""},
	}
	for path, want := range cases {
		kind, id, ok := kbInjectPathKey(path)
		if want[0] == "" {
			if ok {
				t.Errorf("%s: expected rejected, got %s/%s", path, kind, id)
			}
			continue
		}
		if !ok || kind != want[0] || id != want[1] {
			t.Errorf("%s: got %q/%q ok=%v, want %q/%q", path, kind, id, ok, want[0], want[1])
		}
	}
}

// Item 3: DocSensitive documents are shown to the main conversation but dropped for a non-main owner session.
func TestKBInjectSensitiveDocsGate(t *testing.T) {
	path := kbTestLog(t)
	s, _ := kbInjectTestService(t)
	e := kbEng(t, s)
	const secretToken = "ZephyrSecretToken9182"
	if _, err := e.PutUserDoc(kb.DocWrite{ID: "secret-plan", Title: "Secret Plan", Sensitive: true,
		Body: "The " + secretToken + " migration details are private."}, time.Now()); err != nil {
		t.Fatal(err)
	}
	start := func(session string) kbInjected {
		t.Helper()
		in := s.kbInjectStart(context.Background(), ContextParams{SessionID: session, MachineID: "server",
			Query: secretToken, Source: "user"}, false, false)
		if in == nil {
			t.Fatalf("%s: injection did not start", session)
		}
		return in.wait()
	}
	main := start("main")
	if !strings.Contains(main.Body, "secret-plan") || !strings.Contains(main.Body, secretToken) {
		t.Fatalf("main session must see the sensitive doc:\n%s", main.Body)
	}
	other := start("topic-chat-9")
	if strings.Contains(other.Body, "secret-plan") || strings.Contains(other.Body, secretToken) {
		t.Fatalf("non-main session must not recall the sensitive doc:\n%s", other.Body)
	}
	// The sensitive doc is the only hit for the token, so the non-main run is empty.
	if other.Body != "" {
		t.Fatalf("non-main body should be empty after the sensitive skip:\n%s", other.Body)
	}
	lines := waitKBInjectLines(t, path, 2)
	bySession := map[string]kbInjectLine{}
	for _, l := range lines {
		bySession[l.Session] = l
	}
	if bySession["main"].Reason != "" || bySession["main"].Hits != 1 {
		t.Fatalf("main telemetry %+v, want success with one hit", bySession["main"])
	}
	if bySession["topic-chat-9"].Reason != "empty" {
		t.Fatalf("non-main telemetry %+v, want empty", bySession["topic-chat-9"])
	}
}

// Budget: at most five rows, each excerpt ≤160 runes, whole block within 700 tokens even for long CJK excerpts.
func TestKBInjectBudget(t *testing.T) {
	entries := make([]kbInjectEntry, 12)
	for i := range 12 {
		long := strings.Repeat("知识条目内容与迁移细节", 30) + string(rune('A'+i)) // 300+ runes
		entries[i] = kbInjectEntry{Kind: "projects", ID: "p" + string(rune('a'+i)), Name: "Project " + string(rune('A'+i)), Line: long}
	}
	out := renderKBInjection(entries, "https://hub.example.com")
	if out.Body == "" {
		t.Fatal("expected a block")
	}
	if out.Items > kbInjectMaxResults {
		t.Fatalf("items %d > %d", out.Items, kbInjectMaxResults)
	}
	if tokens := evaTokens(out.Body); tokens > kbInjectBudgetTokens {
		t.Fatalf("body %d tokens > budget %d", tokens, kbInjectBudgetTokens)
	}
	for _, ex := range kbTestExcerpts(t, out.Body) {
		if n := utf8.RuneCountInString(ex); n > kbInjectLineRunes {
			t.Fatalf("excerpt %d runes > %d: %q", n, kbInjectLineRunes, ex)
		}
	}
	// Every row carries its id and a link.
	if strings.Count(out.Body, "\n- ") != out.Items {
		t.Fatalf("row count mismatch:\n%s", out.Body)
	}
	if !strings.Contains(out.Body, "https://hub.example.com/kb/projects/pa") {
		t.Fatalf("missing full link:\n%s", out.Body)
	}
	if !strings.Contains(out.Body, kbInjectFraming) {
		t.Fatalf("budget block must keep the framing:\n%s", out.Body)
	}
}

// The block golden pins the exact rendering (fixed placeholders).
func TestKBInjectGoldenBlock(t *testing.T) {
	entries := []kbInjectEntry{
		{Kind: "projects", ID: "atlas", Name: "Atlas Migration",
			Line: "The Atlas migration moves ingestion to the unified feed."},
		{Kind: "people", ID: "ada", Name: "Ada",
			Line: "Ada owns the Atlas rollout checklist and the migration cut-over window."},
		{Kind: "docs", ID: "runbook", Name: "KB curation runbook",
			Line: "The Atlas migration runbook covers the rollout steps once a day."},
	}
	out := renderKBInjection(entries, "https://hub.example.com")
	golden(t, "kb_inject.block", out.Body)
}

// Timeout: a search that does not return by the deadline yields no block, Context waits at most the deadline, and
// the late result is dropped and telemetered as "late" even though it carried rows.
func TestKBInjectTimeoutAndLate(t *testing.T) {
	old := kbInjectDeadline
	kbInjectDeadline = 80 * time.Millisecond
	t.Cleanup(func() { kbInjectDeadline = old })
	path := kbTestLog(t)
	release := make(chan struct{})
	var entered atomic.Bool
	oldHook := kbInjectSearchHook
	kbInjectSearchHook = func(*kb.Engine, string, int) kb.SearchTieredReport {
		entered.Store(true)
		<-release
		return kb.SearchTieredReport{Hits: []kb.SearchTieredHit{{Hit: kb.Hit{Path: "projects/late/summary.md", Line: "the slow query result arrives after the deadline"}}}}
	}
	t.Cleanup(func() { kbInjectSearchHook = oldHook })
	s, _ := kbInjectTestService(t)
	in := s.kbInjectStart(context.Background(), kbInjectBaseParams(), false, false)
	if in == nil {
		t.Fatal("start returned nil")
	}
	start := time.Now()
	if out := in.wait(); out.Body != "" {
		t.Fatalf("timed-out search injected:\n%s", out.Body)
	}
	if took := time.Since(start); took > 2*time.Second {
		t.Fatalf("wait blocked %v", took)
	}
	// The deadline has passed; release the search without cancelling (the normal Context path does not stop here).
	close(release)
	deadline := time.Now().Add(3 * time.Second)
	for !entered.Load() && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	lines := waitKBInjectLines(t, path, 1)
	if lines[0].Reason != "late" || lines[0].Hits != 0 {
		t.Fatalf("late telemetry %+v", lines[0])
	}
}

// stop() (Context answered through another route) cancels the bounded context: a blocked search released after the
// cancel is recorded "stopped", never "unavailable" or "late".
func TestKBInjectStoppedReason(t *testing.T) {
	path := kbTestLog(t)
	release := make(chan struct{})
	entered := make(chan struct{})
	oldHook := kbInjectSearchHook
	kbInjectSearchHook = func(*kb.Engine, string, int) kb.SearchTieredReport {
		close(entered)
		<-release
		return kb.SearchTieredReport{}
	}
	t.Cleanup(func() { kbInjectSearchHook = oldHook })
	s, _ := kbInjectTestService(t)
	in := s.kbInjectStart(context.Background(), kbInjectBaseParams(), false, false)
	<-entered
	in.stop()
	close(release)
	if out := in.wait(); out.Body != "" {
		t.Fatalf("stopped injection produced a body:\n%s", out.Body)
	}
	lines := waitKBInjectLines(t, path, 1)
	if lines[0].Reason != "stopped" {
		t.Fatalf("stopped telemetry %+v", lines[0])
	}
}

// An unavailable knowledge base (the hub says KB off) is a real engine failure: reason "unavailable".
func TestKBInjectUnavailableReason(t *testing.T) {
	path := kbTestLog(t)
	f := newFakeHub().withMachine()
	s := newKBService(t, f)
	setSettings(t, s, func(v *Settings) { v.Main, v.MachineID = "main", "server" })
	f.mu.Lock()
	f.hello.KB.Off = true
	f.mu.Unlock()
	in := s.kbInjectStart(context.Background(), kbInjectBaseParams(), false, false)
	if in == nil {
		t.Fatal("start must still run and fail inside the goroutine")
	}
	if out := in.wait(); out.Body != "" {
		t.Fatalf("unavailable KB injected:\n%s", out.Body)
	}
	lines := waitKBInjectLines(t, path, 1)
	if lines[0].Reason != "unavailable" || lines[0].Error == "" {
		t.Fatalf("unavailable telemetry %+v", lines[0])
	}
}

// The settings switch is part of the assistant profile API and defaults to on in the view.
func TestKBInjectSettingsAPI(t *testing.T) {
	s := newTestService(t, newFakeHub().withMachine())
	view := func() map[string]any {
		t.Helper()
		rec := httptest.NewRecorder()
		s.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/assistant", nil))
		var v map[string]any
		if err := json.Unmarshal(rec.Body.Bytes(), &v); err != nil {
			t.Fatal(err)
		}
		return v
	}
	put := func(body string) int {
		t.Helper()
		rec := httptest.NewRecorder()
		s.ServeHTTP(rec, httptest.NewRequest(http.MethodPut, "/api/v1/assistant", strings.NewReader(body)))
		return rec.Code
	}
	if v := view(); v["kb_inject"] != true {
		t.Fatalf("default kb_inject view %v, want true", v["kb_inject"])
	}
	if code := put(`{"kb_inject":false}`); code != 200 {
		t.Fatalf("PUT off: %d", code)
	}
	if kbInjectOn(s.settings(context.Background())) {
		t.Fatal("stored kb_inject=false not in effect")
	}
	if v := view(); v["kb_inject"] != false {
		t.Fatalf("view kb_inject %v, want false", v["kb_inject"])
	}
	if code := put(`{"kb_inject":true}`); code != http.StatusOK || !kbInjectOn(s.settings(context.Background())) {
		t.Fatalf("PUT on: %d", code)
	}
}
