package evawatch

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/i18n"
)

// fakeSender records pushes with a mutex and can fail on demand.
type fakeSender struct {
	mu     sync.Mutex
	pushes []Push
	err    error
}

func (f *fakeSender) send(_ context.Context, p Push) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.pushes = append(f.pushes, p)
	return f.err
}

func (f *fakeSender) snapshot() []Push {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]Push(nil), f.pushes...)
}

// evaServer serves tasks/digest from handlers the test supplies.
func evaServer(t *testing.T, tasksJSON, digestJSON string, digestStatus int) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("/v1/agent-sessions/tasks", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("status") != "all" {
			t.Errorf("status=%q want all", r.URL.Query().Get("status"))
		}
		_, _ = w.Write([]byte(tasksJSON))
	})
	mux.HandleFunc("/v1/memory/digest", func(w http.ResponseWriter, _ *http.Request) {
		if digestStatus != 0 {
			w.WriteHeader(digestStatus)
			return
		}
		_, _ = w.Write([]byte(digestJSON))
	})
	return httptest.NewServer(mux)
}

func runJSON(runID, name, status, kind string, started, finished time.Time, extra string) string {
	return fmt.Sprintf(
		`{"runId":%q,"name":%q,"status":%q,"kind":%q,"briefPath":"/tmp/b.md","reportPath":"","startedAt":%q,"finishedAt":%q%v}`,
		runID, name, status, kind,
		started.UTC().Format(time.RFC3339), finished.UTC().Format(time.RFC3339), extra)
}

func tasksDoc(runs ...string) string {
	runsArr := ""
	for i, r := range runs {
		if i > 0 {
			runsArr += ","
		}
		runsArr += r
	}
	return `{"tasks":[{"taskId":"t1","title":"Ship eva watch","status":"running","runs":[` + runsArr + `]}]}`
}

// taskDoc builds one task row with an explicit id/title and raw run JSON.
func taskDoc(taskID, title string, runs ...string) string {
	return fmt.Sprintf(
		`{"taskId":%q,"title":%q,"status":"running","runs":[%s]}`,
		taskID, title, strings.Join(runs, ","))
}

// tasksDocMulti wraps raw task rows.
func tasksDocMulti(tasks ...string) string {
	return `{"tasks":[` + strings.Join(tasks, ",") + `]}`
}

// runJSONReport is runJSON with an explicit reportPath (runJSON always emits
// an empty reportPath).
func runJSONReport(runID, name, status, kind string, started, finished time.Time, reportPath string) string {
	return fmt.Sprintf(
		`{"runId":%q,"name":%q,"status":%q,"kind":%q,"briefPath":"/tmp/brief.md","reportPath":%q,"startedAt":%q,"finishedAt":%q}`,
		runID, name, status, kind, reportPath,
		started.UTC().Format(time.RFC3339), finished.UTC().Format(time.RFC3339))
}

func newTestWatch(t *testing.T, srv *httptest.Server, st SettingStore, sender Sender, now time.Time, opts ...Option) *Watch {
	t.Helper()
	all := []Option{
		WithBaseURL(srv.URL),
		WithPrincipal("eval-backtest-1120"),
		WithStore(st),
		WithSender(sender),
		WithClock(func() time.Time { return now }),
		WithLang(func(context.Context) i18n.Lang { return i18n.ZhHans }),
	}
	all = append(all, opts...)
	return New(all...)
}

func TestTickPushesFailedP1ThenNeverRepushes(t *testing.T) {
	now := time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC)
	finished := now.Add(-2 * time.Minute)
	tasks := tasksDoc(runJSON("r1", "watch-run", "failed", "direct", finished.Add(-time.Hour), finished, ""))
	srv := evaServer(t, tasks, `{}`, http.StatusNotFound)
	defer srv.Close()

	st := newMemStore()
	fs := &fakeSender{}
	w := newTestWatch(t, srv, st, fs.send, now)

	rep, err := w.Tick(context.Background(), i18n.ZhHans)
	if err != nil {
		t.Fatal(err)
	}
	if rep.Pushed() != 1 || rep.Notices() != 1 || rep.Tasks() != 1 {
		t.Fatalf("report = %+v", rep)
	}
	got := fs.snapshot()
	if len(got) != 1 {
		t.Fatalf("sender calls = %d want 1", len(got))
	}
	p := got[0]
	if p.ID() != "eva:run_failed:r1" {
		t.Fatalf("push id = %q", p.ID())
	}
	if p.Title() != "eva" || p.Level() != "P1" {
		t.Fatalf("title/level = %q/%q", p.Title(), p.Level())
	}
	if p.Body() != "watch-run 失败（Ship eva watch）" {
		t.Fatalf("body = %q", p.Body())
	}

	// Same watch, second tick: the receipt is in memory and persisted.
	if _, err := w.Tick(context.Background(), i18n.ZhHans); err != nil {
		t.Fatal(err)
	}
	if len(fs.snapshot()) != 1 {
		t.Fatalf("second tick re-pushed: %d calls", len(fs.snapshot()))
	}

	// A brand-new watch (process restart) loaded from the same store.
	fs2 := &fakeSender{}
	w2 := newTestWatch(t, srv, st, fs2.send, now)
	if _, err := w2.Tick(context.Background(), i18n.ZhHans); err != nil {
		t.Fatal(err)
	}
	if len(fs2.snapshot()) != 0 {
		t.Fatalf("restart re-pushed %d", len(fs2.snapshot()))
	}
}

