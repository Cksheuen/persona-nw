package hub

import (
	"archive/zip"
	"bytes"
	"fmt"
	"testing"
	"time"
)

func buildArtifactTestZip(t *testing.T, entries map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, body := range entries {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatalf("zip create %q: %v", name, err)
		}
		if _, err := w.Write([]byte(body)); err != nil {
			t.Fatalf("zip write %q: %v", name, err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("zip close: %v", err)
	}
	return buf.Bytes()
}

func TestExtractArtifactZipDoesNotUnwrapUnsafeTopLevelPrefixes(t *testing.T) {
	limits := (ArtifactsLimitsConfig{}).effective()

	t.Run("unwraps benign single top-level directory", func(t *testing.T) {
		raw := buildArtifactTestZip(t, map[string]string{
			"dist/index.html": "<!doctype html><html><body>ok</body></html>",
			"dist/app.js":     "console.log(1);",
		})
		extracted, err := extractArtifactZip(raw, limits)
		if err != nil {
			t.Fatalf("extractArtifactZip: %v", err)
		}
		entries, _, err := validateArtifactFiles(extracted, limits, artifactModePath)
		if err != nil {
			t.Fatalf("validateArtifactFiles: %v", err)
		}
		if len(entries) != 2 {
			t.Fatalf("got %d entries, want 2", len(entries))
		}
	})

	rejected := []struct {
		name    string
		entries map[string]string
	}{
		{
			name: "parent_traversal_prefix",
			entries: map[string]string{
				"../index.html": "<html>pwn</html>",
				"../app.js":     "alert(1)",
			},
		},
		{
			name: "nested_dot_prefix",
			entries: map[string]string{
				"././index.html": "<html>dot</html>",
				"././app.js":     "console.log(1)",
			},
		},
		{
			name: "aws_credential_dir_prefix",
			entries: map[string]string{
				".aws/index.html":  "<html>ok</html>",
				".aws/config.json": `{"profile":"prod"}`,
			},
		},
		{
			name: "git_credential_dir_prefix",
			entries: map[string]string{
				".git/index.html": "<html>ok</html>",
				".git/HEAD.txt":   "ref: refs/heads/main",
			},
		},
		{
			name: "ssh_credential_dir_prefix",
			entries: map[string]string{
				".ssh/index.html": "<html>ok</html>",
				".ssh/config.txt": "Host prod",
			},
		},
		{
			name: "env_credential_dir_prefix",
			entries: map[string]string{
				".env.prod/index.html": "<html>ok</html>",
				".env.prod/vars.json":  `{"token":"secret"}`,
			},
		},
		{
			name: "reserved_persona_prefix",
			entries: map[string]string{
				"__persona/index.html": "<html>reserved</html>",
			},
		},
		{
			name: "reserved_state_prefix",
			entries: map[string]string{
				"__state/index.html": "<html>reserved</html>",
			},
		},
	}

	for _, tc := range rejected {
		t.Run(tc.name, func(t *testing.T) {
			raw := buildArtifactTestZip(t, tc.entries)
			extracted, err := extractArtifactZip(raw, limits)
			if err != nil {
				return
			}
			if _, _, err := validateArtifactFiles(extracted, limits, artifactModePath); err == nil {
				t.Fatalf("expected zip with unsafe top-level prefix (%s) to be rejected, but validateArtifactFiles accepted %+v", tc.name, extracted)
			}
		})
	}
}

func TestExtractArtifactZipSkipsDotSlashMacOSXAndDirEntry(t *testing.T) {
	limits := (ArtifactsLimitsConfig{}).effective()

	t.Run("root archive with dot-slash macosx metadata and root dir entry", func(t *testing.T) {
		raw := buildArtifactTestZip(t, map[string]string{
			"./":                      "",
			"./index.html":            "<!doctype html><html><body>ok</body></html>",
			"./__MACOSX/":             "",
			"./__MACOSX/._index.html": "appledouble",
			"./.DS_Store":             "ds",
		})
		extracted, err := extractArtifactZip(raw, limits)
		if err != nil {
			t.Fatalf("extractArtifactZip: %v", err)
		}
		entries, _, err := validateArtifactFiles(extracted, limits, artifactModePath)
		if err != nil {
			t.Fatalf("validateArtifactFiles: %v", err)
		}
		if len(entries) != 1 || entries[0].Path != "index.html" {
			t.Fatalf("got entries %+v, want only index.html", entries)
		}
	})

	t.Run("single top-level folder unwraps despite dot-slash macosx sibling", func(t *testing.T) {
		raw := buildArtifactTestZip(t, map[string]string{
			"./dist/index.html":            "<!doctype html><html><body>ok</body></html>",
			"./dist/app.js":                "console.log(1);",
			"./__MACOSX/dist/._index.html": "appledouble",
		})
		extracted, err := extractArtifactZip(raw, limits)
		if err != nil {
			t.Fatalf("extractArtifactZip: %v", err)
		}
		entries, _, err := validateArtifactFiles(extracted, limits, artifactModePath)
		if err != nil {
			t.Fatalf("validateArtifactFiles: %v", err)
		}
		if len(entries) != 2 || entries[0].Path != "app.js" || entries[1].Path != "index.html" {
			t.Fatalf("got entries %+v, want unwrapped [app.js, index.html]", entries)
		}
	})
}

func TestArtifactIngressBackwardClockAndEviction(t *testing.T) {
	var lim artifactIngress
	limits := defaultArtifactLimits()
	limits.RateLimitIPPerMin = 60    // ipRate = 1/s, ipBurst = 15
	limits.RateLimitTokenPerMin = 60 // tokRate = 1/s, tokBurst = 15

	base := time.Unix(1700000000, 0)
	// First request succeeds and leaves 14 credits in html:ip and html:tok.
	rel, ok := lim.enter("203.0.113.10:1234", "tok-a", true, limits, base)
	if !ok {
		t.Fatal("initial enter unexpectedly denied")
	}
	rel()

	// Wall clock steps backward by 60 seconds: credit must NOT go negative.
	steppedBack := base.Add(-60 * time.Second)
	rel, ok = lim.enter("203.0.113.10:1234", "tok-a", true, limits, steppedBack)
	if !ok {
		t.Fatal("enter after 60s backward clock step was spuriously denied")
	}
	rel()

	// Exhaust remaining credits at steppedBack, then advance 1 second: refill must resume immediately.
	for i := 0; i < 13; i++ {
		rel, ok = lim.enter("203.0.113.10:1234", "tok-a", true, limits, steppedBack)
		if !ok {
			t.Fatalf("expected burst request %d to succeed after backward clock step", i)
		}
		rel()
	}
	if _, ok := lim.enter("203.0.113.10:1234", "tok-a", true, limits, steppedBack); ok {
		t.Fatal("expected bucket to be exhausted after 15 requests")
	}
	rel, ok = lim.enter("203.0.113.10:1234", "tok-a", true, limits, steppedBack.Add(time.Second))
	if !ok {
		t.Fatal("expected bucket to refill 1s after backward clock step")
	}
	rel()

	// Fill bucket map to cap 8192 with future timestamps relative to a backward-stepped now.
	var capped artifactIngress
	future := base.Add(30 * time.Second)
	capped.buckets = make(map[string]artifactBucket, 8192)
	for i := 0; i < 8192; i++ {
		capped.buckets[fmt.Sprintf("seed:%d", i)] = artifactBucket{
			credit:   10,
			at:       future,
			timeSeen: future.Add(time.Duration(i) * time.Millisecond),
		}
	}
	rel, ok = capped.enter("203.0.113.99:4321", "tok-new", true, limits, base)
	if !ok {
		t.Fatal("enter at bucket cap unexpectedly denied")
	}
	rel()
	if got := len(capped.buckets); got > 8192 {
		t.Fatalf("buckets grew past 8192 cap after backward clock step: got %d", got)
	}
	if _, hasIP := capped.buckets["html:ip:"+shareSourceKey("203.0.113.99:4321")]; !hasIP {
		t.Fatal("newly inserted IP bucket was evicted by its own token bucket insertion")
	}
	if _, hasTok := capped.buckets["html:tok:tok-new"]; !hasTok {
		t.Fatal("newly inserted token bucket missing")
	}
}

func TestArtifactIngressRejectedTokenDoesNotDrainIPBucket(t *testing.T) {
	var lim artifactIngress
	limits := defaultArtifactLimits()
	limits.RateLimitIPPerMin = 40    // ipBurst = max(10, 10) = 10
	limits.RateLimitTokenPerMin = 60 // tokBurst = max(15, 15) = 15
	now := time.Unix(1700000000, 0)

	// Exhaust hot token from other IPs so html:tok:hot has 0 credit.
	for i := 0; i < 15; i++ {
		rel, ok := lim.enter(fmt.Sprintf("198.51.100.%d:1000", i+1), "hot", true, limits, now)
		if !ok {
			t.Fatalf("priming request %d failed", i)
		}
		rel()
	}

	// Victim IP hits the already-exhausted hot token 12 times (> ipBurst=10).
	const victimIP = "203.0.113.50:5555"
	for i := 0; i < 12; i++ {
		if _, ok := lim.enter(victimIP, "hot", true, limits, now); ok {
			t.Fatalf("expected request %d to exhausted token to be denied", i)
		}
	}

	// Victim IP must still have its full IP burst (10) available for another artifact token.
	for i := 0; i < 10; i++ {
		rel, ok := lim.enter(victimIP, "other-tok", true, limits, now)
		if !ok {
			t.Fatalf("victim IP request %d to unrelated artifact was denied after rejected hot-token hits", i)
		}
		rel()
	}
}
