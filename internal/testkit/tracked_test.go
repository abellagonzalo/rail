package testkit

import (
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"testing"
)

func runGit(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

func writeTestFile(t *testing.T, p, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestUntrackedFiles(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not on PATH")
	}
	repo := t.TempDir()
	runGit(t, repo, "init", "-q")
	writeTestFile(t, filepath.Join(repo, ".gitignore"), "ignored/\n")
	want := filepath.Join(repo, "case", "want")
	writeTestFile(t, filepath.Join(want, "stdout"), "tracked\n")
	writeTestFile(t, filepath.Join(want, "work", "out.txt"), "tracked\n")
	runGit(t, repo, "add", ".")
	writeTestFile(t, filepath.Join(want, "stderr"), "untracked\n")
	writeTestFile(t, filepath.Join(want, "ignored", "x"), "ignored\n")
	if err := os.Symlink("stdout", filepath.Join(want, "link")); err != nil {
		t.Fatal(err)
	}

	got, inGit, err := untrackedFiles(want)
	if err != nil {
		t.Fatal(err)
	}
	if !inGit {
		t.Fatal("inGit = false inside a git work tree")
	}
	if w := []string{"ignored/x", "link", "stderr"}; !reflect.DeepEqual(got, w) {
		t.Errorf("untracked = %q, want %q", got, w)
	}
}

func TestUntrackedFilesOutsideGit(t *testing.T) {
	dir := t.TempDir()
	// Stop git from finding a repository above the temporary directory.
	t.Setenv("GIT_CEILING_DIRECTORIES", filepath.Dir(dir))
	writeTestFile(t, filepath.Join(dir, "stdout"), "x\n")

	got, inGit, err := untrackedFiles(dir)
	if err != nil {
		t.Fatal(err)
	}
	if inGit || got != nil {
		t.Errorf("untrackedFiles outside git = %q, %v; want nil, false", got, inGit)
	}
}

func TestUntrackedFilesNoGit(t *testing.T) {
	dir := t.TempDir()
	writeTestFile(t, filepath.Join(dir, "stdout"), "x\n")
	t.Setenv("PATH", t.TempDir())

	got, inGit, err := untrackedFiles(dir)
	if err != nil {
		t.Fatal(err)
	}
	if inGit || got != nil {
		t.Errorf("untrackedFiles without git = %q, %v; want nil, false", got, inGit)
	}
}