func TestTickDoneIsNotPushed(t *testing.T) {
	now := time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC)
	finished := now.Add(-time.Minute)
	// done with a report: low severity, briefing-only.
	done := `{"runId":"ok1","name":"ok-run","status":"done","kind":"direct","reportPath":"/tmp/r.md","finishedAt":"` +
		finished.UTC().Format(time.RFC3339) + `"}`
	srv := evaServer(t, tasksDoc(done), `{}`, 200)
	defer srv.Close()
	fs := &fakeSender{}
	w := newTestWatch(t, srv, newMemStore(), fs.send, now)
	rep, err := w.Tick(context.Background(), i18n.ZhHans)
	if err != nil {
		t.Fatal(err)
	}
	if rep.Pushed() != 0 || rep.Notices() != 1 {
		t.Fatalf("done must be derived but not pushed: %+v", rep)
	}
	if len(fs.snapshot()) != 0 {
		t.Fatalf("low-severity done must not push: %+v", fs.snapshot())
	}
}

func TestTickCoalescesNearbyFailuresIntoOnePush(t *testing.T) {
	now := time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC)
	r1 := runJSON("a", "alpha", "failed", "direct", now.Add(-30*time.Minute), now.Add(-6*time.Minute), "")
	r2 := runJSON("b", "beta", "failed", "direct", now.Add(-20*time.Minute), now.Add(-1*time.Minute), "")
	srv := evaServer(t, tasksDoc(r1, r2), `{}`, 404)
	defer srv.Close()
	fs := &fakeSender{}
	w := newTestWatch(t, srv, newMemStore(), fs.send, now)
	rep, err := w.Tick(context.Background(), i18n.ZhHans)
	if err != nil {
		t.Fatal(err)
	}
	if rep.Pushed() != 1 {
		t.Fatalf("want one coalesced push, report=%+v", rep)
	}
	pushes := fs.snapshot()
	if len(pushes) != 1 || len(pushes[0].ID()) != len("eva:group:")+12 {
		t.Fatalf("one group push expected: %+v", pushes)
	}
	want := "2 个 run 失败：\nalpha 失败（Ship eva watch）\nbeta 失败（Ship eva watch）"
	if pushes[0].Body() != want {
		t.Fatalf("coalesced body =\n%q\nwant\n%q", pushes[0].Body(), want)
	}
}

func TestTickSenderFailureRetriesNextTick(t *testing.T) {
	now := time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC)
	finished := now.Add(-2 * time.Minute)
	tasks := tasksDoc(runJSON("r1", "watch-run", "failed", "direct", finished.Add(-time.Hour), finished, ""))
	srv := evaServer(t, tasks, `{}`, 404)
	defer srv.Close()

	fs := &fakeSender{err: fmt.Errorf("hub down")}
	st := newMemStore()
	w := newTestWatch(t, srv, st, fs.send, now)
	if _, err := w.Tick(context.Background(), i18n.ZhHans); err != nil {
		t.Fatal(err)
	}
	if len(fs.snapshot()) != 1 {
		t.Fatal("first attempt should have been sent")
	}
	// Delivery failed: the id must remain unsettled and retry.
	fs.err = nil
	if _, err := w.Tick(context.Background(), i18n.ZhHans); err != nil {
		t.Fatal(err)
	}
	if len(fs.snapshot()) != 2 {
		t.Fatalf("failed delivery should retry once: %d attempts", len(fs.snapshot()))
	}
	if _, err := w.Tick(context.Background(), i18n.ZhHans); err != nil {
		t.Fatal(err)
	}
	if len(fs.snapshot()) != 2 {
		t.Fatal("after successful delivery no further push expected")
	}
}

func TestRunLoopDeliversViaNotifier(t *testing.T) {
	now := time.Now()
	finished := now.Add(-2 * time.Minute)
	tasks := tasksDoc(runJSON("loop1", "loop-run", "failed", "direct", finished.Add(-time.Hour), finished, ""))
	srv := evaServer(t, tasks, `{}`, 404)
	defer srv.Close()

	fs := &fakeSender{}
	w := New(
		WithBaseURL(srv.URL),
		WithPrincipal("p"),
		WithStore(newMemStore()),
		WithSender(fs.send),
		WithTiming(20*time.Millisecond, 30*time.Millisecond),
	)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { w.Run(ctx); close(done) }()

	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if len(fs.snapshot()) >= 1 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	cancel()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("Run did not stop after cancel")
	}
	if len(fs.snapshot()) == 0 {
		t.Fatal("loop never delivered the push")
	}
}

