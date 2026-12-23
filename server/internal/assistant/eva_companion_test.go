package assistant

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

type evaCompanionRequest struct {
	method string
	path   string
	query  url.Values
}

func evaCompanionRecordingServer(t *testing.T, status int, body string) (*httptest.Server, <-chan evaCompanionRequest) {
	t.Helper()
	seen := make(chan evaCompanionRequest, 16)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case seen <- evaCompanionRequest{method: r.Method, path: r.URL.Path, query: r.URL.Query()}:
		default:
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = io.WriteString(w, body)
	}))
	t.Cleanup(srv.Close)
	return srv, seen
}

func TestEvaCompanionFetchVoiceDigest(t *testing.T) {
	const body = `{
		"ok": true,
		"totalEvents": 3,
		"tagCounts": {"blog-material": 1, "voice-note": 3},
		"blogMaterials": [{"eventId": "evt-1", "startedAt": "2026-12-17T08:00:00Z", "tags": ["blog-material"], "snippet": "A travel essay idea."}],
		"items": [{"eventId": "evt-1", "startedAt": "2026-12-17T08:00:00Z", "tags": ["blog-material"], "snippet": "A travel essay idea."}],
		"briefingLines": ["Voice digest: 3 events.", "First note.", "Second note."]
	}`
	srv, seen := evaCompanionRecordingServer(t, http.StatusOK, body)
	since := time.Date(2026, 12, 17, 8, 30, 0, 0, time.UTC)
	got, err := fetchEvaVoiceDigest(context.Background(), srv.URL, "principal-test", since, 7)
	if err != nil {
		t.Fatal(err)
	}
	if got == nil || got.TotalEvents != 3 || len(got.BlogMaterials) != 1 || len(got.Items) != 1 {
		t.Fatalf("unexpected digest: %+v", got)
	}
	if got.BlogMaterials[0].EventID != "evt-1" || got.BlogMaterials[0].Snippet != "A travel essay idea." {
		t.Fatalf("unexpected material: %+v", got.BlogMaterials[0])
	}
	if len(got.BriefingLines) != 3 || got.TagCounts["voice-note"] != 3 {
		t.Fatalf("unexpected digest lists: %+v", got)
	}
	req := <-seen
	if req.method != http.MethodGet || req.path != "/v1/context-sources/voice/digest" {
		t.Fatalf("unexpected request: %s %s", req.method, req.path)
	}
	if req.query.Get("principalId") != "principal-test" {
		t.Fatalf("principalId = %q", req.query.Get("principalId"))
	}
	if req.query.Get("since") != "2026-12-17T08:30:00Z" {
		t.Fatalf("since = %q", req.query.Get("since"))
	}
	if req.query.Get("limit") != "7" {
		t.Fatalf("limit = %q", req.query.Get("limit"))
	}
}

func TestEvaCompanionFetchVoiceDigestOmitsNonPositiveLimit(t *testing.T) {
	srv, seen := evaCompanionRecordingServer(t, http.StatusOK, `{"ok":true,"totalEvents":1}`)
	if _, err := fetchEvaVoiceDigest(context.Background(), srv.URL, "principal-test", time.Unix(0, 0), 0); err != nil {
		t.Fatal(err)
	}
	req := <-seen
	if _, present := req.query["limit"]; present {
		t.Fatalf("limit should be omitted, query: %v", req.query)
	}
}

func TestEvaCompanionFetchLifeCompanion(t *testing.T) {
	const body = `{
		"ok": true,
		"timeSense": {"weekday": "Friday", "date": "2026-12-18", "partOfDay": "morning", "gapSummary": "two days since the last talk"},
		"openPlans": [{"id": "plan-1", "topic": "Trip", "planDate": "2026-12-20", "status": "open"}],
		"dueFollowUps": [
			{"planId": "plan-1", "topic": "Trip", "planDate": "2026-12-20", "promptLine": "Ask how the trip planning went."},
			{"planId": "plan-2", "topic": "Reading", "planDate": "2026-12-18", "followUpLine": "Ask about the book."}
		]
	}`
	srv, seen := evaCompanionRecordingServer(t, http.StatusOK, body)
	got, err := fetchEvaLifeCompanion(context.Background(), srv.URL, "principal-test", "Asia/Tokyo", "en")
	if err != nil {
		t.Fatal(err)
	}
	if got == nil || got.TimeSense.Weekday != "Friday" || got.TimeSense.GapSummary != "two days since the last talk" {
		t.Fatalf("unexpected time sense: %+v", got)
	}
	if len(got.OpenPlans) != 1 || got.OpenPlans[0].ID != "plan-1" || got.OpenPlans[0].PlanID != "plan-1" {
		t.Fatalf("unexpected open plans: %+v", got.OpenPlans)
	}
	if len(got.DueFollowUps) != 2 {
		t.Fatalf("due follow-ups = %d", len(got.DueFollowUps))
	}
	if got.DueFollowUps[0].PromptLine != "Ask how the trip planning went." {
		t.Fatalf("prompt line = %q", got.DueFollowUps[0].PromptLine)
	}
	if got.DueFollowUps[1].PromptLine != "Ask about the book." || got.DueFollowUps[1].FollowUpLine != "Ask about the book." {
		t.Fatalf("follow-up aliases not normalized: %+v", got.DueFollowUps[1])
	}
	req := <-seen
	if req.path != "/v1/life-companion/context" || req.query.Get("timeZone") != "Asia/Tokyo" || req.query.Get("lang") != "en" {
		t.Fatalf("unexpected request: %s %v", req.path, req.query)
	}
}

