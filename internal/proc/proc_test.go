package proc_test

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/abellagonzalo/rail/internal/proc"
	"github.com/abellagonzalo/rail/internal/runner"
)

func pathEnv() []string { return []string{"PATH=" + os.Getenv("PATH")} }

func sh(script string) runner.Command {
	return runner.Command{Args: []string{"sh", "-c", script}, Env: pathEnv()}
}

func TestSpawnCapturesStreamsExitCodeCwdAndEnv(t *testing.T) {
	dir := t.TempDir()
	res, err := proc.New(10*time.Second).Spawn(context.Background(), runner.Command{
		Args: []string{"sh", "-c", `pwd; echo "$GREETING" >&2; read x || echo "stdin empty"; exit 4`},
		Cwd:  dir,
		Env:  []string{"PATH=" + os.Getenv("PATH"), "GREETING=hello"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if got, want := string(res.Stdout), dir+"\nstdin empty\n"; got != want {
		t.Errorf("stdout = %q, want %q", got, want)
	}
	if string(res.Stderr) != "hello\n" {
		t.Errorf("stderr = %q", res.Stderr)
	}
	if res.ExitCode == nil || *res.ExitCode != 4 {
		t.Errorf("exit code = %v", res.ExitCode)
	}
	if len(res.Stops) != 0 {
		t.Errorf("stops = %v, want none", res.Stops)
	}
}

func TestSpawnFailsToStartInMissingDir(t *testing.T) {
	c := sh("true")
	c.Cwd = "/does/not/exist"
	_, err := proc.New(time.Second).Spawn(context.Background(), c)
	if err == nil {
		t.Fatal("expected a start error")
	}
	// The message names the cause, not the shell exec that failed (§5.1).
	if want := "cwd /does/not/exist: no such file or directory"; err.Error() != want {
		t.Errorf("err = %q, want %q", err, want)
	}
}

func TestSpawnFailsToStartWhenCwdIsAFile(t *testing.T) {
	file := filepath.Join(t.TempDir(), "f")
	if err := os.WriteFile(file, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	c := sh("true")
	c.Cwd = file
	_, err := proc.New(time.Second).Spawn(context.Background(), c)
	if want := "cwd " + file + ": not a directory"; err == nil || err.Error() != want {
		t.Errorf("err = %v, want %q", err, want)
	}
}

func TestSpawnFailsToStartWhenCwdCannotBeEntered(t *testing.T) {
	// Root ignores the permission bits, so as root the test runs itself
	// again as an unprivileged user.
	if !runUnprivileged(t) {
		return
	}
	dir := filepath.Join(t.TempDir(), "locked")
	if err := os.Mkdir(dir, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(dir, 0o700) })
	c := sh("true")
	c.Cwd = dir
	_, err := proc.New(time.Second).Spawn(context.Background(), c)
	if want := "cwd " + dir + ": permission denied"; err == nil || err.Error() != want {
		t.Errorf("err = %v, want %q", err, want)
	}
}

func TestSpawnKeepsStartErrorWhenCwdIsFine(t *testing.T) {
	for _, cwd := range []string{"", t.TempDir()} {
		c := runner.Command{Args: []string{"/does/not/exist/cmd"}, Cwd: cwd, Env: pathEnv()}
		_, err := proc.New(time.Second).Spawn(context.Background(), c)
		if want := "fork/exec /does/not/exist/cmd: no such file or directory"; err == nil || err.Error() != want {
			t.Errorf("cwd %q: err = %v, want the exec error unchanged", cwd, err)
		}
	}
}

// waitFor polls until the file exists.
func waitFor(t *testing.T, path string) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if _, err := os.Stat(path); err == nil {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("%s never appeared", path)
}

// alive reports whether pid is a live (non-zombie) process.
func alive(pid int) bool {
	if b, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid)); err == nil {
		// The state follows the parenthesised command name.
		s := string(b)
		rest := s[strings.LastIndex(s, ")")+2:]
		return !strings.HasPrefix(rest, "Z") && !strings.HasPrefix(rest, "X")
	} else if os.IsNotExist(err) {
		return false
	}
	return syscall.Kill(pid, 0) == nil
}

func eventually(cond func() bool) bool {
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return true
		}
		time.Sleep(10 * time.Millisecond)
	}
	return false
}

func stops(res runner.ProcResult) string {
	var parts []string
	for _, s := range res.Stops {
		parts = append(parts, s.Step+"/"+s.Cause)
	}
	return strings.Join(parts, ",")
}

func TestStopSendsSIGTERMToTheGroupReachingGrandchildren(t *testing.T) {
	dir := t.TempDir()
	ready := filepath.Join(dir, "ready")
	ctx, cancel := context.WithCancel(context.Background())
	go func() { waitFor(t, ready); cancel() }()

	res, err := proc.New(10*time.Second).Spawn(ctx,
		sh(`sleep 30 & echo $!; touch `+ready+`; wait`))
	if err != nil {
		t.Fatal(err)
	}
	if got := stops(res); got != "sigterm/interrupt" {
		t.Errorf("stops = %q, want sigterm/interrupt", got)
	}
	if res.ExitCode != nil {
		t.Errorf("exit code = %d, want nil (killed)", *res.ExitCode)
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(res.Stdout)))
	if err != nil {
		t.Fatalf("stdout %q: %v", res.Stdout, err)
	}
	if !eventually(func() bool { return !alive(pid) }) {
		syscall.Kill(pid, syscall.SIGKILL)
		t.Errorf("grandchild %d survived the group SIGTERM", pid)
	}
}

