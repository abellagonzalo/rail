package cli

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// An interrupt received before run_started exits 130 and leaves no run
// directory (§5.7). The interrupt is fed to the channel before the run, so
// the engine sees it at its first state write, after the run directory was
// created.
func TestInterruptBeforeRunStartedLeavesNoRunDirectory(t *testing.T) {
	work := t.TempDir()
	t.Chdir(work)
	pipeline := "version: 1\nname: demo\nstages:\n  - id: a\n    type: deterministic\n    run: touch ran\n" +
		"finally:\n  stages:\n    - id: f\n      type: deterministic\n      run: touch finally-ran\n"
	if err := os.WriteFile("pipeline.yaml", []byte(pipeline), 0o644); err != nil {
		t.Fatal(err)
	}
	sigs := make(chan string, 1)
	sigs <- "SIGINT"
	var stdout, stderr bytes.Buffer
	code := runWithInterrupts([]string{"pipeline.yaml"}, []string{"RAIL_TEST_RANDOM=a1b2c3"},
		Stdio{Out: &stdout, Err: &stderr}, sigs)

	if code != 130 {
		t.Errorf("exit code = %d, want 130", code)
	}
	if stderr.Len() != 0 || stdout.Len() != 0 {
		t.Errorf("stdout = %q, stderr = %q, want both empty", stdout.String(), stderr.String())
	}
	runs, err := os.ReadDir(filepath.Join(work, ".rail", "runs"))
	if err != nil {
		t.Fatal(err)
	}
	if len(runs) != 0 {
		t.Errorf("runs/ holds %v, want nothing", runs)
	}
	for _, f := range []string{"ran", "finally-ran"} {
		if _, err := os.Stat(filepath.Join(work, f)); err == nil {
			t.Errorf("%s exists: a stage ran", f)
		}
	}
}

// runWithBlockedStateDir runs a one-stage pipeline whose state directory
// cannot be created: .rail is a regular file, so store.Create fails even when
// the tests run as root. It checks the failure is reported on stderr exactly
// once and returns the exit code.
func runWithBlockedStateDir(t *testing.T, interrupts chan string) int {
	t.Helper()
	work := t.TempDir()
	t.Chdir(work)
	pipeline := "version: 1\nname: demo\nstages:\n  - id: a\n    type: deterministic\n    run: touch ran\n"
	if err := os.WriteFile("pipeline.yaml", []byte(pipeline), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(".rail", nil, 0o644); err != nil {
		t.Fatal(err)
	}
	var out, errw bytes.Buffer
	code := runWithInterrupts([]string{"pipeline.yaml"}, []string{"RAIL_TEST_RANDOM=a1b2c3"},
		Stdio{Out: &out, Err: &errw}, interrupts)
	if out.Len() != 0 {
		t.Errorf("stdout = %q, want empty", out.String())
	}
	stderr := errw.String()
	if strings.Count(stderr, "rail: cannot create run directory: ") != 1 || strings.Count(stderr, "\n") != 1 {
		t.Errorf("stderr = %q, want exactly one cannot-create line", stderr)
	}
	if _, err := os.Stat(filepath.Join(work, "ran")); err == nil {
		t.Error("stage a ran")
	}
	return code
}

// An interrupt received before run_started exits 130 even when the run
// directory cannot be created; the create error is still reported (§5.7).
func TestInterruptBeforeRunStartedWinsOverCreateFailure(t *testing.T) {
	sigs := make(chan string, 1)
	sigs <- "SIGINT"
	code := runWithBlockedStateDir(t, sigs)
	if code != 130 {
		t.Errorf("exit code = %d, want 130", code)
	}
}

// Without an interrupt, a failed run-directory creation exits 1.
func TestCreateFailureWithoutInterruptExits1(t *testing.T) {
	code := runWithBlockedStateDir(t, make(chan string, 1))
	if code != 1 {
		t.Errorf("exit code = %d, want 1", code)
	}
}
