// Package testkit holds the black-box golden harness (spec §11.5); the
// helper programs of §11.3 live under cmd/ and are put first on PATH.
//
// Test packages blank-import it so that `go test ./... -update` is accepted
// by every test binary.
package testkit

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

// Update rewrites golden files instead of comparing against them.
var Update = flag.Bool("update", false, "rewrite golden files")

// Default seams (§11.2) for every black-box case; a case may override them.
const (
	DefaultClock  = "2026-12-12T14:30:05.123Z,100ms"
	DefaultRandom = "a1b2c3"
)

var (
	buildOnce sync.Once
	binDir    string
	buildErr  error
	// mainCalled is set by Main before the tests run: Rail refuses to
	// build without it, since nothing would remove the build directory.
	mainCalled bool
)

// ModuleRoot returns the repository root (the directory holding go.mod).
func ModuleRoot(t testing.TB) string {
	t.Helper()
	out, err := exec.Command("go", "env", "GOMOD").Output()
	if err != nil {
		t.Fatalf("go env GOMOD: %v", err)
	}
	return filepath.Dir(strings.TrimSpace(string(out)))
}

// Rail builds the rail binary once per test process and returns its path.
// It also opens rail's and the helpers' source files, so go test's cache
// knows the test result depends on them.
// The binaries go into a rail-bin-* directory under $TMPDIR, which Main
// removes once the tests have finished: a package that uses the harness
// must call Main from its TestMain, or that directory is left behind. Rail
// checks this: without Main it fails the test and builds nothing.
func Rail(t testing.TB) string {
	t.Helper()
	return rail(t, mainCalled)
}

// rail is Rail with whether Main was called passed in, so tests can cover
// the missing-Main case in a package that does call Main.
func rail(t testing.TB, mainCalled bool) string {
	t.Helper()
	if !mainCalled {
		t.Fatal("testkit.Rail: call testkit.Main(m) from this package's TestMain, or the build directory leaks")
	}
	root := ModuleRoot(t)
	buildOnce.Do(func() {
		if buildErr = trackBuildInputs(root); buildErr != nil {
			return
		}
		binDir, buildErr = os.MkdirTemp("", "rail-bin-")
		if buildErr != nil {
			return
		}
		cmd := exec.Command("go", "build", "-o", filepath.Join(binDir, "rail"), "./cmd/rail")
		cmd.Dir = root
		if out, err := cmd.CombinedOutput(); err != nil {
			buildErr = fmt.Errorf("go build: %v\n%s", err, out)
			return
		}
		// Every helper under internal/testkit/cmd, under its real name.
		cmd = exec.Command("go", "build", "-o", filepath.Join(binDir, "helpers")+string(filepath.Separator), "./internal/testkit/cmd/...")
		cmd.Dir = root
		if out, err := cmd.CombinedOutput(); err != nil {
			buildErr = fmt.Errorf("go build helpers: %v\n%s", err, out)
		}
	})
	if buildErr != nil {
		t.Fatal(buildErr)
	}
	return filepath.Join(binDir, "rail")
}

// Case is a black-box case's case.json.
type Case struct {
	// Args are rail's arguments; "$WORK" in one is the working directory.
	Args []string `json:"args"`
	// Files copies extra inputs into the working directory: each key is a
	// destination relative to it, each value a source relative to the case
	// directory (e.g. a pipeline shared by several cases).
	Files map[string]string `json:"files"`
	// Env adds to rail's environment; "$WORK" in a value is the working
	// directory.
	Env     map[string]string `json:"env"`
	Signals []Signal          `json:"signals"`
}

// Signal is sent to rail's process group, as a terminal would, once the
// file When (relative to the working directory) exists and, if Contains is
// set, holds that text. Signals are sent in order.
type Signal struct {
	When     string `json:"when"`
	Contains string `json:"contains"`
	Signal   string `json:"signal"` // INT, TERM or HUP
}

var signalNames = map[string]syscall.Signal{
	"INT": syscall.SIGINT, "TERM": syscall.SIGTERM, "HUP": syscall.SIGHUP,
}