func TestRunOnceThrottlesFetchFailureLogs(t *testing.T) {
	cur := time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	srv.Close() // connection refused: deterministic fetch failure

	var mu sync.Mutex
	var logs []string
	w := New(
		WithBaseURL(srv.URL),
		WithPrincipal("p"),
		WithStore(newMemStore()),
		WithClock(func() time.Time { return cur }),
		WithLogger(func(format string, args ...any) {
			mu.Lock()
			logs = append(logs, fmt.Sprintf(format, args...))
			mu.Unlock()
		}),
	)
	ctx := context.Background()
	w.runOnce(ctx)
	cur = cur.Add(30 * time.Minute)
	w.runOnce(ctx)
	cur = cur.Add(31 * time.Minute) // 61 min since first
	w.runOnce(ctx)
	cur = cur.Add(10 * time.Minute)
	w.runOnce(ctx)

	mu.Lock()
	defer mu.Unlock()
	if len(logs) != 2 {
		t.Fatalf("want 2 throttled failure logs, got %d: %v", len(logs), logs)
	}
}

func TestBriefLinesTaskAndDigestParts(t *testing.T) {
	now := time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)
	since := now.Add(-24 * time.Hour)
	finished := now.Add(-3 * time.Minute)
	tasks := tasksDoc(runJSON("b1", "brief-run", "failed", "direct", finished.Add(-time.Hour), finished, ""))
	digest := `{"principalId":"p","since":"2026-12-14T12:00:00Z","until":"2026-12-15T12:00:00Z",
	  "counts":{"written":1,"superseded":0,"forgotten":0,"dropped":0,"restored":0},
	  "entries":[{"entryId":"e1","at":"2026-12-14T12:00:00Z","action":"written","memoryId":"m1","kind":"user_preference","content":"记住了偏好","replaces":[],"undoable":true}]}`

	t.Run("digest present", func(t *testing.T) {
		srv := evaServer(t, tasks, digest, 0)
		defer srv.Close()
		w := newTestWatch(t, srv, newMemStore(), nil, now)
		lines := w.BriefLines(context.Background(), i18n.ZhHans, since, now)
		if len(lines) < 2 {
			t.Fatalf("want task + digest lines, got %v", lines)
		}
		if lines[0] != "brief-run 失败（Ship eva watch）" {
			t.Fatalf("task line wrong: %q", lines[0])
		}
		if lines[1] != "这段时间我记住了 1 条 / 改掉了 0 条 / 忘掉了 0 条" {
			t.Fatalf("digest summary wrong: %q", lines[1])
		}
	})

	t.Run("digest 404 omits only digest", func(t *testing.T) {
		srv := evaServer(t, tasks, ``, 404)
		defer srv.Close()
		w := newTestWatch(t, srv, newMemStore(), nil, now)
		lines := w.BriefLines(context.Background(), i18n.ZhHans, since, now)
		if len(lines) != 1 || lines[0] != "brief-run 失败（Ship eva watch）" {
			t.Fatalf("404 digest must be omitted, task line kept: %v", lines)
		}
	})

	t.Run("both endpoints fail returns nil", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusInternalServerError)
		}))
		srv.Close()
		w := newTestWatch(t, srv, newMemStore(), nil, now)
		if lines := w.BriefLines(context.Background(), i18n.ZhHans, since, now); lines != nil {
			t.Fatalf("all-failed briefing must be nil, got %v", lines)
		}
	})

	t.Run("empty everything returns nil", func(t *testing.T) {
		srv := evaServer(t, `{"tasks":[]}`, `{"counts":{"written":0,"superseded":0,"forgotten":0,"dropped":0,"restored":0},"entries":[]}`, 0)
		defer srv.Close()
		w := newTestWatch(t, srv, newMemStore(), nil, now)
		if lines := w.BriefLines(context.Background(), i18n.ZhHans, since, now); lines != nil {
			t.Fatalf("empty section must be nil, got %v", lines)
		}
	})
}

// dynamicTasksServer serves a tasks body that tests can swap under mu.
func dynamicTasksServer(t *testing.T, body *string, mu *sync.Mutex) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/agent-sessions/tasks" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		mu.Lock()
		b := *body
		mu.Unlock()
		_, _ = w.Write([]byte(b))
	}))
}

