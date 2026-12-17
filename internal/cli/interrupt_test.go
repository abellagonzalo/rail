package cli

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// writePipeline writes pipeline.yaml to a fresh directory: stage a touches
// "ran" and the finally stage f touches "finally-ran" there, so a test can
// check that neither ran. It returns the directory.
func writePipeline(t *testing.T) string {
	t.Helper()
	work := t.TempDir()
	pipeline := "version: 1\nname: demo\nstages:\n  - id: a\n    type: deterministic\n    run: touch " + filepath.Join(work, "ran") + "\n" +
		"finally:\n  stages:\n    - id: f\n      type: deterministic\n      run: touch " + filepath.Join(work, "finally-ran") + "\n"
	if err := os.WriteFile(filepath.Join(work, "pipeline.yaml"), []byte(pipeline), 0o644); err != nil {
		t.Fatal(err)
	}
	return work
}

// assertNoStageRan fails the test if a writePipeline stage ran in work.
func assertNoStageRan(t *testing.T, work string) {
	t.Helper()
	for _, f := range []string{"ran", "finally-ran"} {
		if _, err := os.Stat(filepath.Join(work, f)); err == nil {
			t.Errorf("%s exists: a stage ran", f)
		}
	}
}

// pendingInterrupt returns an interrupt channel already holding a SIGINT.
func pendingInterrupt() chan string {
	sigs := make(chan string, 1)
	sigs <- "SIGINT"
	return sigs
}

// runIn runs `rail run <work>/<file> --state-dir <work>/.rail` with env and
// interrupts, and returns the exit code, stdout and stderr.
func runIn(t *testing.T, work, file string, env []string, interrupts chan string) (int, string, string) {
	t.Helper()
	var stdout, stderr bytes.Buffer
	code := runWithInterrupts([]string{filepath.Join(work, file), "--state-dir", filepath.Join(work, ".rail")},
		env, Stdio{Out: &stdout, Err: &stderr}, interrupts)
	return code, stdout.String(), stderr.String()
}

// An interrupt received before run_started exits 130 and leaves no run
// directory (§5.7).
func TestInterruptBeforeRunStartedLeavesNoRunDirectory(t *testing.T) {
	work := writePipeline(t)
	code, stdout, stderr := runIn(t, work, "pipeline.yaml", []string{"RAIL_TEST_RANDOM=a1b2c3"}, pendingInterrupt())

	if code != 130 {
		t.Errorf("exit code = %d, want 130", code)
	}
	if stderr != "" || stdout != "" {
		t.Errorf("stdout = %q, stderr = %q, want both empty", stdout, stderr)
	}
	if runs, _ := os.ReadDir(filepath.Join(work, ".rail", "runs")); len(runs) != 0 {
		t.Errorf("runs/ holds %v, want nothing", runs)
	}
	assertNoStageRan(t, work)
}

// Any failure before run_started prints its usual message and exits 130
// if an interrupt was received, 2 if not (§2.1, §5.7).
func TestFailureBeforeRunStartedExits130WhenInterrupted(t *testing.T) {
	cases := []struct {
		name   string
		file   string // in work
		env    []string
		stderr string // a substring of the message
	}{
		{"validation error", "invalid.yaml", nil, "name is required [missing-field]"},
		{"invalid test seam", "pipeline.yaml", []string{"RAIL_TEST_FAIL_REMOVE=yes"}, "rail: invalid RAIL_TEST_FAIL_REMOVE"},
	}
	for _, c := range cases {
		for _, interrupted := range []bool{true, false} {
			work := writePipeline(t)
			if err := os.WriteFile(filepath.Join(work, "invalid.yaml"), []byte("version: 1\nstages: []\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			sigs, want := make(chan string, 1), 2
			if interrupted {
				sigs, want = pendingInterrupt(), 130
			}
			code, stdout, stderr := runIn(t, work, c.file, c.env, sigs)
			if code != want {
				t.Errorf("%s, interrupted=%v: exit code = %d, want %d", c.name, interrupted, code, want)
			}
			if stdout != "" || !strings.Contains(stderr, c.stderr) {
				t.Errorf("%s, interrupted=%v: stdout = %q, stderr = %q, want stderr with %q", c.name, interrupted, stdout, stderr, c.stderr)
			}
			if _, err := os.Stat(filepath.Join(work, ".rail")); err == nil {
				t.Errorf("%s, interrupted=%v: state directory created", c.name, interrupted)
			}
			assertNoStageRan(t, work)
		}
	}
}

// RAIL_TEST_FAIL_REMOVE accepts only 1.
func TestInvalidFailRemoveSeam(t *testing.T) {
	if _, err := readSeams([]string{"RAIL_TEST_FAIL_REMOVE=yes"}); err == nil {
		t.Error("readSeams accepted RAIL_TEST_FAIL_REMOVE=yes")
	}
}
