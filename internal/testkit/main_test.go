package testkit_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/abellagonzalo/rail/internal/testkit"
)

func TestMain(m *testing.M) {
	testkit.Main(m)
}

// cleanupChildEnv makes TestBuildDirChild do its work; its value is "pass"
// or "fail", the outcome the child test must have.
const cleanupChildEnv = "RAIL_TESTKIT_CLEANUP_CHILD"

// TestBuildDirChild is run only as a child of TestBuildDirRemoved: it makes
// the harness build rail, then passes or fails as asked.
func TestBuildDirChild(t *testing.T) {
	mode := os.Getenv(cleanupChildEnv)
	if mode == "" {
		t.Skip("run only by TestBuildDirRemoved")
	}
	testkit.Rail(t)
	if mode == "fail" {
		t.Fatal("failing on purpose")
	}
}

// TestBuildDirRemoved checks that the rail-bin-* build directory is gone
// once the test binary has finished, whether its tests passed or failed.
func TestBuildDirRemoved(t *testing.T) {
	if os.Getenv(cleanupChildEnv) != "" {
		t.Skip("parent test")
	}
	for _, mode := range []string{"pass", "fail"} {
		t.Run(mode, func(t *testing.T) {
			tmp := t.TempDir()
			cmd := exec.Command(os.Args[0], "-test.run=^TestBuildDirChild$")
			cmd.Env = append(os.Environ(), "TMPDIR="+tmp, cleanupChildEnv+"="+mode)
			out, err := cmd.CombinedOutput()
			if (err == nil) != (mode == "pass") {
				t.Fatalf("child test: err = %v, want it to %s\n%s", err, mode, out)
			}
			leaked, err := filepath.Glob(filepath.Join(tmp, "rail-bin-*"))
			if err != nil {
				t.Fatal(err)
			}
			if len(leaked) != 0 {
				t.Errorf("build directories left behind: %v\n%s", leaked, out)
			}
		})
	}
}