func TestWatchCoalescesAcrossTicks(t *testing.T) {
	ctx := context.Background()
	base := time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC)
	cur := base
	var mu sync.Mutex
	r1 := runJSON("r1", "one", "failed", "direct", base.Add(-2*time.Hour), base, "")
	r2 := runJSON("r2", "two", "failed", "direct", base.Add(-30*time.Minute), base.Add(6*time.Minute), "")
	r3 := runJSON("r3", "three", "failed", "direct", base.Add(-30*time.Minute), base.Add(9*time.Minute), "")
	body := tasksDoc(r1)
	srv := dynamicTasksServer(t, &body, &mu)
	defer srv.Close()

	fs := &fakeSender{}
	w := New(
		WithBaseURL(srv.URL), WithPrincipal("p"), WithStore(newMemStore()), WithSender(fs.send),
		WithClock(func() time.Time { return cur }),
		WithLang(func(context.Context) i18n.Lang { return i18n.ZhHans }),
	)

	// 10:00 leading edge: r1 goes out alone.
	if rep, err := w.Tick(ctx, i18n.ZhHans); err != nil || rep.Pushed() != 1 {
		t.Fatalf("10:00 tick rep=%+v err=%v", rep, err)
	}
	if got := fs.snapshot(); len(got) != 1 || !strings.Contains(got[0].Body(), "one 失败") {
		t.Fatalf("10:00 want one r1 push, got %+v", got)
	}

	// 10:06: r2 arrives inside the window; held, not pushed or settled.
	cur = base.Add(6 * time.Minute)
	mu.Lock()
	body = tasksDoc(r1, r2)
	mu.Unlock()
	if rep, err := w.Tick(ctx, i18n.ZhHans); err != nil || rep.Pushed() != 0 {
		t.Fatalf("10:06 must hold: rep=%+v err=%v", rep, err)
	}
	if len(fs.snapshot()) != 1 {
		t.Fatalf("10:06 must not add a push, calls=%d", len(fs.snapshot()))
	}

	// 10:09: r3 also held alongside r2.
	cur = base.Add(9 * time.Minute)
	mu.Lock()
	body = tasksDoc(r1, r2, r3)
	mu.Unlock()
	if rep, err := w.Tick(ctx, i18n.ZhHans); err != nil || rep.Pushed() != 0 {
		t.Fatalf("10:09 must hold: rep=%+v err=%v", rep, err)
	}
	if len(fs.snapshot()) != 1 {
		t.Fatalf("10:09 must not add a push, calls=%d", len(fs.snapshot()))
	}

	// 10:10: first tick at/after the boundary releases r2+r3 as one group.
	cur = base.Add(10 * time.Minute)
	if rep, err := w.Tick(ctx, i18n.ZhHans); err != nil || rep.Pushed() != 1 {
		t.Fatalf("10:10 must release one group: rep=%+v err=%v", rep, err)
	}
	got := fs.snapshot()
	if len(got) != 2 {
		t.Fatalf("want exactly two pushes total, got %d", len(got))
	}
	second := got[1].Body()
	if !strings.Contains(second, "2 个 run 失败") || !strings.Contains(second, "two 失败") || !strings.Contains(second, "three 失败") {
		t.Fatalf("release group must bundle r2+r3:\n%s", second)
	}
}

func TestWatchHeldNoticeSurvivesRestart(t *testing.T) {
	ctx := context.Background()
	base := time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC)
	cur := base
	var mu sync.Mutex
	r1 := runJSON("r1", "one", "failed", "direct", base.Add(-2*time.Hour), base, "")
	r2 := runJSON("r2", "two", "failed", "direct", base.Add(-30*time.Minute), base.Add(6*time.Minute), "")
	body := tasksDoc(r1)
	srv := dynamicTasksServer(t, &body, &mu)
	defer srv.Close()
	st := newMemStore()

	fs1 := &fakeSender{}
	w1 := New(
		WithBaseURL(srv.URL), WithPrincipal("p"), WithStore(st), WithSender(fs1.send),
		WithClock(func() time.Time { return cur }),
		WithLang(func(context.Context) i18n.Lang { return i18n.ZhHans }),
	)
	if _, err := w1.Tick(ctx, i18n.ZhHans); err != nil {
		t.Fatal(err)
	}
	cur = base.Add(6 * time.Minute)
	mu.Lock()
	body = tasksDoc(r1, r2)
	mu.Unlock()
	if _, err := w1.Tick(ctx, i18n.ZhHans); err != nil {
		t.Fatal(err)
	}
	if len(fs1.snapshot()) != 1 {
		t.Fatal("r2 should be held at 10:06")
	}

	// Restart at 10:10 with the same store: r2 was never settled, so it is
	// re-derived and released once the window ends.
	cur = base.Add(10 * time.Minute)
	fs2 := &fakeSender{}
	w2 := New(
		WithBaseURL(srv.URL), WithPrincipal("p"), WithStore(st), WithSender(fs2.send),
		WithClock(func() time.Time { return cur }),
		WithLang(func(context.Context) i18n.Lang { return i18n.ZhHans }),
	)
	if _, err := w2.Tick(ctx, i18n.ZhHans); err != nil {
		t.Fatal(err)
	}
	got := fs2.snapshot()
	if len(got) != 1 || !strings.Contains(got[0].Body(), "two 失败") {
		t.Fatalf("restart must release the held r2 once the window ends: %+v", got)
	}
}

