package runner_test

import (
	"errors"
	"testing"
	"time"

	"github.com/abellagonzalo/rail/internal/engine"
	"github.com/abellagonzalo/rail/internal/runner"
)

func TestStoppedIsFalseWhenNothingWasStopped(t *testing.T) {
	if _, ok := runner.Stopped(runner.ProcResult{}, time.Minute); ok {
		t.Error("an unstopped subprocess reported as stopped")
	}
}

func TestStoppedTakesTheReasonFromTheLastStepAndCopiesEveryStep(t *testing.T) {
	for _, c := range []struct {
		last, reason, msg string
	}{
		{runner.CauseTimeout, engine.ReasonTimeout, "timed out after 1m30s"},
		{runner.CauseInterrupt, engine.ReasonInterrupted, "interrupted"},
	} {
		stops := []runner.Stop{
			{Step: runner.StepSIGTERM, Cause: runner.CauseInterrupt},
			{Step: runner.StepSIGKILL, Cause: c.last},
		}
		out, ok := runner.Stopped(runner.ProcResult{Stops: stops}, 90*time.Second)
		if !ok || out.Status != engine.StatusError || *out.Reason != c.reason || out.Message != c.msg {
			t.Errorf("%s: got %+v", c.last, out.Result)
		}
		if len(out.Stops) != 2 || out.Stops[0] != (engine.Stop{Step: runner.StepSIGTERM, Cause: runner.CauseInterrupt}) ||
			out.Stops[1] != (engine.Stop{Step: runner.StepSIGKILL, Cause: c.last}) {
			t.Errorf("%s: stops %+v", c.last, out.Stops)
		}
	}
}

func TestStartFailureIsAnExitCodeErrorNamingTheCause(t *testing.T) {
	got := runner.StartFailure(errors.New("cwd /work/missing: no such file or directory"))
	if got.Status != engine.StatusError || got.Reason == nil || *got.Reason != engine.ReasonExitCode {
		t.Errorf("status %q reason %v, want error with %q", got.Status, got.Reason, engine.ReasonExitCode)
	}
	if want := "cannot start: cwd /work/missing: no such file or directory"; got.Message != want {
		t.Errorf("message %q, want %q", got.Message, want)
	}
}
