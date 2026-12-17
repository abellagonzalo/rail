// Package shell is the StageRunner for deterministic stages (spec §3.2).
package shell

import (
	"context"
	"strings"

	"github.com/abellagonzalo/rail/internal/engine"
	"github.com/abellagonzalo/rail/internal/jsonx"
	"github.com/abellagonzalo/rail/internal/pipeline"
	"github.com/abellagonzalo/rail/internal/records"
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

	o := runner.Attempt(ctx, r.proc, runner.Command{
		Args: []string{"sh", "-c", req.Run}, Cwd: req.Cwd, Env: req.Env, Force: req.Force,
	}, req.Files, 0, req.Timeout)
	if o.End != nil {
		return *o.End
	}
	out := stageResult(o.Res, req)
	out.ExitCode = o.Res.ExitCode
	return out
}

// stageResult is the stage result of a subprocess that ran to its own exit,
// without its exit code.
func stageResult(res runner.ProcResult, req engine.Request) engine.StageResult {
	if res.ExitCode == nil || *res.ExitCode != 0 {
		return runner.Failure(engine.ReasonExitCode, runner.ExitMessage(res))
	}

	if req.Envelope {
		return envelopeResult(res, req.OutputSchema)
	}

	out := engine.StageResult{Result: records.Result{Status: engine.StatusCompleted}}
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
	return runner.EnvelopeResult(env)
}

func trimNewline(b []byte) string {
	s := string(b)
	if strings.HasSuffix(s, "\r\n") {
		return strings.TrimSuffix(s, "\r\n")
	}
	return strings.TrimSuffix(s, "\n")
}
