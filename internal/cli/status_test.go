package cli

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/abellagonzalo/rail/internal/records"
)

// A running run whose recorded pid is alive prints `status running`,
// without `(process gone)` (§2.4). This test process is the live pid; a
// golden cannot freeze one, so this is a unit test, not a testdata/run case.
// Unfinished stages and iterations read `running`; an unfinished loop has
// no ` exit=`.
func TestWriteStatusRunningLivePID(t *testing.T) {
	end := "end"
	st := records.State{
		RunID:     "20261212T143005Z-a1b2c3",
		PID:       os.Getpid(),
		Pipeline:  records.PipelineRef{Name: "issue-worker"},
		Status:    records.RunRunning,
		StartedAt: "2026-12-12T14:30:05.123Z",
		Stages: []records.StageRecord{
			{ID: "setup", Result: &records.Result{Status: "completed"}},
			{ID: "process_queue", Iterations: []records.IterationRecord{
				{Iteration: 1, Exit: &end},
				{Iteration: 2},
			}},
		},
	}
	var out bytes.Buffer
	writeStatus(&out, st)
	want := "run 20261212T143005Z-a1b2c3 issue-worker\n" +
		"status running\n" +
		"started 2026-12-12T14:30:05.123Z\n" +
		"stage setup completed\n" +
		"stage process_queue running\n" +
		"  iteration 1 end\n" +
		"  iteration 2 running\n"
	if got := out.String(); got != want {
		t.Errorf("writeStatus:\ngot:\n%s\nwant:\n%s", got, want)
	}
}

// The status error paths that no testdata/run golden covers: invalid run
// ids, an unreadable state.json, and a malformed one under --json.
func TestStatusCommandErrors(t *testing.T) {
	stateDir := t.TempDir()
	runDir := filepath.Join(stateDir, "runs")
	if err := os.MkdirAll(filepath.Join(runDir, "bad"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(runDir, "bad", "state.json"), []byte("{"), 0o644); err != nil {
		t.Fatal(err)
	}
	dirFile := filepath.Join(runDir, "isdir", "state.json")
	if err := os.MkdirAll(dirFile, 0o755); err != nil {
		t.Fatal(err)
	}
	for name, tc := range map[string]struct {
		args           []string
		code           int
		stdout, stderr string
	}{
		"dot":            {[]string{"."}, 2, "", "rail: unknown run id .\n"},
		"dotdot":         {[]string{".."}, 2, "", "rail: unknown run id ..\n"},
		"separator":      {[]string{"a/b"}, 2, "", "rail: unknown run id a/b\n"},
		"unreadable":     {[]string{"isdir"}, 2, "", "rail: cannot read " + dirFile + ": is a directory\n"},
		"malformed":      {[]string{"bad"}, 2, "", "rail: cannot parse " + filepath.Join(runDir, "bad", "state.json") + ": unexpected end of JSON input\n"},
		"malformed json": {[]string{"bad", "--json"}, 0, "{", ""},
	} {
		t.Run(name, func(t *testing.T) {
			var out, errb bytes.Buffer
			args := append([]string{"--state-dir", stateDir}, tc.args...)
			code := statusCommand(args, Stdio{Out: &out, Err: &errb})
			if code != tc.code || out.String() != tc.stdout || errb.String() != tc.stderr {
				t.Errorf("status %v = %d, stdout %q, stderr %q; want %d, %q, %q",
					tc.args, code, out.String(), errb.String(), tc.code, tc.stdout, tc.stderr)
			}
		})
	}
}
