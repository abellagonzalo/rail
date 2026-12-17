package runner_test

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/abellagonzalo/rail/internal/engine"
	"github.com/abellagonzalo/rail/internal/runner"
	"github.com/abellagonzalo/rail/internal/runner/runnertest"
)

func attempt(t *testing.T, ctx context.Context, s runnertest.Scripted, files engine.StageFiles, n int) (runner.Outcome, *runnertest.Process) {
	t.Helper()
	p := &runnertest.Process{Script: []runnertest.Scripted{s}}
	return runner.Attempt(ctx, p, runner.Command{Args: []string{"x"}}, files, n, 20*time.Millisecond), p
}

func reasonOf(r *engine.StageResult) string {
	if r == nil || r.Reason == nil {
		return "<nil>"
	}
	return *r.Reason
}

func TestAttemptNotStartedIsAnExitCodeErrorWithoutLogs(t *testing.T) {
	files := runnertest.NewFiles()
	o, _ := attempt(t, context.Background(), runnertest.Scripted{Err: errors.New("cwd /w: no such file or directory")}, files, 1)

	if o.End == nil || o.End.Status != engine.StatusError || reasonOf(o.End) != engine.ReasonExitCode ||
		o.End.Message != "cannot start: cwd /w: no such file or directory" {
		t.Fatalf("end = %+v", o.End)
	}
	if o.End.ExitCode != nil || len(o.End.Stops) != 0 || o.Started() {
		t.Errorf("exit code %v, stops %v, started %v", o.End.ExitCode, o.End.Stops, o.Started())
	}
	if len(files.Logs) != 0 {
		t.Errorf("logs = %v, want none", files.Logs)
	}
}

func TestAttemptThatExitedLeavesTheChecksToTheCaller(t *testing.T) {
	files := runnertest.NewFiles()
	o, _ := attempt(t, context.Background(), runnertest.Exited(3, "out\n", "err\n"), files, 2)

	if o.End != nil || !o.Started() {
		t.Fatalf("end = %+v, want nil", o.End)
	}
	if o.Res.ExitCode == nil || *o.Res.ExitCode != 3 || string(o.Res.Stdout) != "out\n" {
		t.Errorf("res = %+v", o.Res)
	}
	want := map[string]string{"2.stdout": "out\n", "2.stderr": "err\n"}
	if !reflect.DeepEqual(files.Logs, want) {
		t.Errorf("logs = %v, want %v", files.Logs, want)
	}
}

func TestAttemptKilledByASignalWithoutStopsHasNoExitCodeAndNoEnd(t *testing.T) {
	o, _ := attempt(t, context.Background(), runnertest.Scripted{Result: runner.ProcResult{Stderr: []byte("segv")}}, nil, 0)
	if o.End != nil || o.Res.ExitCode != nil {
		t.Errorf("end %+v, exit code %v", o.End, o.Res.ExitCode)
	}
}

func TestAttemptWithNilFilesSkipsTheLogs(t *testing.T) {
	o, _ := attempt(t, context.Background(), runnertest.Exited(0, "x", "y"), nil, 0)
	if o.End != nil || !o.Started() || string(o.Res.Stdout) != "x" {
		t.Errorf("exited: %+v", o)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	o, _ = attempt(t, ctx, runnertest.Hung("p"), nil, 0)
	if o.End == nil || !o.Started() {
		t.Errorf("stopped: %+v", o)
	}
}

func TestAttemptTimeoutAndInterrupt(t *testing.T) {
	timeoutCtx, cancelTimeout := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancelTimeout()
	interruptCtx, interrupt := context.WithCancel(context.Background())
	interrupt()

	for _, c := range []struct {
		name          string
		ctx           context.Context
		cause, reason string
		msg           string
	}{
		{"timeout", timeoutCtx, runner.CauseTimeout, engine.ReasonTimeout, "timed out after 20ms"},
		{"interrupt", interruptCtx, runner.CauseInterrupt, engine.ReasonInterrupted, "interrupted"},
	} {
		files := runnertest.NewFiles()
		o, _ := attempt(t, c.ctx, runnertest.Hung("partial"), files, 0)
		if o.End == nil || reasonOf(o.End) != c.reason || o.End.Message != c.msg || o.End.Output != nil {
			t.Errorf("%s: end = %+v", c.name, o.End)
			continue
		}
		want := []runner.Stop{{Step: runner.StepSIGTERM, Cause: c.cause}}
		if !reflect.DeepEqual(o.End.Stops, want) || o.End.ExitCode != nil || !o.Started() {
			t.Errorf("%s: stops %v, exit code %v", c.name, o.End.Stops, o.End.ExitCode)
		}
		if files.Logs["0.stdout"] != "partial" {
			t.Errorf("%s: logs = %v", c.name, files.Logs)
		}
	}
}

func TestAttemptSIGTERMThenSIGKILLTakesTheLastCauseAndKeepsTheExitCode(t *testing.T) {
	stops := []runner.Stop{
		{Step: runner.StepSIGTERM, Cause: runner.CauseTimeout},
		{Step: runner.StepSIGKILL, Cause: runner.CauseInterrupt},
	}
	o, _ := attempt(t, context.Background(), runnertest.Scripted{Result: runner.ProcResult{Stops: stops}}, nil, 0)
	if o.End == nil || reasonOf(o.End) != engine.ReasonInterrupted || !reflect.DeepEqual(o.End.Stops, stops) || o.End.ExitCode != nil {
		t.Fatalf("end = %+v", o.End)
	}

	// A process that exited during the grace period keeps its exit code.
	code := 143
	o, _ = attempt(t, context.Background(), runnertest.Scripted{Result: runner.ProcResult{ExitCode: &code, Stops: stops[:1]}}, nil, 0)
	if o.End == nil || reasonOf(o.End) != engine.ReasonTimeout || o.End.ExitCode == nil || *o.End.ExitCode != 143 {
		t.Fatalf("end = %+v", o.End)
	}
}

func TestAttemptPassesTheCommandAndCtxThrough(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Hour)
	defer cancel()
	_, p := attempt(t, ctx, runnertest.Exited(0, "", ""), nil, 0)
	dl, _ := ctx.Deadline()
	if len(p.Spawns) != 1 || !p.Spawns[0].Deadline.Equal(dl) || p.Spawns[0].Cmd.Args[0] != "x" {
		t.Errorf("spawns = %+v", p.Spawns)
	}
}

func TestEnvelopeResult(t *testing.T) {
	for _, c := range []struct{ status, reason string }{
		{engine.StatusCompleted, "<nil>"},
		{"needs-human", "<nil>"},
		{engine.StatusError, engine.ReasonReported},
	} {
		out := runner.EnvelopeResult(runner.Envelope{Status: c.status, Message: "m", Output: map[string]any{"a": 1}})
		if out.Status != c.status || out.Message != "m" || reasonOf(&out) != c.reason ||
			!reflect.DeepEqual(out.Output, map[string]any{"a": 1}) {
			t.Errorf("%s: got %+v reason %s", c.status, out.Result, reasonOf(&out))
		}
	}
}
