package proc_test

import (
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// unprivilegedEnv marks a test binary that runUnprivileged started, so it
// runs the test instead of re-executing again.
const unprivilegedEnv = "RAIL_TEST_UNPRIVILEGED"

// nobody is the uid and gid the re-executed test runs as.
const nobody = "65534"

// runUnprivileged makes the calling test run as an unprivileged user, for
// checks that root would pass by ignoring permission bits. It reports
// whether the caller should go on with the test body: true when the process
// is not root (or is the re-executed child), false when, as root, it has
// re-run the test under setpriv as uid/gid 65534 and reported the result.
//
// The child is a copy of the test binary in a fresh directory that uid
// 65534 can enter, limited to the calling test; that directory is also its
// cwd and TMPDIR, so its t.TempDir() is reachable too. The test is skipped
// only when setpriv is missing or cannot switch user (no CAP_SETUID); a
// TMPDIR the unprivileged user cannot reach fails it.
func runUnprivileged(t *testing.T) bool {
	t.Helper()
	if os.Getenv(unprivilegedEnv) != "" {
		if os.Geteuid() == 0 {
			t.Fatal("re-executed test still runs as root")
		}
		return true
	}
	if os.Geteuid() != 0 {
		return true
	}
	setpriv, err := exec.LookPath("setpriv")
	if err != nil {
		t.Skip("running as root and setpriv is not on PATH; cannot drop privileges")
	}
	drop := []string{"--reuid=" + nobody, "--regid=" + nobody, "--clear-groups"}
	if out, err := exec.Command(setpriv, slices.Concat(drop, []string{"true"})...).CombinedOutput(); err != nil {
		t.Skipf("running as root and setpriv cannot drop privileges: %v: %s", err, strings.TrimSpace(string(out)))
	}

	shared, err := os.MkdirTemp("", "rail-unprivileged-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(shared) })
	if err := os.Chmod(shared, 0o777); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command(setpriv, slices.Concat(drop, []string{"test", "-w", shared, "-a", "-x", shared})...).CombinedOutput(); err != nil {
		t.Fatalf("uid %s cannot enter %s (is TMPDIR under a directory only root can traverse?): %v: %s", nobody, shared, err, strings.TrimSpace(string(out)))
	}
	bin := filepath.Join(shared, "test.bin")
	if err := copyExecutable(os.Args[0], bin); err != nil {
		t.Fatal(err)
	}

	run := "^" + regexp.QuoteMeta(t.Name()) + "$"
	cmd := exec.Command(setpriv, slices.Concat(drop, []string{bin, "-test.run", run, "-test.v", "-test.count=1"})...)
	cmd.Dir = shared
	cmd.Env = append(childEnv(), unprivilegedEnv+"=1", "TMPDIR="+shared)
	out, err := cmd.CombinedOutput()
	t.Logf("unprivileged run (uid %s):\n%s", nobody, out)
	if err != nil {
		t.Fatalf("unprivileged run failed: %v", err)
	}
	if !strings.Contains(string(out), "--- PASS: "+t.Name()) {
		t.Fatal("unprivileged run did not pass the test")
	}
	return false
}

// childEnv is the environment minus what would point the child at files
// only root can write.
func childEnv() []string {
	var env []string
	for _, kv := range os.Environ() {
		name, _, _ := strings.Cut(kv, "=")
		switch name {
		case "TMPDIR", "GOCOVERDIR", unprivilegedEnv:
			continue
		}
		env = append(env, kv)
	}
	return env
}

// copyExecutable copies src to a new file dst that anyone can run.
func copyExecutable(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o755)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}
