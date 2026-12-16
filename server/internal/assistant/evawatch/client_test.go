package evawatch

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

const tasksFixture = `{
  "tasks": [
    {
      "taskId": "t1", "title": "Ship eva watch", "status": "running",
      "runs": [
        {"runId": "r1", "name": "watch-run", "kind": "direct", "status": "failed",
         "briefPath": "/tmp/b.md", "startedAt": "2026-12-15T08:00:00Z",
         "finishedAt": "2026-12-15T09:50:00Z"}
      ]
    }
  ]
}`

func TestClientFetchTasks(t *testing.T) {
	var gotQuery map[string]string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/agent-sessions/tasks" {
			t.Errorf("path = %s", r.URL.Path)
		}
		q := r.URL.Query()
		gotQuery = map[string]string{
			"status": q.Get("status"), "limit": q.Get("limit"),
			"principalId": q.Get("principalId"), "since": q.Get("since"),
		}
		w.Header().Set("content-type", "application/json")
		_, _ = w.Write([]byte(tasksFixture))
	}))
	defer srv.Close()

	c, err := NewClient(srv.URL, "eval-backtest-1120")
	if err != nil {
		t.Fatal(err)
	}
	since := time.Date(2026, 12, 15, 0, 0, 0, 0, time.UTC)
	tasks, err := c.FetchTasks(context.Background(), since)
	if err != nil {
		t.Fatal(err)
	}
	if len(tasks) != 1 || tasks[0].TaskID != "t1" || len(tasks[0].Runs) != 1 {
		t.Fatalf("parsed tasks = %+v", tasks)
	}
	if tasks[0].Runs[0].RunID != "r1" || tasks[0].Runs[0].Status != "failed" {
		t.Fatalf("run parse wrong: %+v", tasks[0].Runs[0])
	}
	if gotQuery["status"] != "all" || gotQuery["limit"] != "200" || gotQuery["principalId"] != "eval-backtest-1120" {
		t.Fatalf("query wrong: %+v", gotQuery)
	}
	if _, err := time.Parse(time.RFC3339, gotQuery["since"]); err != nil {
		t.Fatalf("since not RFC3339: %q %v", gotQuery["since"], err)
	}
}

func TestClientFetchDigestOK(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/memory/digest" {
			t.Errorf("path = %s", r.URL.Path)
		}
		_, _ = w.Write([]byte(`{
          "principalId":"eval-backtest-1120",
          "since":"2026-12-14T00:00:00Z","until":"2026-12-15T00:00:00Z",
          "counts":{"written":9,"superseded":4,"forgotten":5,"dropped":2,"restored":1},
          "entries":[
            {"entryId":"e1","at":"2026-12-14T10:00:00Z","action":"written","memoryId":"m1","kind":"user_preference","content":"记住一件事","confidence":0.9,"evidenceRefs":[{"kind":"conversation","refId":"c1"}],"source":"chat","reason":"explicit","replaces":[],"undoable":true},
            {"entryId":"e2","at":"2026-12-14T11:00:00Z","action":"superseded","memoryId":"m2","kind":"user_preference","content":"改掉一件事","replaces":["m3"],"undoable":false},
            {"entryId":"e3","at":"2026-12-14T12:00:00Z","action":"forgotten","memoryId":"m3","kind":"stale","content":"忘掉一件事","replaces":[],"undoable":false},
            {"entryId":"e4","at":"2026-12-14T13:00:00Z","action":"dropped","memoryId":"m4","kind":"user_preference","content":null,"replaces":[],"undoable":false}
          ]
        }`))
	}))
	defer srv.Close()
	c, _ := NewClient(srv.URL, "p")
	d, err := c.FetchDigest(context.Background(), time.Now().Add(-24*time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	// Counts are the authoritative whole-window totals and may exceed entries.
	if d.writtenCount != 9 || d.supersededCount != 4 || d.forgottenCount != 5 {
		t.Fatalf("counts wrong: %+v", d)
	}
	if len(d.entries) != 4 {
		t.Fatalf("entries = %d want 4 (null content retained as empty)", len(d.entries))
	}
	if d.entries[0].action != "written" || d.entries[0].content != "记住一件事" {
		t.Fatalf("written entry wrong: %+v", d.entries[0])
	}
	if d.entries[3].action != "dropped" || d.entries[3].content != "" {
		t.Fatalf("dropped/null entry wrong: %+v", d.entries[3])
	}
}

func TestClientDigest404IsMissing(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNotFound)
	}))
	defer srv.Close()
	c, _ := NewClient(srv.URL, "p")
	_, err := c.FetchDigest(context.Background(), time.Now())
	if !errors.Is(err, ErrDigestMissing) {
		t.Fatalf("404 err = %v want ErrDigestMissing", err)
	}
}

func TestClientBadJSONAndStatus(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{not json`))
	}))
	defer srv.Close()
	c, _ := NewClient(srv.URL, "p")
	if _, err := c.FetchTasks(context.Background(), time.Now()); err == nil {
		t.Fatal("bad JSON must error")
	}

	srv500 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer srv500.Close()
	c2, _ := NewClient(srv500.URL, "p")
	if _, err := c2.FetchDigest(context.Background(), time.Now()); err == nil || errors.Is(err, ErrDigestMissing) {
		t.Fatalf("500 must be a plain error, got %v", err)
	}
}

func TestClientTimeout(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		time.Sleep(2 * time.Second)
		_, _ = w.Write([]byte(`{}`))
	}))
	defer srv.Close()
	c, err := NewClient(srv.URL, "p")
	if err != nil {
		t.Fatal(err)
	}
	c.WithTimeout(80 * time.Millisecond)
	start := time.Now()
	if _, err := c.FetchTasks(context.Background(), time.Now()); err == nil {
		t.Fatal("slow server must time out")
	}
	if d := time.Since(start); d > time.Second {
		t.Fatalf("timeout took %v, budget not honored", d)
	}
}

func TestLoopbackURLRefused(t *testing.T) {
	good := []string{
		"http://127.0.0.1:8788",
		"http://localhost:8788",
		"http://[::1]:8788",
		"  http://127.0.0.1:8788/  ",
	}
	for _, raw := range good {
		if _, err := LoopbackURL(raw); err != nil {
			t.Errorf("LoopbackURL(%q) unexpected error: %v", raw, err)
		}
	}
	bad := []string{
		"http://example.com:8788",
		"http://203.0.113.10:8788",
		"http://198.51.100.1:8788",
		"https://127.0.0.1:8788",
		"http://127.0.0.1",       // no explicit port
		"http://127.0.0.1:0",     // port 0
		"http://127.0.0.1:99999", // bad port
		"http://user:pass@127.0.0.1:8788",
		"http://127.0.0.1:8788/path", // non-root path
		"http://127.0.0.1:8788?x=1",
		"not a url",
		"",
	}
	for _, raw := range bad {
		if _, err := LoopbackURL(raw); err == nil {
			t.Errorf("LoopbackURL(%q) must be refused", raw)
		}
		if _, err := NewClient(raw, "p"); err == nil {
			t.Errorf("NewClient(%q) must be refused", raw)
		}
	}
}