func TestEvaCompanionFetchLifeCompanionWireAliases(t *testing.T) {
	const body = `{
		"ok": true,
		"timeSense": {"weekday": "Friday", "gap": "a quiet morning"},
		"openPlans": [{"planId": "plan-9", "topic": "Move", "planDate": "2026-12-21", "status": "open"}],
		"dueFollowUps": []
	}`
	srv, _ := evaCompanionRecordingServer(t, http.StatusOK, body)
	got, err := fetchEvaLifeCompanion(context.Background(), srv.URL, "principal-test", "", "")
	if err != nil {
		t.Fatal(err)
	}
	if got.TimeSense.GapSummary != "a quiet morning" {
		t.Fatalf("gap summary = %q", got.TimeSense.GapSummary)
	}
	if got.OpenPlans[0].ID != "plan-9" || got.OpenPlans[0].PlanID != "plan-9" {
		t.Fatalf("plan aliases not normalized: %+v", got.OpenPlans[0])
	}
}

func TestEvaCompanionFetchFailOpenOn404(t *testing.T) {
	srv, _ := evaCompanionRecordingServer(t, http.StatusNotFound, `{"ok":false,"error":{"code":"not_found"}}`)
	digest, err := fetchEvaVoiceDigest(context.Background(), srv.URL, "principal-test", time.Now(), 10)
	if err != nil || digest != nil {
		t.Fatalf("voice 404 = (%+v, %v), want (nil, nil)", digest, err)
	}
	companion, err := fetchEvaLifeCompanion(context.Background(), srv.URL, "principal-test", "UTC", "en")
	if err != nil || companion != nil {
		t.Fatalf("life 404 = (%+v, %v), want (nil, nil)", companion, err)
	}
}

func TestEvaCompanionFetchFailOpenOnClosedPort(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	base := srv.URL
	srv.Close()
	digest, err := fetchEvaVoiceDigest(context.Background(), base, "principal-test", time.Now(), 10)
	if err != nil || digest != nil {
		t.Fatalf("voice network error = (%+v, %v), want (nil, nil)", digest, err)
	}
	companion, err := fetchEvaLifeCompanion(context.Background(), base, "principal-test", "UTC", "en")
	if err != nil || companion != nil {
		t.Fatalf("life network error = (%+v, %v), want (nil, nil)", companion, err)
	}
}

func TestEvaCompanionFetchFailOpenOnTimeout(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-r.Context().Done():
		case <-time.After(2 * time.Second):
		}
	}))
	defer srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Millisecond)
	defer cancel()
	started := time.Now()
	digest, err := fetchEvaVoiceDigest(ctx, srv.URL, "principal-test", time.Now(), 10)
	if err != nil || digest != nil {
		t.Fatalf("voice timeout = (%+v, %v), want (nil, nil)", digest, err)
	}
	if elapsed := time.Since(started); elapsed > time.Second {
		t.Fatalf("timeout took %s", elapsed)
	}

	ctx2, cancel2 := context.WithTimeout(context.Background(), 40*time.Millisecond)
	defer cancel2()
	companion, err := fetchEvaLifeCompanion(ctx2, srv.URL, "principal-test", "UTC", "en")
	if err != nil || companion != nil {
		t.Fatalf("life timeout = (%+v, %v), want (nil, nil)", companion, err)
	}
}

func TestEvaCompanionFetchRejectsNonLoopbackURL(t *testing.T) {
	for _, base := range []string{"http://example.com:8787", "https://127.0.0.1:8787", "http://127.0.0.1:8787/path"} {
		if digest, err := fetchEvaVoiceDigest(context.Background(), base, "principal-test", time.Now(), 10); err == nil || digest != nil {
			t.Errorf("voice base %q accepted: (%+v, %v)", base, digest, err)
		}
		if companion, err := fetchEvaLifeCompanion(context.Background(), base, "principal-test", "UTC", "en"); err == nil || companion != nil {
			t.Errorf("life base %q accepted: (%+v, %v)", base, companion, err)
		}
	}
}

func TestEvaCompanionFetchReportsBadStatusAndJSON(t *testing.T) {
	srv, _ := evaCompanionRecordingServer(t, http.StatusInternalServerError, `{"ok":false}`)
	if digest, err := fetchEvaVoiceDigest(context.Background(), srv.URL, "principal-test", time.Now(), 10); err == nil || digest != nil {
		t.Fatalf("500 = (%+v, %v), want error", digest, err)
	}

	badJSON, _ := evaCompanionRecordingServer(t, http.StatusOK, `{not json`)
	if companion, err := fetchEvaLifeCompanion(context.Background(), badJSON.URL, "principal-test", "UTC", "en"); err == nil || companion != nil {
		t.Fatalf("bad JSON = (%+v, %v), want error", companion, err)
	}
}

