package machineresources

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/wireids"
)

// fakeHost answers MachineResources with fixed values (or err, or nil lists when empty) and records each
// excludeSpaces it was asked with.
type fakeHost struct {
	err   error
	empty bool
	asked []bool
}

func (h *fakeHost) MachineResources(_ context.Context, excludeSpaces bool) ([]assistantwire.MachineResourceSummary, []assistantwire.MachinePlacementRecommendation, bool, int, error) {
	h.asked = append(h.asked, excludeSpaces)
	if h.err != nil {
		return nil, nil, false, 0, h.err
	}
	if h.empty {
		return nil, nil, true, 0, nil
	}
	machines := []assistantwire.MachineResourceSummary{{ID: wireids.MachineID("m1"), Name: "Studio", State: assistantwire.MachineResourceStateOnline, Online: true}}
	recs := []assistantwire.MachinePlacementRecommendation{{MachineID: wireids.MachineID("m1"), Name: "Studio", Eligible: true, Rank: 1}}
	return machines, recs, true, 2, nil
}

// get serves one GET of the route on a mux RegisterRoutes bound, with role as the request's role header ("" sets none).
func get(t *testing.T, h *fakeHost, role string) *httptest.ResponseRecorder {
	t.Helper()
	mux := http.NewServeMux()
	RegisterRoutes(func(pattern string, fn http.HandlerFunc) { mux.HandleFunc(pattern, fn) }, h)
	req := httptest.NewRequest(http.MethodGet, "/api/v1/assistant/machine-resources", nil)
	if role != "" {
		req.Header.Set(assistantwire.RoleHeader, role)
	}
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	return rec
}

// Extension and scoped tokens read the machines without space sessions; a full device and a request with no role
// (a test's own) read them with.
func TestRouteLeavesOutSpacesForExtensionAndScopedTokens(t *testing.T) {
	for _, tc := range []struct {
		role string
		want bool
	}{{"extension", true}, {"scoped", true}, {"full", false}, {"", false}} {
		h := &fakeHost{}
		if rec := get(t, h, tc.role); rec.Code != http.StatusOK {
			t.Fatalf("role %q: status %d body %s", tc.role, rec.Code, rec.Body)
		}
		if !slices.Equal(h.asked, []bool{tc.want}) {
			t.Fatalf("role %q: excludeSpaces asked %v, want [%v]", tc.role, h.asked, tc.want)
		}
	}
}

// A read the host cannot make answers 503 with its error, and nothing of an answer.
func TestRouteAnswers503WhenTheReadFails(t *testing.T) {
	rec := get(t, &fakeHost{err: errors.New("machine list unavailable: hub away")}, "full")
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status %d, want 503; body %s", rec.Code, rec.Body)
	}
	body := rec.Body.String()
	if !strings.Contains(body, "machine list unavailable: hub away") || strings.Contains(body, `"machines"`) {
		t.Fatalf("body %s", body)
	}
}

// The answer is exactly the four keys the apps and extensions read, with the host's values.
func TestRouteAnswersMachinesRecommendationsCompleteAndExcludedCount(t *testing.T) {
	rec := get(t, &fakeHost{}, "extension")
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d body %s", rec.Code, rec.Body)
	}
	var got map[string]json.RawMessage
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	var keys []string
	for k := range got {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	if want := []string{"complete", "excluded_count", "machines", "recommendations"}; !slices.Equal(keys, want) {
		t.Fatalf("keys %v, want %v", keys, want)
	}
	var machines []assistantwire.MachineResourceSummary
	var recs []assistantwire.MachinePlacementRecommendation
	if err := json.Unmarshal(got["machines"], &machines); err != nil || len(machines) != 1 || machines[0].ID != "m1" || machines[0].State != assistantwire.MachineResourceStateOnline {
		t.Fatalf("machines %s (%v)", got["machines"], err)
	}
	if err := json.Unmarshal(got["recommendations"], &recs); err != nil || len(recs) != 1 || recs[0].MachineID != "m1" || !recs[0].Eligible || recs[0].Rank != 1 {
		t.Fatalf("recommendations %s (%v)", got["recommendations"], err)
	}
	if string(got["complete"]) != "true" || string(got["excluded_count"]) != "2" {
		t.Fatalf("complete %s excluded_count %s", got["complete"], got["excluded_count"])
	}
}

// With no computer to list, both lists answer [] (never null), even when the host hands over nil lists.
func TestRouteAnswersEmptyListsAsArrays(t *testing.T) {
	rec := get(t, &fakeHost{empty: true}, "full")
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d body %s", rec.Code, rec.Body)
	}
	var got map[string]json.RawMessage
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if string(got["machines"]) != "[]" || string(got["recommendations"]) != "[]" {
		t.Fatalf("machines %s recommendations %s, want [] and []", got["machines"], got["recommendations"])
	}
}