func TestTimeoutIsTheCauseWhenTheDeadlinePasses(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	res, err := proc.New(10*time.Second).Spawn(ctx, sh("sleep 30"))
	if err != nil {
		t.Fatal(err)
	}
	if got := stops(res); got != "sigterm/timeout" {
		t.Errorf("stops = %q, want sigterm/timeout", got)
	}
}

// ignoringTERM is a script whose whole group ignores SIGTERM; it touches
// ready once the trap is in place.
func ignoringTERM(ready string) runner.Command {
	return sh(`trap "" TERM; sleep 30 & echo $!; touch ` + ready + `; wait`)
}

func TestGraceThenSIGKILLWhenTERMIsIgnored(t *testing.T) {
	dir := t.TempDir()
	ready := filepath.Join(dir, "ready")
	ctx, cancel := context.WithCancel(context.Background())
	go func() { waitFor(t, ready); cancel() }()

	grace := 300 * time.Millisecond
	begin := time.Now()
	res, err := proc.New(grace).Spawn(ctx, ignoringTERM(ready))
	if err != nil {
		t.Fatal(err)
	}
	if got := stops(res); got != "sigterm/interrupt,sigkill/interrupt" {
		t.Errorf("stops = %q", got)
	}
	if took := time.Since(begin); took < grace || took > 5*time.Second {
		t.Errorf("took %s, want just over the %s grace", took, grace)
	}
	pid, _ := strconv.Atoi(strings.TrimSpace(string(res.Stdout)))
	if !eventually(func() bool { return !alive(pid) }) {
		syscall.Kill(pid, syscall.SIGKILL)
		t.Errorf("grandchild %d survived the group SIGKILL", pid)
	}
}

func TestForceKillsAtOnceDuringTheGrace(t *testing.T) {
	dir := t.TempDir()
	ready := filepath.Join(dir, "ready")
	ctx, cancel := context.WithCancel(context.Background())
	force := make(chan struct{})
	go func() {
		waitFor(t, ready)
		cancel()
		time.Sleep(50 * time.Millisecond)
		close(force)
	}()
	c := ignoringTERM(ready)
	c.Force = force
	begin := time.Now()
	res, err := proc.New(time.Minute).Spawn(ctx, c)
	if err != nil {
		t.Fatal(err)
	}
	if got := stops(res); got != "sigterm/interrupt,sigkill/interrupt" {
		t.Errorf("stops = %q", got)
	}
	if took := time.Since(begin); took > 10*time.Second {
		t.Errorf("took %s, want well under the grace", took)
	}
}

func TestForceAloneKillsWithoutSIGTERM(t *testing.T) {
	dir := t.TempDir()
	ready := filepath.Join(dir, "ready")
	force := make(chan struct{})
	go func() { waitFor(t, ready); close(force) }()
	c := ignoringTERM(ready)
	c.Force = force
	res, err := proc.New(time.Minute).Spawn(context.Background(), c)
	if err != nil {
		t.Fatal(err)
	}
	if got := stops(res); got != "sigkill/interrupt" {
		t.Errorf("stops = %q", got)
	}
}

func TestNormalExitNeverSignalsAndPipeWaitIsCapped(t *testing.T) {
	// The leader exits at once; a grandchild keeps stdout open.
	grace := 300 * time.Millisecond
	begin := time.Now()
	res, err := proc.New(grace).Spawn(context.Background(), sh(`sleep 30 & echo $!`))
	if err != nil {
		t.Fatal(err)
	}
	took := time.Since(begin)
	pid, err := strconv.Atoi(strings.TrimSpace(string(res.Stdout)))
	if err != nil {
		t.Fatalf("stdout %q: %v", res.Stdout, err)
	}
	defer syscall.Kill(pid, syscall.SIGKILL)
	if took < grace || took > 5*time.Second {
		t.Errorf("took %s, want just over the %s pipe wait", took, grace)
	}
	if res.ExitCode == nil || *res.ExitCode != 0 {
		t.Errorf("exit code = %v, want 0", res.ExitCode)
	}
	if len(res.Stops) != 0 {
		t.Errorf("stops = %v, want none", res.Stops)
	}
	if !alive(pid) {
		t.Error("the grandchild was signalled after a normal exit")
	}
}

func TestChildRunsInItsOwnProcessGroup(t *testing.T) {
	// A terminal Ctrl-C goes to rail's group only (§7.1).
	res, err := proc.New(time.Second).Spawn(context.Background(),
		sh(`ps -o pgid= -p $$ 2>/dev/null || cut -d' ' -f5 /proc/$$/stat`))
	if err != nil {
		t.Fatal(err)
	}
	pgid, err := strconv.Atoi(strings.TrimSpace(string(res.Stdout)))
	if err != nil {
		t.Fatalf("stdout %q: %v", res.Stdout, err)
	}
	if pgid == syscall.Getpgrp() {
		t.Errorf("child pgid %d is rail's own group", pgid)
	}
}
