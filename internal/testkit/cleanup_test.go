package testkit_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestRailBuildDirectoryIsRemoved(t *testing.T) {
	tmp := t.TempDir()
	other := "rail-bin-unrelated"
	if err := os.Mkdir(filepath.Join(tmp, other), 0o700); err != nil {
		t.Fatal(err)
	}
	binary, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(t.Context(), binary, "-test.run=^TestValidateCorpus$")
	cmd.Env = append(cmd.Environ(), "TMPDIR="+tmp)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("validate corpus subprocess: %v\n%s", err, out)
	}
	matches, err := filepath.Glob(filepath.Join(tmp, "rail-bin-*"))
	if err != nil {
		t.Fatal(err)
	}
	if len(matches) != 1 || filepath.Base(matches[0]) != other {
		t.Fatalf("unexpected build directories after child exit: %v", matches)
	}
}