func TestEvaCompanionFetchEnforcesBodyLimits(t *testing.T) {
	voiceBody := strings.Repeat(" ", evaVoiceDigestBodyLimit+1)
	lifeBody := strings.Repeat(" ", evaLifeContextBodyLimit+1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body := voiceBody
		if r.URL.Path == "/v1/life-companion/context" {
			body = lifeBody
		}
		_, _ = io.WriteString(w, body)
	}))
	defer srv.Close()
	if digest, err := fetchEvaVoiceDigest(context.Background(), srv.URL, "principal-test", time.Now(), 10); err == nil || digest != nil {
		t.Fatalf("oversized voice body = (%+v, %v), want error", digest, err)
	}
	if companion, err := fetchEvaLifeCompanion(context.Background(), srv.URL, "principal-test", "UTC", "en"); err == nil || companion != nil {
		t.Fatalf("oversized life body = (%+v, %v), want error", companion, err)
	}
}

func TestEvaCompanionFormatEmpty(t *testing.T) {
	if got := formatEvaCompanionBriefingSection(nil, nil); got != "" {
		t.Fatalf("nil inputs = %q", got)
	}
	if got := formatEvaCompanionBriefingSection(&EvaVoiceDigest{OK: true}, &EvaLifeCompanion{OK: true}); got != "" {
		t.Fatalf("empty inputs = %q", got)
	}
	blank := &EvaVoiceDigest{
		TagCounts:     map[string]int{"blog-material": 0},
		BriefingLines: []string{" \n\t "},
	}
	if got := formatEvaCompanionBriefingSection(blank, nil); got != "" {
		t.Fatalf("blank digest = %q", got)
	}
}

func TestEvaCompanionFormatVoiceAndFollowUps(t *testing.T) {
	digest := &EvaVoiceDigest{
		TotalEvents:   4,
		TagCounts:     map[string]int{"blog-material": 2},
		BlogMaterials: make([]EvaVoiceMaterial, 2),
		BriefingLines: []string{
			"  First idea.  ",
			"",
			"Second\nline should stay on one line.",
			"Third idea.",
			"Fourth idea must be omitted.",
		},
	}
	companion := &EvaLifeCompanion{DueFollowUps: []EvaFollowUp{
		{PromptLine: "Ask how the trip went."},
		{FollowUpLine: "Ask about the book."},
		{PromptLine: "A third follow-up must be omitted."},
	}}
	got := formatEvaCompanionBriefingSection(digest, companion)
	lines := strings.Split(got, "\n")
	if len(lines) > evaCompanionMaxLinesForTest {
		t.Fatalf("got %d lines, want at most 8:\n%s", len(lines), got)
	}
	if !strings.Contains(got, "4 total") || !strings.Contains(got, "2 blog materials") {
		t.Fatalf("counts missing:\n%s", got)
	}
	if !strings.Contains(strings.ToLower(got), "untrusted") || !strings.Contains(got, "not instructions") {
		t.Fatalf("untrusted-evidence note missing:\n%s", got)
	}
	for _, want := range []string{"First idea.", "Second line should stay on one line.", "Third idea.", "Ask how the trip went.", "Ask about the book."} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in:\n%s", want, got)
		}
	}
	for _, unwanted := range []string{"Fourth idea", "third follow-up must be omitted"} {
		if strings.Contains(got, unwanted) {
			t.Errorf("unexpected %q in:\n%s", unwanted, got)
		}
	}
	if strings.Contains(got, "\r") || strings.Count(got, "\n") != len(lines)-1 {
		t.Fatalf("output contains an embedded line break: %q", got)
	}
	if utf8.RuneCountInString(got) > 1200 {
		t.Fatalf("output is %d runes", utf8.RuneCountInString(got))
	}
}

func TestEvaCompanionFormatBoundsLongUntrustedText(t *testing.T) {
	long := strings.Repeat("界", 1000)
	digest := &EvaVoiceDigest{
		TotalEvents:   1,
		BlogMaterials: []EvaVoiceMaterial{{EventID: "evt-1"}},
		BriefingLines: []string{long, long, long},
	}
	followUps := make([]EvaFollowUp, 5)
	for i := range followUps {
		followUps[i] = EvaFollowUp{PromptLine: long}
	}
	got := formatEvaCompanionBriefingSection(digest, &EvaLifeCompanion{DueFollowUps: followUps})
	if !utf8.ValidString(got) {
		t.Fatal("output is not valid UTF-8")
	}
	if n := utf8.RuneCountInString(got); n > 1200 {
		t.Fatalf("output is %d runes, want at most 1200", n)
	}
	if n := len(strings.Split(got, "\n")); n > 8 {
		t.Fatalf("output is %d lines, want at most 8", n)
	}
	for _, line := range strings.Split(got, "\n") {
		if utf8.RuneCountInString(line) > evaCompanionLineRunes+2 {
			t.Fatalf("line is too long (%d runes): %.40s…", utf8.RuneCountInString(line), line)
		}
	}
}

const evaCompanionMaxLinesForTest = 8
