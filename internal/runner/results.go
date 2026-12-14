package runner

import (
	"time"

	"github.com/abellagonzalo/rail/internal/engine"
)

// ErrorResult is an error result with the given reason and message.
func ErrorResult(reason, msg string) engine.Result {
	return engine.Result{Status: engine.StatusError, Message: msg, Reason: &reason}
}

// Failure is an error stage result with the given reason and message.
func Failure(reason, msg string) engine.StageResult {
	return engine.StageResult{Result: ErrorResult(reason, msg)}
}

// StartFailure is the result of a subprocess that could not be started
// (§5.1): reason exit_code and message "cannot start: <cause>".
func StartFailure(cause error) engine.Result {
	return ErrorResult(engine.ReasonExitCode, "cannot start: "+cause.Error())
}

// StopReason is the reason and message of a stage that rail stopped for
// cause (§5.7): CauseTimeout or CauseInterrupt. The engine words an
// interrupted stage's message.
func StopReason(cause string, timeout time.Duration) (reason, msg string) {
	if cause == CauseTimeout {
		return engine.ReasonTimeout, "timed out after " + FormatDuration(timeout)
	}
	return engine.ReasonInterrupted, "interrupted"
}

// Stopped is the result of a subprocess that rail stopped (§5.7, §7.2), and
// false when it was not stopped. The last step's cause decides the reason,
// and every step is copied into the result's Stops. Callers add their own
// fields, such as the exit code or the attempt log.
func Stopped(res ProcResult, timeout time.Duration) (engine.StageResult, bool) {
	if len(res.Stops) == 0 {
		return engine.StageResult{}, false
	}
	out := Failure(StopReason(res.Stops[len(res.Stops)-1].Cause, timeout))
	for _, st := range res.Stops {
		out.Stops = append(out.Stops, engine.Stop{Step: st.Step, Cause: st.Cause})
	}
	return out, true
}
