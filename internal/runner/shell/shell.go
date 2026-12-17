// Package shell is the StageRunner for deterministic stages (spec §3.2).
package shell

import (
	"context"
	"strings"

	"github.com/abellagonzalo/rail/internal/engine"
	"github.com/abellagonzalo/rail/internal/jsonx"
	"github.com/abellagonzalo/rail/internal/pipeline"
	"github.com/abellagonzalo/rail/internal/runner"
)

// Runner runs a deterministic stage's `run` with `sh -c`.
type Runner struct {
	proc runner.Process
}

// New returns a Runner that starts subprocesses through proc.
func New(proc runner.Process) *Runner { return &Runner{proc: proc} }

// Run implements engine.StageRunner.
func (r *Runner) Run(ctx context.Context, req engine.Request) engine.StageResult {
	ctx, cancel := context.WithTimeout(ctx, req.Timeout)
	defer cancel()

	res, err := r.proc.Spawn(ctx, runner.Command{
		Args: []string{"sh", "-c", req.Run}, Cwd: req.Cwd, Env: req.Env, Force: req.Force,
	})
	if err != nil {
		return runner.Failure(engine.ReasonExitCode, runner.StartMessage(err))
	}
	if req.Files != nil {
		_ = req.Files.WriteLog(0, "stdout", res.Stdout)
		_ = req.Files.WriteLog(0, "stderr", res.Stderr)
	}
	out := stageResult(res, req)
	out.ExitCode = res.ExitCode
	return out
}

// stageResult is the stage result of a subprocess that ran, without its
// exit code.
func stageResult(res runner.ProcResult, req engine.Request) engine.StageResult {
	// Stopped: the last step's cause decides the reason and stdout is not
	// parsed (§5.7, §7.2). The engine words an interrupted stage's message.
	if stopped, ok := runner.Stopped(res, req.Timeout); ok {
		return stopped
	}
	if res.ExitCode == nil || *res.ExitCode != 0 {
		return runner.Failure(engine.ReasonExitCode, runner.ExitMessage(res))
	}

	if req.Envelope {
		return envelopeResult(res, req.OutputSchema)
	}

	out := engine.StageResult{Result: engine.Result{Status: engine.StatusCompleted}}
	switch req.ParseJSON {
	case pipeline.ParseJSONNever:
		out.Output = trimNewline(res.Stdout)
	case pipeline.ParseJSONAlways:
		v, err := jsonx.ParseOne(res.Stdout)
		if err != nil {
			return runner.Failure(engine.ReasonInvalidOutput, "invalid JSON on stdout: "+runner.StdoutJSONError(err).Error())
		}
		out.Output = v
	default: // auto
		if v, err := jsonx.ParseOne(res.Stdout); err == nil {
			out.Output = v
		} else {
			out.Output = trimNewline(res.Stdout)
		}
	}
	return out
}

// envelopeResult reads an exit-0 stdout as an envelope (§3.2). There are
// no repair retries for deterministic stages.
func envelopeResult(res runner.ProcResult, outputSchema map[string]any) engine.StageResult {
	v, err := jsonx.ParseOne(res.Stdout)
	if err != nil {
		return runner.Failure(engine.ReasonInvalidOutput, "invalid envelope: "+runner.StdoutJSONError(err).Error())
	}
	env, problems, err := runner.CheckEnvelope(v, outputSchema)
	if err != nil {
		return runner.Failure(engine.ReasonInvalidOutput, "invalid envelope: "+err.Error())
	}
	if len(problems) > 0 {
		return runner.Failure(engine.ReasonInvalidOutput, "invalid envelope: "+strings.Join(problems, "; "))
	}
	out := engine.StageResult{Result: engine.Result{Status: env.Status, Message: env.Message, Output: env.Output}}
	if env.Status == engine.StatusError {
		r := engine.ReasonReported
		out.Reason = &r
	}
	return out
}

func trimNewline(b []byte) string {
	s := string(b)
	if strings.HasSuffix(s, "\r\n") {
		return strings.TrimSuffix(s, "\r\n")
	}
	return strings.TrimSuffix(s, "\n")
}