// RunCase runs one case directory: every file in it except case.json and
// want/ is copied into a fresh working directory, rail runs there with the
// case's args, and the outcome is compared with want/ (or written to it
// under -update). The outcome is exit_code, stdout, stderr and, under work/,
// every file the run created or changed in the working directory (the state
// directory included), with the working directory replaced by $WORK and the
// pid by 0.
func RunCase(t *testing.T, caseDir string) {
	t.Helper()
	var c Case
	raw, err := os.ReadFile(filepath.Join(caseDir, "case.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw, &c); err != nil {
		t.Fatalf("case.json: %v", err)
	}

	work, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := copyInputs(caseDir, work); err != nil {
		t.Fatal(err)
	}
	for dst, src := range c.Files {
		b, err := os.ReadFile(filepath.Join(caseDir, src))
		if err != nil {
			t.Fatalf("case.json files: %v", err)
		}
		if err := os.WriteFile(filepath.Join(work, dst), b, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	inputs := map[string]string{}
	if err := readTree(work, "work", inputs); err != nil {
		t.Fatal(err)
	}

	rail := Rail(t)
	env := map[string]string{
		"PATH":             filepath.Join(filepath.Dir(rail), "helpers") + string(os.PathListSeparator) + os.Getenv("PATH"),
		"RAIL_TEST_CLOCK":  DefaultClock,
		"RAIL_TEST_RANDOM": DefaultRandom,
	}
	for k, v := range c.Env {
		env[k] = strings.ReplaceAll(v, "$WORK", work)
	}
	args := make([]string, len(c.Args))
	for i, a := range c.Args {
		args[i] = strings.ReplaceAll(a, "$WORK", work)
	}
	cmd := exec.Command(rail, args...)
	cmd.Dir = work
	for k, v := range env {
		cmd.Env = append(cmd.Env, k+"="+v)
	}
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	// Rail leads its own process group, as in a terminal.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cmd.Start(); err != nil {
		t.Fatalf("starting rail: %v", err)
	}
	sent := make(chan error, 1)
	go func() { sent <- sendSignals(work, cmd.Process.Pid, c.Signals) }()
	err = cmd.Wait()
	if err := <-sent; err != nil {
		t.Fatal(err)
	}
	var exitErr *exec.ExitError
	if err != nil && !errors.As(err, &exitErr) {
		t.Fatalf("running rail: %v", err)
	}

	got := map[string]string{
		"exit_code": fmt.Sprintf("%d\n", cmd.ProcessState.ExitCode()),
		"stdout":    stdout.String(),
		"stderr":    stderr.String(),
	}
	after := map[string]string{}
	if err := readTree(work, "work", after); err != nil {
		t.Fatal(err)
	}
	for name, content := range after {
		if old, ok := inputs[name]; !ok || old != content {
			got[name] = content
		}
	}
	for name, content := range got {
		got[name] = normalize(name, content, work)
	}

	wantDir := filepath.Join(caseDir, "want")
	if *Update {
		if err := writeTree(wantDir, got); err != nil {
			t.Fatal(err)
		}
		CheckTracked(t, wantDir, "golden want/")
		return
	}
	want := map[string]string{}
	if _, err := os.Stat(wantDir); err != nil {
		t.Fatalf("no goldens (run with -update to create them): %v", err)
	}
	if err := readTree(wantDir, "", want); err != nil {
		t.Fatalf("reading goldens (run with -update to create them): %v", err)
	}
	CheckTracked(t, wantDir, "golden want/")
	compare(t, got, want)
}

// CheckTracked fails t for every file under dir that git does not track
// (untracked or ignored): it passes here but is missing from a fresh
// checkout. Each file is named as prefix followed by its slash-separated
// path relative to dir. It checks nothing outside a git work tree or
// without git. Under -update, files just written are untracked until
// committed: it only lists them in the test log, and a git failure is only
// logged, not failed.
func CheckTracked(t testing.TB, dir, prefix string) {
	t.Helper()
	checkTracked(t, dir, prefix, *Update)
}

// checkTracked is CheckTracked with the -update mode passed in, so tests
// can cover both modes without writing to the shared Update flag.
func checkTracked(t testing.TB, dir, prefix string, update bool) {
	t.Helper()
	untracked, inGit, err := untrackedFiles(dir)
	if err != nil {
		if update {
			t.Logf("could not check files are tracked by git: %v", err)
			return
		}
		t.Fatalf("checking files are tracked by git: %v", err)
	}
	if !inGit {
		t.Log("not in a git work tree (or no git): not checking files are tracked")
		return
	}
	if update {
		if len(untracked) > 0 {
			named := make([]string, len(untracked))
			for i, f := range untracked {
				named[i] = prefix + f
			}
			t.Logf("not tracked by git (git add them): %s", strings.Join(named, ", "))
		}
		return
	}
	for _, f := range untracked {
		t.Errorf("%s%s is not tracked by git (untracked or ignored): git add it, or fix the ignore rule", prefix, f)
	}
}

// sendSignals sends each signal to the process group pgid once its file
// exists.
func sendSignals(work string, pgid int, signals []Signal) error {
	for _, s := range signals {
		sig, ok := signalNames[s.Signal]
		if !ok {
			return fmt.Errorf("case.json: unknown signal %q", s.Signal)
		}
		deadline := time.Now().Add(30 * time.Second)
		for {
			if b, err := os.ReadFile(filepath.Join(work, s.When)); err == nil && strings.Contains(string(b), s.Contains) {
				break
			}
			if time.Now().After(deadline) {
				_ = syscall.Kill(-pgid, syscall.SIGKILL)
				return fmt.Errorf("%s never appeared (or never held %q)", s.When, s.Contains)
			}
			time.Sleep(10 * time.Millisecond)
		}
		if err := syscall.Kill(-pgid, sig); err != nil {
			return fmt.Errorf("sending SIG%s: %v", s.Signal, err)
		}
	}
	return nil
}

func copyInputs(caseDir, work string) error {
	return filepath.WalkDir(caseDir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(caseDir, p)
		if rel == "want" || rel == "case.json" {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		dst := filepath.Join(work, rel)
		if d.IsDir() {
			return os.MkdirAll(dst, 0o755)
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		return os.WriteFile(dst, b, 0o644)
	})
}

// readTree adds every regular file under root to files, keyed by prefix/rel.
func readTree(root, prefix string, files map[string]string) error {
	return filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel, _ := filepath.Rel(root, p)
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		files[filepath.ToSlash(filepath.Join(prefix, rel))] = string(b)
		return nil
	})
}

func writeTree(root string, files map[string]string) error {
	if err := os.RemoveAll(root); err != nil {
		return err
	}
	for name, content := range files {
		p := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			return err
		}
	}
	return nil
}

