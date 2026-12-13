// Package agent is the AgentRunner (spec §6): it runs an agent profile's
// command, checks each attempt (§6.3) and retries invalid output (§6.4).
package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/abellagonzalo/rail/internal/engine"
	"github.com/abellagonzalo/rail/internal/pipeline"
	"github.com/abellagonzalo/rail/internal/runner"
	"github.com/abellagonzalo/rail/internal/selector"
)

// Runner runs agent stages.
type Runner struct {
	proc runner.Process
}

// New returns a Runner that starts subprocesses through proc.
func New(proc runner.Process) *Runner { return &Runner{proc: proc} }

// profile is an agent profile with its selectors and patterns compiled.
type profile struct {
	*pipeline.AgentProfile
	extract, session, errorIf, errorMessage *selector.Selector
	fatal                                   []*regexp.Regexp
}

func compile(p *pipeline.AgentProfile) (*profile, error) {
	out := &profile{AgentProfile: p}
	for _, sel := range []struct {
		src string
		dst **selector.Selector
	}{
		{p.ExtractPath, &out.extract},
		{p.SessionIDPath, &out.session},
		{p.ErrorIf, &out.errorIf},
		{p.ErrorMessagePath, &out.errorMessage},
	} {
		if sel.src == "" {
			continue
		}
		s, err := selector.Compile(sel.src)
		if err != nil {
			return nil, fmt.Errorf("selector %q: %v", sel.src, err)
		}
		*sel.dst = s
	}
	for _, pat := range p.FatalPatterns {
		re, err := regexp.Compile(pat)
		if err != nil {
			return nil, fmt.Errorf("fatal pattern %q: %v", pat, err)
		}
		out.fatal = append(out.fatal, re)
	}
	return out, nil
}

// attempt is what one attempt runs: resume_cmd with Resume when it is set,
// cmd otherwise.
type attempt struct {
	resume string
	prompt string
}

// verdict is how the checks of §6.3 decided one attempt.
type verdict struct {
	reason  string // "" when the attempt produced a valid envelope
	message string
	env     runner.Envelope
	// invalid_output only: the repair block's inputs.
	errText, invalidText string
}

// Run implements engine.StageRunner for agent stages.
func (r *Runner) Run(ctx context.Context, req engine.Request) engine.StageResult {
	prof, err := compile(req.Agent)
	if err != nil {
		// Unreachable: validation (§9) compiles every selector and fatal
		// pattern before run_started. Kept as a defensive fallback only.
		return failure(engine.ReasonCLIError, "invalid agent profile "+req.Agent.Name+": "+err.Error())
	}
	merged := runner.MergedSchema(req.OutputSchema)
	compact, pretty := compactJSON(merged), prettyJSON(merged)
	schemaFile := ""
	if req.Logs != nil {
		if schemaFile, err = req.Logs.WriteSchema([]byte(pretty + "\n")); err != nil {
			return failure(engine.ReasonExitCode, "cannot write the schema file: "+err.Error())
		}
	}

	// The stage timeout covers every attempt together (§6.4).
	ctx, cancel := context.WithTimeout(ctx, req.Timeout)
	defer cancel()

	prompt := req.Prompt
	if prof.InjectSchema {
		prompt = joinBlocks(prompt, InjectedBlock(pretty))
	}
	next := attempt{resume: req.ResumeSession, prompt: prompt}
	var (
		out       engine.StageResult
		sessionID *string
	)
	for n := 0; ; n++ {
		if n > 0 && ctx.Err() != nil { // between attempts (§5.7)
			return stoppedBetween(out, ctx.Err(), req.Timeout)
		}
		resumed := next.resume != ""
		res, err := r.spawn(ctx, prof, req, next, compact, schemaFile)
		if err != nil {
			out.Result = errResult(engine.ReasonExitCode, "cannot start: "+err.Error())
			return withAttempt(out, n, engine.ReasonExitCode, resumed)
		}
		if req.Logs != nil {
			_ = req.Logs.Write(n, "prompt", []byte(next.prompt))
			_ = req.Logs.Write(n, "stdout", res.Stdout)
			_ = req.Logs.Write(n, "stderr", res.Stderr)
		}
		out.ExitCode = res.ExitCode

		if len(res.Stops) > 0 { // check 1; stdout is not parsed
			return stopped(out, n, resumed, res, req)
		}
		parsed, parseErr := runner.ParseJSON(res.Stdout)
		if parseErr == nil && prof.session != nil {
			if s, err := prof.session.Run(context.Background(), parsed); err == nil {
				if str, ok := s.(string); ok {
					sessionID = &str
				}
			}
		}
		v := check(prof, res, parsed, parseErr, req.OutputSchema)
		if v.reason == "" {
			out.Result = engine.Result{Status: v.env.Status, Message: v.env.Message, Output: v.env.Output, SessionID: sessionID}
			if v.env.Status == engine.StatusError {
				reported := engine.ReasonReported
				out.Reason = &reported
			}
			return withAttempt(out, n, "", resumed)
		}
		out = withAttempt(out, n, v.reason, resumed)
		if v.reason != engine.ReasonInvalidOutput || n == prof.MaxRepairRetries {
			if v.reason == engine.ReasonInvalidOutput {
				v.message = fmt.Sprintf("invalid output after %d attempts: %s", n+1, runner.FirstLine([]byte(v.errText)))
			}
			out.Result = errResult(v.reason, v.message)
			out.SessionID = sessionID
			return out
		}
		next = repair(prof, prompt, pretty, sessionID, v)
	}
}

