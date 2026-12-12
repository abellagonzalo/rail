// Package proc starts subprocesses (spec §7). It implements runner.Process.
//
// Every subprocess runs in its own process group, and every signal proc
// sends goes to the whole group (§7.1). Stopping a process is the stop
// sequence of §7.2: SIGTERM, a grace period, then SIGKILL.
package proc

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"syscall"
	"time"

	"github.com/abellagonzalo/rail/internal/runner"
)

// DefaultGrace is both waits of §7.2: between SIGTERM and SIGKILL, and for
// stdout/stderr EOF after the group leader exits.
const DefaultGrace = 10 * time.Second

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

// supervise waits for the leader to exit, running the stop sequence when
// ctx ends or force closes, and returns the steps it took.
func (p Proc) supervise(ctx context.Context, force <-chan struct{}, pid int, exited <-chan struct{}) []runner.Stop {
	var stops []runner.Stop
	signal := func(sig syscall.Signal, step, cause string) {
		_ = syscall.Kill(-pid, sig)
		stops = append(stops, runner.Stop{Step: step, Cause: cause})
	}
	select {
	case <-exited:
		return nil
	case <-force:
		signal(syscall.SIGKILL, runner.StepSIGKILL, runner.CauseInterrupt)
		<-exited
		return stops
	case <-ctx.Done():
	}

	cause := runner.CauseInterrupt
	if errors.Is(context.Cause(ctx), context.DeadlineExceeded) {
		cause = runner.CauseTimeout
	}
	select {
	case <-force: // a second interrupt already arrived
		signal(syscall.SIGKILL, runner.StepSIGKILL, runner.CauseInterrupt)
		<-exited
		return stops
	default:
	}
	signal(syscall.SIGTERM, runner.StepSIGTERM, cause)
	timer := time.NewTimer(p.grace)
	defer timer.Stop()
	select {
	case <-exited:
		return stops
	case <-force:
		signal(syscall.SIGKILL, runner.StepSIGKILL, runner.CauseInterrupt)
	case <-timer.C:
		signal(syscall.SIGKILL, runner.StepSIGKILL, cause)
	}
	<-exited
	return stops
}