// s3-16 #3: tick 1 sees run B (failed) and pushes; tick 2 also sees run A in
// another task with a finishedAt 5 s earlier, so the unified rule collapses
// A+B onto A as survivor. B's receipt must settle the event: zero new pushes,
// and still zero after a store reload.
func TestWatchStableSurvivorAnyMemberReceiptBlocksPush(t *testing.T) {
	ctx := context.Background()
	base := time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC)
	cur := base
	report := "/tmp/pingu-report.md"
	bFinished := base.Add(-2 * time.Minute)
	aFinished := bFinished.Add(-5 * time.Second)
	bRun := runJSONReport("run_b", "beta", "failed", "child", bFinished.Add(-time.Hour), bFinished, report)
	aRun := runJSONReport("run_a", "alpha", "failed", "child", aFinished.Add(-time.Hour), aFinished, report)

	var mu sync.Mutex
	body := tasksDocMulti(taskDoc("task_b", "pingu", bRun))
	srv := dynamicTasksServer(t, &body, &mu)
	defer srv.Close()
	st := newMemStore()

	fs1 := &fakeSender{}
	w1 := New(
		WithBaseURL(srv.URL), WithPrincipal("p"), WithStore(st), WithSender(fs1.send),
		WithClock(func() time.Time { return cur }),
		WithLang(func(context.Context) i18n.Lang { return i18n.ZhHans }),
	)

	// Tick 1: only B is visible → one push.
	if rep, err := w1.Tick(ctx, i18n.ZhHans); err != nil || rep.Pushed() != 1 {
		t.Fatalf("tick 1 rep=%+v err=%v", rep, err)
	}
	if got := fs1.snapshot(); len(got) != 1 || !strings.Contains(got[0].Body(), "beta 失败") {
		t.Fatalf("tick 1 want one B push, got %+v", got)
	}

	// Tick 2 is past the 10 min coalesce hold; A (other task, 5 s earlier)
	// arrives and takes over as survivor of the A+B event.
	cur = base.Add(11 * time.Minute)
	mu.Lock()
	body = tasksDocMulti(taskDoc("task_a", "pingu", aRun), taskDoc("task_b", "pingu", bRun))
	mu.Unlock()
	if rep, err := w1.Tick(ctx, i18n.ZhHans); err != nil || rep.Pushed() != 0 {
		t.Fatalf("tick 2 must not push for the survivor flip: rep=%+v err=%v", rep, err)
	}
	if len(fs1.snapshot()) != 1 {
		t.Fatalf("tick 2 added a push: %d calls", len(fs1.snapshot()))
	}

	// The persisted book still settles B (the only committed member).
	book := loadGateBook(t, st)
	if _, ok := book.Seen["run_failed:run_b"]; !ok {
		t.Fatalf("B receipt must be persisted: %+v", book.Seen)
	}

	// A brand-new watch (process restart) reloads the book and must stay silent.
	cur = base.Add(12 * time.Minute)
	fs2 := &fakeSender{}
	w2 := New(
		WithBaseURL(srv.URL), WithPrincipal("p"), WithStore(st), WithSender(fs2.send),
		WithClock(func() time.Time { return cur }),
		WithLang(func(context.Context) i18n.Lang { return i18n.ZhHans }),
	)
	if rep, err := w2.Tick(ctx, i18n.ZhHans); err != nil || rep.Pushed() != 0 {
		t.Fatalf("reload tick rep=%+v err=%v", rep, err)
	}
	if len(fs2.snapshot()) != 0 {
		t.Fatalf("after store reload the event must not re-push: %+v", fs2.snapshot())
	}
}

// staleGateStore returns a persisted (stale, pre-run) book on read and fails
// every write, reproducing a store whose Save never lands.
type staleGateStore struct {
	mu     sync.Mutex
	stale  json.RawMessage
	putErr error
	loads  int
	puts   int
}

func (s *staleGateStore) Setting(_ context.Context, _ string, out any) (bool, error) {
	s.mu.Lock()
	s.loads++
	raw := s.stale
	s.mu.Unlock()
	if len(raw) == 0 {
		return false, nil
	}
	if err := json.Unmarshal(raw, out); err != nil {
		return false, err
	}
	return true, nil
}

func (s *staleGateStore) PutSetting(_ context.Context, _ string, _ any) error {
	s.mu.Lock()
	s.puts++
	err := s.putErr
	s.mu.Unlock()
	return err
}

