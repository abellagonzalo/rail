package testkit

import (
	"fmt"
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

// recordTB records what CheckTracked reports instead of failing the test.
type recordTB struct {
	testing.TB
	errors []string
	logs   []string
}

func (r *recordTB) Helper() {}
func (r *recordTB) Errorf(format string, args ...any) {
	r.errors = append(r.errors, fmt.Sprintf(format, args...))
}
func (r *recordTB) Fatalf(format string, args ...any) {
	r.TB.Fatalf("unexpected Fatalf: "+format, args...)
}
func (r *recordTB) Log(args ...any) { r.logs = append(r.logs, fmt.Sprint(args...)) }
func (r *recordTB) Logf(format string, args ...any) {
	r.logs = append(r.logs, fmt.Sprintf(format, args...))
}

// A validate case whose expected.json is not committed fails, naming it.
func TestCheckTrackedValidateCase(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not on PATH")
	}
	repo := t.TempDir()
	runGit(t, repo, "init", "-q")
	caseDir := filepath.Join(repo, "validate", "new-case")
	writeTestFile(t, filepath.Join(caseDir, "pipeline.yaml"), "version: 1\n")
	runGit(t, repo, "add", ".")
	writeTestFile(t, filepath.Join(caseDir, "expected.json"), "{}\n")

	rec := &recordTB{TB: t}
	CheckTracked(rec, caseDir, "case file ")
	want := []string{"case file expected.json is not tracked by git (untracked or ignored): git add it, or fix the ignore rule"}
	if !reflect.DeepEqual(rec.errors, want) {
		t.Errorf("errors = %q, want %q", rec.errors, want)
	}

	runGit(t, repo, "add", ".")
	rec = &recordTB{TB: t}
	CheckTracked(rec, caseDir, "case file ")
	if rec.errors != nil {
		t.Errorf("errors with every file tracked = %q, want none", rec.errors)
	}
}

// Outside a git work tree nothing fails, and the log says why.
func TestCheckTrackedOutsideGit(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("GIT_CEILING_DIRECTORIES", filepath.Dir(dir))
	writeTestFile(t, filepath.Join(dir, "expected.json"), "{}\n")

	rec := &recordTB{TB: t}
	CheckTracked(rec, dir, "case file ")
	if rec.errors != nil {
		t.Errorf("errors outside git = %q, want none", rec.errors)
	}
	if want := []string{"not in a git work tree (or no git): not checking files are tracked"}; !reflect.DeepEqual(rec.logs, want) {
		t.Errorf("logs = %q, want %q", rec.logs, want)
	}
}

// Under -update an untracked file is only listed in the log.
func TestCheckTrackedUpdate(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not on PATH")
	}
	repo := t.TempDir()
	runGit(t, repo, "init", "-q")
	caseDir := filepath.Join(repo, "new-case")
	writeTestFile(t, filepath.Join(caseDir, "pipeline.yaml"), "version: 1\n")
	writeTestFile(t, filepath.Join(caseDir, "expected.json"), "{}\n")
	defer func(old bool) { *Update = old }(*Update)
	*Update = true

	rec := &recordTB{TB: t}
	CheckTracked(rec, caseDir, "case file ")
	if rec.errors != nil {
		t.Errorf("errors under -update = %q, want none", rec.errors)
	}
	want := []string{"not tracked by git (git add them): case file expected.json, case file pipeline.yaml"}
	if !reflect.DeepEqual(rec.logs, want) {
		t.Errorf("logs = %q, want %q", rec.logs, want)
	}
}

// Under -update a git failure does not fail the test, but the log says the
// check could not run.
func TestCheckTrackedUpdateGitError(t *testing.T) {
	dir := t.TempDir()
	writeTestFile(t, filepath.Join(dir, "expected.json"), "{}\n")
	bin := t.TempDir()
	writeTestFile(t, filepath.Join(bin, "git"), "#!/bin/sh\necho 'fatal: detected dubious ownership' >&2\nexit 128\n")
	if err := os.Chmod(filepath.Join(bin, "git"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin)
	defer func(old bool) { *Update = old }(*Update)
	*Update = true

	rec := &recordTB{TB: t}
	CheckTracked(rec, dir, "case file ")
	if rec.errors != nil {
		t.Errorf("errors under -update = %q, want none", rec.errors)
	}
	want := []string{"could not check files are tracked by git: git rev-parse: exit status 128: fatal: detected dubious ownership"}
	if !reflect.DeepEqual(rec.logs, want) {
		t.Errorf("logs = %q, want %q", rec.logs, want)
	}
}

// Under -update, outside a git work tree, the log says the check is skipped.
func TestCheckTrackedUpdateOutsideGit(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("GIT_CEILING_DIRECTORIES", filepath.Dir(dir))
	writeTestFile(t, filepath.Join(dir, "expected.json"), "{}\n")
	defer func(old bool) { *Update = old }(*Update)
	*Update = true

	rec := &recordTB{TB: t}
	CheckTracked(rec, dir, "case file ")
	if rec.errors != nil {
		t.Errorf("errors under -update = %q, want none", rec.errors)
	}
	if want := []string{"not in a git work tree (or no git): not checking files are tracked"}; !reflect.DeepEqual(rec.logs, want) {
		t.Errorf("logs = %q, want %q", rec.logs, want)
	}
}
