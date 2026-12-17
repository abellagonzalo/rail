package cli

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// testRunDirs builds the run-directory adapter as `rail run` does, with the
// test seams read from env.
func testRunDirs(t *testing.T, env []string) (*runDirs, *bytes.Buffer) {
	t.Helper()
	s, err := readSeams(env)
	if err != nil {
		t.Fatal(err)
	}
	var stderr bytes.Buffer
	return newRunDirs(t.TempDir(), []byte("version: 1\n"), &stderr, s), &stderr
}

const testRunID = "20261212T143005Z-a1b2c3"

func TestRunDirRemoveDeletesTheDirectory(t *testing.T) {
	dirs, stderr := testRunDirs(t, nil)
	dir, err := dirs.Create(testRunID)
	if err != nil {
		t.Fatal(err)
	}
	if err := dir.Remove(); err != nil {
		t.Fatal(err)
	}
	if err := dir.Close(); err != nil {
		t.Errorf("Close after Remove: %v", err)
	}
	if runs, _ := os.ReadDir(filepath.Join(dirs.stateDir, "runs")); len(runs) != 0 {
		t.Errorf("runs/ holds %v, want nothing", runs)
	}
	if stderr.Len() != 0 {
		t.Errorf("stderr = %q, want empty", stderr.String())
	}
}

// With RAIL_TEST_FAIL_REMOVE=1 (§11.2), removal fails, reports the failure
// on stderr exactly once and keeps the run directory (§5.7).
func TestFailRemoveSeamKeepsTheDirectory(t *testing.T) {
	dirs, stderr := testRunDirs(t, []string{"RAIL_TEST_FAIL_REMOVE=1"})
	dir, err := dirs.Create(testRunID)
	if err != nil {
		t.Fatal(err)
	}
	if err := dir.Remove(); err == nil {
		t.Error("Remove succeeded, want the simulated failure")
	}
	if err := dir.Close(); err != nil {
		t.Errorf("Close: %v", err)
	}
	got := stderr.String()
	if strings.Count(got, "rail: cannot remove run directory: ") != 1 || strings.Count(got, "\n") != 1 {
		t.Errorf("stderr = %q, want exactly one cannot-remove line", got)
	}
	if _, err := os.Stat(filepath.Join(dirs.stateDir, "runs", testRunID, "pipeline.yaml")); err != nil {
		t.Errorf("run directory was emptied: %v", err)
	}
}

// A failed creation is reported on stderr exactly once (§5.7).
func TestRunDirCreateFailureIsReported(t *testing.T) {
	dirs, stderr := testRunDirs(t, nil)
	if _, err := dirs.Create("bad\x00id"); err == nil {
		t.Fatal("Create succeeded with an invalid run id")
	}
	got := stderr.String()
	if strings.Count(got, "rail: cannot create run directory: ") != 1 || strings.Count(got, "\n") != 1 {
		t.Errorf("stderr = %q, want exactly one cannot-create line", got)
	}
}
