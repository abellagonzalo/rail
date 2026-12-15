package cli

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// chdirToPipeline moves the test into a fresh directory holding
// pipeline.yaml: stage a touches "ran" and the finally stage f touches
// "finally-ran", so a test can check that neither ran. It returns the
// directory.
func chdirToPipeline(t *testing.T) string {
	t.Helper()
	work := t.TempDir()
	t.Chdir(work)
	pipeline := "version: 1\nname: demo\nstages:\n  - id: a\n    type: deterministic\n    run: touch ran\n" +
		"finally:\n  stages:\n    - id: f\n      type: deterministic\n      run: touch finally-ran\n"
	if err := os.WriteFile("pipeline.yaml", []byte(pipeline), 0o644); err != nil {
		t.Fatal(err)
	}
	return work
}

// assertNoStageRan fails the test if a chdirToPipeline stage ran in work.
func assertNoStageRan(t *testing.T, work string) {
	t.Helper()
	for _, f := range []string{"ran", "finally-ran"} {
		if _, err := os.Stat(filepath.Join(work, f)); err == nil {
			t.Errorf("%s exists: a stage ran", f)
		}
	}
}

// pendingInterrupt returns an interrupt channel already holding a SIGINT,
// so the engine sees it before run_started.
func pendingInterrupt() chan string {
	sigs := make(chan string, 1)
	sigs <- "SIGINT"
	return sigs
}

// An interrupt received before run_started exits 130 and leaves no run
// directory (§5.7). The interrupt is fed to the channel before the run, so
// the engine sees it at its first state write, after the run directory was
// created.
func TestInterruptBeforeRunStartedLeavesNoRunDirectory(t *testing.T) {
	work := chdirToPipeline(t)
	sigs := pendingInterrupt()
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
	assertNoStageRan(t, work)
}

// runWithBlockedStateDir runs the chdirToPipeline pipeline with a state
// directory that cannot be created: .rail is a regular file, so store.Create fails even when
// the tests run as root. It checks the failure is reported on stderr exactly
// once and returns the exit code.
func runWithBlockedStateDir(t *testing.T, interrupts chan string) int {
	t.Helper()
	work := chdirToPipeline(t)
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
	assertNoStageRan(t, work)
	return code
}

// An interrupt received before run_started exits 130 even when the run
// directory cannot be created; the create error is still reported (§5.7).
func TestInterruptBeforeRunStartedWinsOverCreateFailure(t *testing.T) {
	code := runWithBlockedStateDir(t, pendingInterrupt())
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

// With RAIL_TEST_FAIL_REMOVE=1 (§11.2), removing a not-started run's
// directory fails: rail still exits 130, reports the failure on stderr
// exactly once, and the run directory remains.
func TestInterruptBeforeRunStartedWithFailedRemoval(t *testing.T) {
	work := chdirToPipeline(t)
	sigs := pendingInterrupt()
	var stdout, stderr bytes.Buffer
	code := runWithInterrupts([]string{"pipeline.yaml"},
		[]string{"RAIL_TEST_RANDOM=a1b2c3", "RAIL_TEST_FAIL_REMOVE=1"},
		Stdio{Out: &stdout, Err: &stderr}, sigs)

	if code != 130 {
		t.Errorf("exit code = %d, want 130", code)
	}
	if stdout.Len() != 0 {
		t.Errorf("stdout = %q, want empty", stdout.String())
	}
	got := stderr.String()
	if strings.Count(got, "rail: cannot remove run directory: ") != 1 || strings.Count(got, "\n") != 1 {
		t.Errorf("stderr = %q, want exactly one cannot-remove line", got)
	}
	runs, err := os.ReadDir(filepath.Join(work, ".rail", "runs"))
	if err != nil {
		t.Fatal(err)
	}
	if len(runs) != 1 {
		t.Fatalf("runs/ holds %v, want the one run directory", runs)
	}
	if _, err := os.Stat(filepath.Join(work, ".rail", "runs", runs[0].Name(), "pipeline.yaml")); err != nil {
		t.Errorf("run directory was emptied: %v", err)
	}
	assertNoStageRan(t, work)
}

// RAIL_TEST_FAIL_REMOVE accepts only 1.
func TestInvalidFailRemoveSeam(t *testing.T) {
	if _, err := readSeams([]string{"RAIL_TEST_FAIL_REMOVE=yes"}); err == nil {
		t.Error("readSeams accepted RAIL_TEST_FAIL_REMOVE=yes")
	}
}