func (r *Runner) spawn(ctx context.Context, prof *profile, req engine.Request, a attempt, schema, schemaFile string) (runner.ProcResult, error) {
	args := prof.Cmd
	if a.resume != "" {
		args = prof.ResumeCmd
	}
	values := map[string]string{"schema": schema, "schema_file": schemaFile, "session_id": a.resume}
	var stdin []byte
	if prof.PromptVia == pipeline.PromptViaStdin {
		stdin = []byte(a.prompt)
	} else {
		values["prompt"] = a.prompt
	}
	return r.proc.Spawn(ctx, runner.Command{
		Args: substitute(args, values), Cwd: req.Cwd, Env: req.Env, Stdin: stdin, Force: req.Force,
	})
}

var placeholder = regexp.MustCompile(`\{\{(prompt|schema|schema_file|session_id)\}\}`)

// substitute replaces placeholders in one pass: substituted values are
// never rescanned (§6.1).
func substitute(args []string, values map[string]string) []string {
	out := make([]string, len(args))
	for i, a := range args {
		out[i] = placeholder.ReplaceAllStringFunc(a, func(m string) string {
			if v, ok := values[m[2:len(m)-2]]; ok {
				return v
			}
			return m
		})
	}
	return out
}

// check applies checks 2–7 of §6.3 to an attempt that was not stopped.
func check(prof *profile, res runner.ProcResult, parsed any, parseErr error, outputSchema map[string]any) verdict {
	errorIf := parseErr == nil && prof.errorIf != nil && prof.errorIf.Truth(context.Background(), parsed)
	exitFailed := res.ExitCode == nil || *res.ExitCode != 0

	// 2. Fatal patterns: stderr always, stdout only when the run failed.
	for _, re := range prof.fatal {
		if re.Match(res.Stderr) || ((exitFailed || errorIf) && re.Match(res.Stdout)) {
			return verdict{reason: engine.ReasonFatalPattern, message: fmt.Sprintf("fatal pattern %q matched", re.String())}
		}
	}
	// 3–4. error_if over the parsed stdout.
	if errorIf {
		return verdict{reason: engine.ReasonCLIError, message: cliErrorMessage(prof, parsed, res.Stderr)}
	}
	// 5. Non-zero exit.
	if exitFailed {
		return verdict{reason: engine.ReasonExitCode, message: runner.ExitMessage(res)}
	}
	// 6. The payload must be an envelope that passes the merged schema.
	invalid := func(errText, invalidText string) verdict {
		return verdict{reason: engine.ReasonInvalidOutput, errText: errText, invalidText: invalidText}
	}
	if parseErr != nil {
		return invalid(parseErr.Error(), string(res.Stdout))
	}
	payload := parsed
	if prof.extract != nil {
		p, err := prof.extract.Run(context.Background(), parsed)
		if err != nil {
			return invalid(err.Error(), string(res.Stdout))
		}
		if p == nil {
			return invalid(prof.extract.String()+": null result", string(res.Stdout))
		}
		payload = p
	}
	env, problems, err := runner.CheckEnvelope(payload, outputSchema)
	if err != nil {
		problems = []string{err.Error()}
	}
	if len(problems) > 0 {
		if len(problems) > 10 {
			problems = problems[:10]
		}
		return invalid(strings.Join(problems, "\n"), compactJSON(payload))
	}
	// 7. A valid envelope.
	return verdict{env: env}
}

