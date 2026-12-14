package testkit_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/abellagonzalo/rail/internal/testkit"
)

// limitsResult is the JSON object scripts/rail/check-limits prints.
type limitsResult struct {
	OK      bool     `json:"ok"`
	Session *float64 `json:"session"`
	Weekly  *float64 `json:"weekly"`
	Reason  string   `json:"reason"`
}

const testToken = "test-access-token"

// usageServer serves body with status for the usage endpoint, and fails the
// test if the request does not carry the bearer token and beta header.
func usageServer(t *testing.T, status int, body string) string {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("Authorization"); got != "Bearer "+testToken {
			t.Errorf("Authorization = %q", got)
		}
		if got := r.Header.Get("anthropic-beta"); got != "oauth-2025-04-20" {
			t.Errorf("anthropic-beta = %q", got)
		}
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	return srv.URL
}

// configDir writes a credentials file whose token expires at expiresAt and
// returns the directory, for CLAUDE_CONFIG_DIR.
func configDir(t *testing.T, expiresAt time.Time) string {
	t.Helper()
	dir := t.TempDir()
	creds := map[string]any{"claudeAiOauth": map[string]any{
		"accessToken": testToken,
		"expiresAt":   expiresAt.UnixMilli(),
	}}
	b, err := json.Marshal(creds)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".credentials.json"), b, 0o600); err != nil {
		t.Fatal(err)
	}
	return dir
}

// runCheckLimits runs check-limits with args (90 95 when nil) and returns its
// parsed stdout and its stderr; it fails the test if the helper does not exit 0.
func runCheckLimits(t *testing.T, cfgDir, url string, args ...string) (limitsResult, string) {
	t.Helper()
	if args == nil {
		args = []string{"90", "95"}
	}
	script := filepath.Join(testkit.ModuleRoot(t), "scripts", "rail", "check-limits")
	cmd := exec.Command(script, args...)
	cmd.Env = append(os.Environ(), "CLAUDE_CONFIG_DIR="+cfgDir, "USAGE_URL="+url)
	var stderr strings.Builder
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("check-limits: %v\nstderr: %s", err, stderr.String())
	}
	var res limitsResult
	if err := json.Unmarshal(out, &res); err != nil {
		t.Fatalf("stdout is not JSON: %v\n%s", err, out)
	}
	return res, stderr.String()
}

func usage(session, weekly float64, sessionLock, weeklyLock string) string {
	nullIfEmpty := func(s string) any {
		if s == "" {
			return nil
		}
		return s
	}
	b, _ := json.Marshal(map[string]any{
		"five_hour":      map[string]any{"utilization": session, "resets_at": "2026-12-14T21:40:00+00:00", "locked_reason": nullIfEmpty(sessionLock)},
		"seven_day":      map[string]any{"utilization": weekly, "resets_at": "2026-12-21T05:00:00+00:00", "locked_reason": nullIfEmpty(weeklyLock)},
		"seven_day_opus": map[string]any{"utilization": 100.0},
	})
	return string(b)
}

func num(f float64) *float64 { return &f }

func TestCheckLimits(t *testing.T) {
	valid := time.Now().Add(time.Hour)
	cases := []struct {
		name string
		body string
		want limitsResult
	}{
		{"under both limits", usage(42, 60, "", ""),
			limitsResult{OK: true, Session: num(42), Weekly: num(60)}},
		{"session over", usage(92, 60, "", ""),
			limitsResult{OK: false, Session: num(92), Weekly: num(60), Reason: "session limit 92% ≥ 90%"}},
		{"weekly over", usage(10, 96, "", ""),
			limitsResult{OK: false, Session: num(10), Weekly: num(96), Reason: "weekly limit 96% ≥ 95%"}},
		{"exactly at the session threshold", usage(90, 0, "", ""),
			limitsResult{OK: false, Session: num(90), Weekly: num(0), Reason: "session limit 90% ≥ 90%"}},
		{"decimal utilization as the endpoint sends it",
			`{"five_hour":{"utilization":92.0,"locked_reason":null},"seven_day":{"utilization":95.5,"locked_reason":null}}`,
			limitsResult{OK: false, Session: num(92), Weekly: num(95.5), Reason: "session limit 92% ≥ 90%, weekly limit 95.5% ≥ 95%"}},
		{"weekly window locked", usage(10, 20, "", "rate_limited"),
			limitsResult{OK: false, Session: num(10), Weekly: num(20), Reason: "weekly limit locked: rate_limited"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, stderr := runCheckLimits(t, configDir(t, valid), usageServer(t, http.StatusOK, c.body))
			assertLimits(t, got, c.want)
			if stderr != "" {
				t.Errorf("unexpected stderr: %s", stderr)
			}
		})
	}
}

// TestCheckLimitsFailsOpen: when usage cannot be read, or the thresholds are
// not numbers, check-limits lets the issue go ahead with a warning on stderr.
func TestCheckLimitsFailsOpen(t *testing.T) {
	valid := func(t *testing.T) string { return configDir(t, time.Now().Add(time.Hour)) }
	over := usage(99, 99, "", "")
	type reply struct {
		status int
		body   string
	}
	cases := []struct {
		name   string
		cfgDir func(t *testing.T) string
		reply  *reply // nil: the endpoint must not be called
		args   []string
		warn   string
	}{
		{"missing credentials file", func(t *testing.T) string { return t.TempDir() }, nil, nil, "no credentials file"},
		{"expired token", func(t *testing.T) string { return configDir(t, time.Now().Add(-time.Minute)) }, nil, nil, "access token expired"},
		{"bad JSON", valid, &reply{http.StatusOK, "<html>"}, nil, "unexpected reply"},
		{"unexpected JSON", valid, &reply{http.StatusOK, `{"five_hour":null}`}, nil, "no five_hour/seven_day utilization"},
		{"valid JSON then junk", valid, &reply{http.StatusOK, usage(1, 2, "", "") + "\n<html>"}, nil, "unexpected reply"},
		{"HTTP error", valid, &reply{http.StatusUnauthorized, over}, nil, "401"},
		{"missing thresholds", valid, nil, []string{}, "thresholds must be numbers"},
		{"non-numeric threshold", valid, nil, []string{"90", "lots"}, "thresholds must be numbers"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			url := "http://127.0.0.1:1/unused"
			if c.reply != nil {
				url = usageServer(t, c.reply.status, c.reply.body)
			}
			got, stderr := runCheckLimits(t, c.cfgDir(t), url, c.args...)
			assertLimits(t, got, limitsResult{OK: true})
			if !strings.HasPrefix(stderr, "check-limits: ") || !strings.Contains(stderr, c.warn) {
				t.Errorf("stderr = %q, want a check-limits warning containing %q", stderr, c.warn)
			}
		})
	}
}

func assertLimits(t *testing.T, got, want limitsResult) {
	t.Helper()
	deref := func(p *float64) any {
		if p == nil {
			return nil
		}
		return *p
	}
	if got.OK != want.OK || got.Reason != want.Reason || deref(got.Session) != deref(want.Session) || deref(got.Weekly) != deref(want.Weekly) {
		t.Errorf("got  ok=%v session=%v weekly=%v reason=%q\nwant ok=%v session=%v weekly=%v reason=%q",
			got.OK, deref(got.Session), deref(got.Weekly), got.Reason, want.OK, deref(want.Session), deref(want.Weekly), want.Reason)
	}
}