func TestWatchSaveFailureKeepsMemoryBook(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC)
	finished := now.Add(-2 * time.Minute)
	tasks := tasksDoc(runJSON("r1", "watch-run", "failed", "direct", finished.Add(-time.Hour), finished, ""))
	srv := evaServer(t, tasks, `{}`, http.StatusNotFound)
	defer srv.Close()

	st := &staleGateStore{
		stale:  json.RawMessage(`{"version":1,"seen":{},"times":[]}`),
		putErr: fmt.Errorf("disk full"),
	}
	fs := &fakeSender{}
	w := newTestWatch(t, srv, st, fs.send, now)

	if _, err := w.Tick(ctx, i18n.ZhHans); err != nil {
		t.Fatal(err)
	}
	if len(fs.snapshot()) != 1 {
		t.Fatalf("first tick should push once, calls=%d", len(fs.snapshot()))
	}
	// Second tick: Save failed, so the watch must keep its in-memory receipts
	// and not reload the stale store.
	if _, err := w.Tick(ctx, i18n.ZhHans); err != nil {
		t.Fatal(err)
	}
	if len(fs.snapshot()) != 1 {
		t.Fatalf("failing Save must not cause a repeated push, calls=%d", len(fs.snapshot()))
	}
	st.mu.Lock()
	loads := st.loads
	st.mu.Unlock()
	if loads != 1 {
		t.Fatalf("store loaded %d times, want only the start load after a failed save", loads)
	}
}

// flakyLoadStore fails the first failNext Setting reads and delegates the rest
// to an in-memory JSON store.
type flakyLoadStore struct {
	mu       sync.Mutex
	inner    *memSettingStore
	failNext int
	loads    int
	puts     int
}

func (s *flakyLoadStore) Setting(ctx context.Context, key string, out any) (bool, error) {
	s.mu.Lock()
	s.loads++
	fail := s.failNext > 0
	if fail {
		s.failNext--
	}
	s.mu.Unlock()
	if fail {
		return false, fmt.Errorf("store temporarily unavailable")
	}
	return s.inner.Setting(ctx, key, out)
}

func (s *flakyLoadStore) PutSetting(ctx context.Context, key string, v any) error {
	s.mu.Lock()
	s.puts++
	s.mu.Unlock()
	return s.inner.PutSetting(ctx, key, v)
}

func TestWatchLoadFailureIsFailClosed(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC)
	finished := now.Add(-2 * time.Minute)
	tasks := tasksDoc(runJSON("r1", "watch-run", "failed", "direct", finished.Add(-time.Hour), finished, ""))
	srv := evaServer(t, tasks, `{}`, http.StatusNotFound)
	defer srv.Close()

	// A durable book that already settled r1 as pushed.
	inner := newMemStore()
	seed := NewGate(func() time.Time { return now })
	seedNotice := testNotice("run_failed:r1", finished)
	seed.CommitPushed(Group{id: "eva:run_failed:r1", notices: []Notice{seedNotice}, at: finished}, now)
	if err := seed.Save(ctx, inner); err != nil {
		t.Fatal(err)
	}
	st := &flakyLoadStore{inner: inner, failNext: 1}
	fs := &fakeSender{}
	w := newTestWatch(t, srv, st, fs.send, now)

	// First load errors once: the tick must return before Plan/push/Save.
	if _, err := w.Tick(ctx, i18n.ZhHans); err == nil {
		t.Fatal("load error must be returned")
	}
	if got := fs.snapshot(); len(got) != 0 {
		t.Fatalf("failed load must push nothing, got %d", len(got))
	}
	st.mu.Lock()
	puts := st.puts
	st.mu.Unlock()
	if puts != 0 {
		t.Fatalf("failed load must not Save (which would overwrite receipts), puts=%d", puts)
	}

	// The durable receipt survived untouched.
	var book gateState
	ok, err := inner.Setting(ctx, settingGateKey, &book)
	if err != nil || !ok {
		t.Fatalf("receipt book missing after failed load: ok=%v err=%v", ok, err)
	}
	if _, ok := book.Seen["run_failed:r1"]; !ok {
		t.Fatalf("pre-existing receipt must remain: %+v", book.Seen)
	}

	// Second tick retries the load; r1 is settled, so still zero pushes.
	if _, err := w.Tick(ctx, i18n.ZhHans); err != nil {
		t.Fatal(err)
	}
	if got := fs.snapshot(); len(got) != 0 {
		t.Fatalf("reloaded book must suppress r1, pushes=%d", len(got))
	}
}

// fiveFreshFailures builds five failed runs spaced >10 min apart so each is
// its own coalesced group.
func fiveFreshFailures(now time.Time) string {
	var runs []string
	for i := range 5 {
		finished := now.Add(-time.Duration(5-i) * 11 * time.Minute)
		runs = append(runs, runJSON(
			fmt.Sprintf("g%d", i), fmt.Sprintf("group-%d", i), "failed", "direct",
			finished.Add(-time.Hour), finished, ""))
	}
	return tasksDoc(runs...)
}

