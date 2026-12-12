// Package shell is the StageRunner for deterministic stages (spec §3.2).
package shell

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/abellagonzalo/rail/internal/engine"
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
		return failure(engine.ReasonExitCode, nil, fmt.Sprintf("cannot start: %v", err))
	}
	if req.Logs != nil {
		_ = req.Logs.Write(0, "stdout", res.Stdout)
		_ = req.Logs.Write(0, "stderr", res.Stderr)
	}

	if stopped := stopResult(res, req.Timeout); stopped != nil {
		return *stopped
	}
	if res.ExitCode == nil || *res.ExitCode != 0 {
		return failure(engine.ReasonExitCode, res.ExitCode, exitMessage(res))
	}

	if req.Envelope {
		return envelopeResult(res, req.OutputSchema)
	}

	out := engine.StageResult{Result: engine.Result{Status: engine.StatusCompleted}, ExitCode: res.ExitCode}
	switch req.ParseJSON {
	case pipeline.ParseJSONNever:
		out.Output = trimNewline(res.Stdout)
	case pipeline.ParseJSONAlways:
		v, err := parseJSON(res.Stdout)
		if err != nil {
			return failure(engine.ReasonInvalidOutput, res.ExitCode, "invalid JSON on stdout: "+err.Error())
		}
		out.Output = v
	default: // auto
		if v, err := parseJSON(res.Stdout); err == nil {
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
	v, err := parseJSON(res.Stdout)
	if err != nil {
		return failure(engine.ReasonInvalidOutput, res.ExitCode, "invalid envelope: "+err.Error())
	}
	env, problems, err := runner.CheckEnvelope(v, outputSchema)
	if err != nil {
		return failure(engine.ReasonInvalidOutput, res.ExitCode, "invalid envelope: "+err.Error())
	}
	if len(problems) > 0 {
		return failure(engine.ReasonInvalidOutput, res.ExitCode, "invalid envelope: "+strings.Join(problems, "; "))
	}
	out := engine.StageResult{
		Result:   engine.Result{Status: env.Status, Message: env.Message, Output: env.Output},
		ExitCode: res.ExitCode,
	}
	if env.Status == engine.StatusError {
		r := engine.ReasonReported
		out.Reason = &r
	}
	return out
}

// stopResult is the result of a subprocess that rail stopped (§5.7, §7.2),
// or nil when it was not stopped. The last step's cause decides the reason;
// stdout is not parsed. The engine words an interrupted stage's message.
func stopResult(res runner.ProcResult, timeout time.Duration) *engine.StageResult {
	if len(res.Stops) == 0 {
		return nil
	}
	out := failure(engine.ReasonInterrupted, res.ExitCode, "interrupted")
	if res.Stops[len(res.Stops)-1].Cause == runner.CauseTimeout {
		out = failure(engine.ReasonTimeout, res.ExitCode, "timed out after "+runner.FormatDuration(timeout))
	}
	for _, st := range res.Stops {
		out.Stops = append(out.Stops, engine.Stop{Step: st.Step, Cause: st.Cause})
	}
	return &out
}

func failure(reason string, exitCode *int, msg string) engine.StageResult {
	return engine.StageResult{Result: engine.Result{Status: engine.StatusError, Message: msg, Reason: &reason}, ExitCode: exitCode}
}

func exitMessage(res runner.ProcResult) string {
	line := runner.FirstLine(res.Stderr)
	if line == "" {
		line = runner.FirstLine(res.Stdout)
	}
	if res.ExitCode == nil {
		return "killed by a signal: " + line
	}
	return fmt.Sprintf("exit code %d: %s", *res.ExitCode, line)
}

// parseJSON parses b as exactly one JSON document.
func parseJSON(b []byte) (any, error) {
	dec := json.NewDecoder(bytes.NewReader(b))
	var v any
	if err := dec.Decode(&v); err != nil {
		if err == io.EOF {
			return nil, errors.New("empty output")
		}
		return nil, err
	}
	if _, err := dec.Token(); err != io.EOF {
		return nil, errors.New("more than one JSON document")
	}
	return v, nil
}

func trimNewline(b []byte) string {
	s := string(b)
	if strings.HasSuffix(s, "\r\n") {
		return strings.TrimSuffix(s, "\r\n")
	}
	return strings.TrimSuffix(s, "\n")
}