// cliErrorMessage is error_message_path's result, or the first line of
// stderr when that is unset or fails (§6.3).
func cliErrorMessage(prof *profile, parsed any, stderr []byte) string {
	if prof.errorMessage != nil {
		if v, err := prof.errorMessage.Run(context.Background(), parsed); err == nil {
			if s, ok := v.(string); ok {
				return s
			}
			return compactJSON(v)
		}
	}
	return runner.FirstLine(stderr)
}

// repair is the next attempt after an invalid_output one (§6.4): resume the
// latest session when there is one and the profile can resume, otherwise
// run cmd afresh with the original prompt.
func repair(prof *profile, prompt, pretty string, sessionID *string, v verdict) attempt {
	block := RepairBlock(v.errText, v.invalidText)
	schemaLines := ""
	if prof.InjectSchema {
		schemaLines = schemaLinesOf(pretty)
	}
	if sessionID != nil && prof.ResumeCmd != nil {
		return attempt{resume: *sessionID, prompt: strings.TrimPrefix(block, blockRule) + schemaLines}
	}
	return attempt{prompt: joinBlocks(prompt, block) + schemaLines}
}

// stopped is the result of an attempt that rail stopped (check 1, §5.7).
// The engine words an interrupted stage's message.
func stopped(out engine.StageResult, n int, resumed bool, res runner.ProcResult, req engine.Request) engine.StageResult {
	reason, msg := engine.ReasonInterrupted, "interrupted"
	if res.Stops[len(res.Stops)-1].Cause == runner.CauseTimeout {
		reason, msg = engine.ReasonTimeout, "timed out after "+runner.FormatDuration(req.Timeout)
	}
	out = withAttempt(out, n, reason, resumed)
	out.Result = errResult(reason, msg)
	for _, st := range res.Stops {
		out.Stops = append(out.Stops, engine.Stop{Step: st.Step, Cause: st.Cause})
	}
	return out
}

// stoppedBetween ends a stage whose timeout elapsed, or that was
// interrupted, between two attempts: no further attempt starts.
func stoppedBetween(out engine.StageResult, ctxErr error, timeout time.Duration) engine.StageResult {
	if ctxErr == context.DeadlineExceeded {
		out.Result = errResult(engine.ReasonTimeout, "timed out after "+runner.FormatDuration(timeout))
	} else {
		out.Result = errResult(engine.ReasonInterrupted, "interrupted")
	}
	return out
}

// withAttempt records attempt n; reason "" is a successful attempt.
func withAttempt(out engine.StageResult, n int, reason string, resumed bool) engine.StageResult {
	a := engine.Attempt{Resumed: resumed}
	if reason != "" {
		a.FailureReason = &reason
	}
	out.AttemptLog = append(out.AttemptLog, a)
	count := n + 1
	out.Attempts = &count
	return out
}

func errResult(reason, msg string) engine.Result {
	return engine.Result{Status: engine.StatusError, Message: msg, Reason: &reason}
}

func failure(reason, msg string) engine.StageResult {
	return engine.StageResult{Result: errResult(reason, msg)}
}

// joinBlocks puts block after text, separated by one blank line.
func joinBlocks(text, block string) string {
	return strings.TrimRight(text, "\n") + "\n\n" + block
}

func compactJSON(v any) string {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return fmt.Sprint(v)
	}
	return strings.TrimSuffix(buf.String(), "\n")
}

func prettyJSON(v any) string {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(v); err != nil {
		return fmt.Sprint(v)
	}
	return strings.TrimSuffix(buf.String(), "\n")
}