var pidField = regexp.MustCompile(`"pid": \d+`)

func normalize(name, content, work string) string {
	content = strings.ReplaceAll(content, work, "$WORK")
	if strings.HasSuffix(name, "state.json") {
		content = pidField.ReplaceAllString(content, `"pid": 0`)
	}
	return content
}

func compare(t *testing.T, got, want map[string]string) {
	t.Helper()
	names := map[string]bool{}
	for n := range got {
		names[n] = true
	}
	for n := range want {
		names[n] = true
	}
	sorted := make([]string, 0, len(names))
	for n := range names {
		sorted = append(sorted, n)
	}
	sort.Strings(sorted)
	for _, n := range sorted {
		g, inGot := got[n]
		w, inWant := want[n]
		switch {
		case !inWant:
			t.Errorf("unexpected file %s:\n%s", n, g)
		case !inGot:
			t.Errorf("missing file %s", n)
		case g != w:
			t.Errorf("%s differs\n--- got ---\n%s\n--- want ---\n%s", n, g, w)
		}
	}
}

// Main runs the package's tests, removes the build directory Rail made (if
// it made one) and exits with the tests' code. Every package that uses the
// harness calls it from its TestMain, and Rail fails the test if it did not:
//
//	func TestMain(m *testing.M) { testkit.Main(m) }
//
// A test process that is killed, or that panics, may still leave the
// directory behind.
func Main(m *testing.M) {
	mainCalled = true
	code := m.Run()
	if binDir != "" {
		if err := os.RemoveAll(binDir); err != nil {
			fmt.Fprintf(os.Stderr, "testkit: removing build directory: %v\n", err)
		}
	}
	os.Exit(code)
}
