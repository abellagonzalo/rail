// Package proc starts subprocesses (spec §7). It implements runner.Process.
//
// This is the minimal version: every subprocess runs in its own process
// group, but the SIGTERM/grace/SIGKILL stop sequence of §7.2 is not
// implemented yet; a stopped process group is killed at once.
package proc

import (
	"bytes"
	"context"
	"errors"
	"os/exec"
	"syscall"
	"time"

	"github.com/abellagonzalo/rail/internal/runner"
)

// pipeGrace bounds how long Spawn waits for stdout/stderr EOF after the
// process exits (§7.2).
const pipeGrace = 10 * time.Second

// Proc is the real runner.Process.
type Proc struct{}

var _ runner.Process = Proc{}

// New returns the real runner.Process.
func New() Proc { return Proc{} }

// Spawn runs cmd and waits for it. The error is set only when it could not
// be started.
func (Proc) Spawn(ctx context.Context, cmd []string, cwd string, env []string, stdin []byte) (runner.ProcResult, error) {
	c := exec.CommandContext(ctx, cmd[0], cmd[1:]...)
	c.Dir = cwd
	c.Env = env
	c.Stdin = bytes.NewReader(stdin)
	var stdout, stderr bytes.Buffer
	c.Stdout = &stdout
	c.Stderr = &stderr
	c.WaitDelay = pipeGrace
	c.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	c.Cancel = func() error { return syscall.Kill(-c.Process.Pid, syscall.SIGKILL) }

	if err := c.Start(); err != nil {
		return runner.ProcResult{}, err
	}
	err := c.Wait()
	res := runner.ProcResult{Stdout: stdout.Bytes(), Stderr: stderr.Bytes()}
	var exitErr *exec.ExitError
	switch {
	case err == nil || errors.As(err, &exitErr) || errors.Is(err, exec.ErrWaitDelay):
		if code := c.ProcessState.ExitCode(); code >= 0 {
			res.ExitCode = &code
		}
		return res, nil
	default:
		return res, err
	}
}
