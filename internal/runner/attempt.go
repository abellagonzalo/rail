package runner

import (
	"context"
	"time"

	"github.com/abellagonzalo/rail/internal/engine"
	"github.com/abellagonzalo/rail/internal/records"
)

// Outcome is how one attempt went.
type Outcome struct {
	Res ProcResult
	End *engine.StageResult // nil when the subprocess ran to its own exit

	started bool
}

// Started reports whether the attempt's subprocess started: false only when
// End is the start failure.
func (o Outcome) Started() bool { return o.started }

// Attempt runs one subprocess and writes its logs. When the attempt ended
// the stage (not started, or stopped) End is that stage result, exit code
// and stops included; otherwise the caller checks Res.
//
// The caller owns the deadline: ctx carries it, and timeout only words the
// "timed out after …" message. Logs go under index n when files is non-nil;
// write errors are ignored. A stopped attempt's stdout must not be parsed
// (§5.7, §7.2).
func Attempt(ctx context.Context, p Process, cmd Command, files engine.StageFiles, n int, timeout time.Duration) Outcome {
	res, err := p.Spawn(ctx, cmd)
	if err != nil {
		end := Failure(engine.ReasonExitCode, StartMessage(err))
		return Outcome{End: &end}
	}
	if files != nil {
		_ = files.WriteLog(n, "stdout", res.Stdout)
		_ = files.WriteLog(n, "stderr", res.Stderr)
	}
	if end, ok := Stopped(res, timeout); ok {
		end.ExitCode = res.ExitCode
		return Outcome{Res: res, End: &end, started: true}
	}
	return Outcome{Res: res, started: true}
}

// EnvelopeResult is the stage result of a valid envelope: its status,
// message and output, with reason reported when the status is error.
func EnvelopeResult(env Envelope) engine.StageResult {
	out := engine.StageResult{Result: records.Result{Status: env.Status, Message: env.Message, Output: env.Output}}
	if env.Status == engine.StatusError {
		r := engine.ReasonReported
		out.Reason = &r
	}
	return out
}
