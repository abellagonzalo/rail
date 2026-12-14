// Package proc starts subprocesses (spec §7). It implements runner.Process.
//
// Every subprocess runs in its own process group, and every signal proc
// sends goes to the whole group (§7.1). Stopping a process is the stop
// sequence of §7.2: SIGTERM, a grace period, then SIGKILL.
//
// proc owns the wording of a start failure caused by the cwd,
// "cwd <dir>: <errno text>" (§5.1); runner.StartFailure prefixes it with
// "cannot start: ".
package proc

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"syscall"
	"time"

	"github.com/abellagonzalo/rail/internal/runner"
)

// DefaultGrace is both waits of §7.2: between SIGTERM and SIGKILL, and for
// stdout/stderr EOF after the group leader exits.
const DefaultGrace = 10 * time.Second

// xOK is access(2)'s X_OK: for a directory, permission to search it.
const xOK = 0x1

// Proc is the real runner.Process.
type Proc struct {
	grace time.Duration
}

var _ runner.Process = Proc{}

// New returns the real runner.Process with the given grace (DefaultGrace
// outside tests).
func New(grace time.Duration) Proc { return Proc{grace: grace} }

// Spawn implements runner.Process.
func (p Proc) Spawn(ctx context.Context, cmd runner.Command) (runner.ProcResult, error) {
	c := exec.Command(cmd.Args[0], cmd.Args[1:]...)
	c.Dir = cmd.Cwd
	c.Env = cmd.Env
	c.Stdin = bytes.NewReader(cmd.Stdin)
	c.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}

	// Rail reads the pipes itself, so that Wait returns when the leader
	// exits and the EOF wait can be capped separately.
	outR, outW, err := os.Pipe()
	if err != nil {
		return runner.ProcResult{}, err
	}
	errR, errW, err := os.Pipe()
	if err != nil {
		outR.Close()
		outW.Close()
		return runner.ProcResult{}, err
	}
	c.Stdout, c.Stderr = outW, errW
	err = c.Start()
	outW.Close()
	errW.Close()
	if err != nil {
		outR.Close()
		errR.Close()
		if cwdErr := checkCwd(cmd.Cwd); cwdErr != nil {
			return runner.ProcResult{}, cwdErr
		}
		return runner.ProcResult{}, err
	}

	var stdout, stderr bytes.Buffer
	eof := make(chan struct{}, 2)
	drain := func(dst *bytes.Buffer, src *os.File) {
		_, _ = io.Copy(dst, src)
		eof <- struct{}{}
	}
	go drain(&stdout, outR)
	go drain(&stderr, errR)

	exited := make(chan struct{})
	go func() {
		_ = c.Wait() // the exit status is read from ProcessState
		close(exited)
	}()

	stops := p.supervise(ctx, cmd.Force, c.Process.Pid, exited)

	// The leader has exited: wait at most the grace for EOF, then close.
	done := 0
	timer := time.NewTimer(p.grace)
wait:
	for done < 2 {
		select {
		case <-eof:
			done++
		case <-timer.C:
			break wait
		}
	}
	timer.Stop()
	outR.Close()
	errR.Close()
	for ; done < 2; done++ { // the drains return once their pipe is closed
		<-eof
	}

	res := runner.ProcResult{Stdout: stdout.Bytes(), Stderr: stderr.Bytes(), Stops: stops}
	if code := c.ProcessState.ExitCode(); code >= 0 {
		res.ExitCode = &code
	}
	return res, nil
}

// checkCwd reports a cwd the subprocess cannot start in, naming it: the
// directory must exist, be a directory and be searchable. Spawn calls it
// after Start fails: setting SysProcAttr skips os.StartProcess's own cwd
// stat, so a failed chdir in the child surfaces as the exec of the command
// failing (fork/exec <sh>: ...).
func checkCwd(dir string) error {
	if dir == "" {
		return nil
	}
	fi, err := os.Stat(dir)
	if err != nil {
		var pe *fs.PathError
		if errors.As(err, &pe) {
			err = pe.Err
		}
		return fmt.Errorf("cwd %s: %w", dir, err)
	}
	if !fi.IsDir() {
		return fmt.Errorf("cwd %s: %w", dir, syscall.ENOTDIR)
	}
	if err := syscall.Access(dir, xOK); err != nil {
		return fmt.Errorf("cwd %s: %w", dir, err)
	}
	return nil
}

// supervise waits for the leader to exit, running the stop sequence when
// ctx ends or force closes, and returns the steps it took. A leader that
// has already exited is never signalled (§7.2).
func (p Proc) supervise(ctx context.Context, force <-chan struct{}, pid int, exited <-chan struct{}) []runner.Stop {
	var stops []runner.Stop
	// signal sends sig to the group unless the leader has exited, and
	// reports whether it did.
	signal := func(sig syscall.Signal, step, cause string) bool {
		select {
		case <-exited:
			return false
		default:
		}
		_ = syscall.Kill(-pid, sig)
		stops = append(stops, runner.Stop{Step: step, Cause: cause})
		return true
	}
	kill := func(cause string) []runner.Stop {
		signal(syscall.SIGKILL, runner.StepSIGKILL, cause)
		<-exited
		return stops
	}

	select {
	case <-exited:
		return nil
	case <-force:
		return kill(runner.CauseInterrupt)
	case <-ctx.Done():
	}
	select {
	case <-force: // a second interrupt already arrived
		return kill(runner.CauseInterrupt)
	default:
	}
	cause := runner.CauseInterrupt
	if errors.Is(context.Cause(ctx), context.DeadlineExceeded) {
		cause = runner.CauseTimeout
	}
	if !signal(syscall.SIGTERM, runner.StepSIGTERM, cause) {
		return nil
	}
	timer := time.NewTimer(p.grace)
	defer timer.Stop()
	select {
	case <-exited:
		return stops
	case <-force:
		return kill(runner.CauseInterrupt)
	case <-timer.C:
		return kill(cause)
	}
}