func loadGateBook(t *testing.T, st SettingStore) gateState {
	t.Helper()
	var book gateState
	ok, err := st.Setting(context.Background(), settingGateKey, &book)
	if err != nil {
		t.Fatal(err)
	}
	if !ok {
		t.Fatal("gate book was never saved")
	}
	return book
}

// Fix s3-10 #3: with Lark down all planned deliveries fail; the cap-dropped
// group must not be settled as suppressed either, so none of the five is
// settled and the next tick retries all of them.
func TestWatchDeliveryFailureSettlesNothing(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC)
	srv := evaServer(t, fiveFreshFailures(now), `{}`, http.StatusNotFound)
	defer srv.Close()

	st := newMemStore()
	fs := &fakeSender{err: fmt.Errorf("lark down")}
	w := newTestWatch(t, srv, st, fs.send, now)

	rep, err := w.Tick(ctx, i18n.ZhHans)
	if err != nil {
		t.Fatal(err)
	}
	if rep.Pushed() != 0 || rep.Suppressed() != 0 {
		t.Fatalf("failed delivery tick must report 0 pushed/0 suppressed: %+v", rep)
	}
	if calls := len(fs.snapshot()); calls != HourlyCap {
		t.Fatalf("plan should attempt the %d cap-allowed groups, calls=%d", HourlyCap, calls)
	}
	book := loadGateBook(t, st)
	if len(book.Seen) != 0 {
		t.Fatalf("nothing may be settled after delivery failure: %+v", book.Seen)
	}
	if len(book.Times) != 0 {
		t.Fatalf("no push times may be committed: %+v", book.Times)
	}

	// Recovered next tick: all five are still fresh; four deliver and the fifth
	// is now genuinely over the cap against the committed times and settles.
	fs.err = nil
	rep2, err := w.Tick(ctx, i18n.ZhHans)
	if err != nil {
		t.Fatal(err)
	}
	if rep2.Pushed() != HourlyCap || rep2.Suppressed() != 1 {
		t.Fatalf("recovery tick = %+v want 4 pushed/1 suppressed", rep2)
	}
	book2 := loadGateBook(t, st)
	if len(book2.Seen) != 5 || len(book2.Times) != HourlyCap {
		t.Fatalf("after recovery want 5 receipts and 4 times, got seen=%d times=%d", len(book2.Seen), len(book2.Times))
	}
}

// With no sender wired, cap-dropped groups must not be settled either.
func TestWatchNoSenderSettlesNothing(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC)
	srv := evaServer(t, fiveFreshFailures(now), `{}`, http.StatusNotFound)
	defer srv.Close()

	st := newMemStore()
	w := newTestWatch(t, srv, st, nil, now)
	rep, err := w.Tick(ctx, i18n.ZhHans)
	if err != nil {
		t.Fatal(err)
	}
	if rep.Pushed() != 0 || rep.Suppressed() != 0 {
		t.Fatalf("no-sender tick must settle nothing: %+v", rep)
	}
	book := loadGateBook(t, st)
	if len(book.Seen) != 0 {
		t.Fatalf("no sender must not settle dropped groups: %+v", book.Seen)
	}
}

// s3-18 low #1: Tick fetches a 7 d window (the core filters since on
// last_activity_at), while the rules keep their 24 h cut. A stall on a task
// whose last activity is 25 h old must therefore still be derived and pushed.
func TestTickFetchWindowSevenDaysAndQuietTaskStall(t *testing.T) {
	now := time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC)
	quiet := now.Add(-25 * time.Hour)
	tasksJSON := fmt.Sprintf(`{"tasks":[{"taskId":"t1","title":"quiet task","status":"running","lastActivityAt":%q,"runs":[`+
		`{"runId":"r1","name":"stall-run","kind":"direct","status":"running","startedAt":%q,"runningSince":%q}`+
		`]}]}`,
		quiet.UTC().Format(time.RFC3339),
		quiet.UTC().Format(time.RFC3339),
		quiet.UTC().Format(time.RFC3339))

	var mu sync.Mutex
	var gotSince time.Time
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/agent-sessions/tasks" {
			t.Errorf("path = %s", r.URL.Path)
		}
		if s := r.URL.Query().Get("since"); s != "" {
			if ts, err := time.Parse(time.RFC3339, s); err == nil {
				mu.Lock()
				gotSince = ts
				mu.Unlock()
			}
		}
		w.Header().Set("content-type", "application/json")
		_, _ = w.Write([]byte(tasksJSON))
	}))
	defer srv.Close()

	fs := &fakeSender{}
	w := newTestWatch(t, srv, newMemStore(), fs.send, now)
	rep, err := w.Tick(context.Background(), i18n.ZhHans)
	if err != nil {
		t.Fatal(err)
	}
	if rep.Notices() != 1 || rep.Pushed() != 1 {
		t.Fatalf("quiet-task stall must be derived and pushed: %+v", rep)
	}
	got := fs.snapshot()
	if len(got) != 1 || !strings.Contains(got[0].Body(), "stall-run 已运行") || !strings.Contains(got[0].Body(), "仍未结束") {
		t.Fatalf("stall push wrong: %+v", got)
	}

	mu.Lock()
	since := gotSince
	mu.Unlock()
	wantSince := now.Add(-TaskFetchWindow)
	if since.IsZero() {
		t.Fatal("fetch URL carried no since")
	}
	if d := since.Sub(wantSince); d > time.Second || d < -time.Second {
		t.Fatalf("fetch since = %v want %v (7 d)", since, wantSince)
	}
}

// s3-18 low #2 end to end: a stall receipt from 8 d ago whose run is still
// running survives pruning and must not re-push across ticks/restarts. Once
// the run ends and leaves the derivation, the old receipt is pruned by age.
func TestWatchOldStallReceiptProtectedWhileRunLiveThenPrunedOnEnd(t *testing.T) {
	ctx := context.Background()
	base := time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC)
	cur := base
	oldAt := base.Add(-8 * 24 * time.Hour)

	st := newMemStore()
	seed := NewGate(func() time.Time { return oldAt })
	seedNotice := testRunNotice(KindStalled, "r1", oldAt)
	seed.CommitPushed(Group{id: "eva:run_stalled:r1", notices: []Notice{seedNotice}, at: oldAt}, oldAt)
	if err := seed.Save(ctx, st); err != nil {
		t.Fatal(err)
	}

	running := fmt.Sprintf(`{"runId":"r1","name":"stall-run","kind":"direct","status":"running","startedAt":%q,"runningSince":%q}`,
		oldAt.UTC().Format(time.RFC3339), oldAt.UTC().Format(time.RFC3339))
	ended := fmt.Sprintf(`{"runId":"r1","name":"stall-run","kind":"direct","status":"done","startedAt":%q,"finishedAt":%q}`,
		oldAt.UTC().Format(time.RFC3339), base.Add(-2*time.Minute).UTC().Format(time.RFC3339))

	var mu sync.Mutex
	body := tasksDoc(running)
	srv := dynamicTasksServer(t, &body, &mu)
	defer srv.Close()

	fs := &fakeSender{}
	w := New(
		WithBaseURL(srv.URL), WithPrincipal("p"), WithStore(st), WithSender(fs.send),
		WithClock(func() time.Time { return cur }),
		WithLang(func(context.Context) i18n.Lang { return i18n.ZhHans }),
	)

	// Tick 1: the 8 d-old receipt is protected because the stall is derived
	// again; no re-push and the receipt keeps its original At.
	if rep, err := w.Tick(ctx, i18n.ZhHans); err != nil || rep.Pushed() != 0 {
		t.Fatalf("live old stall must not re-push: rep=%+v err=%v", rep, err)
	}
	if calls := len(fs.snapshot()); calls != 0 {
		t.Fatalf("expected no push, got %d", calls)
	}
	book := loadGateBook(t, st)
	r, ok := book.Seen[idFor(KindStalled, "r1")]
	if !ok || !r.At.Equal(oldAt) {
		t.Fatalf("live receipt must survive with old At: %+v ok=%v", book.Seen, ok)
	}

	// Tick 2 after a restart (fresh Watch loads the persisted book): still no
	// push while the run is live.
	fs2 := &fakeSender{}
	w2 := New(
		WithBaseURL(srv.URL), WithPrincipal("p"), WithStore(st), WithSender(fs2.send),
		WithClock(func() time.Time { return cur }),
		WithLang(func(context.Context) i18n.Lang { return i18n.ZhHans }),
	)
	if _, err := w2.Tick(ctx, i18n.ZhHans); err != nil {
		t.Fatal(err)
	}
	if calls := len(fs2.snapshot()); calls != 0 {
		t.Fatalf("restart must not re-push the live stall, got %d", calls)
	}

	// The run ends (done is low/briefing-only and not a gate candidate): the
	// stall id leaves the derivation and the aged receipt is pruned.
	cur = base.Add(time.Minute)
	mu.Lock()
	body = tasksDoc(ended)
	mu.Unlock()
	if _, err := w2.Tick(ctx, i18n.ZhHans); err != nil {
		t.Fatal(err)
	}
	book2 := loadGateBook(t, st)
	if _, ok := book2.Seen[idFor(KindStalled, "r1")]; ok {
		t.Fatalf("ended run's old stall receipt must be pruned: %+v", book2.Seen)
	}
}
