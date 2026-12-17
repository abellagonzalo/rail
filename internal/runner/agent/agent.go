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
	"github.com/abellagonzalo/rail/internal/jsonx"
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

// compiledProfile is an agent profile with its selectors and patterns
// compiled.
type compiledProfile struct {
	*pipeline.AgentProfile
	extract, session, errorIf, errorMessage *selector.Selector
	exhausted, fatal                        []*regexp.Regexp
}

func compile(p *pipeline.AgentProfile) (*compiledProfile, error) {
	out := &compiledProfile{AgentProfile: p}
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
	for _, list := range []struct {
		kind string
		src  []pipeline.Field
		dst  *[]*regexp.Regexp
	}{
		{"exhausted pattern", p.ExhaustedPatterns, &out.exhausted},
		{"fatal pattern", p.FatalPatterns, &out.fatal},
	} {
		for _, f := range list.src {
			re, err := regexp.Compile(f.Value)
			if err != nil {
				return nil, fmt.Errorf("%s %q: %v", list.kind, f.Value, err)
			}
			*list.dst = append(*list.dst, re)
		}
	}
	return out, nil
}

// invocation is what the next attempt runs: resume_cmd resuming the session
// whose ID is sessionID when that is set, cmd otherwise.
type invocation struct {
	sessionID string
	prompt    string
}

// verdict is how the checks of §6.3 decided one attempt.
type verdict struct {
	reason  string // "" when the attempt produced a valid envelope
	message string
	env     runner.Envelope
	// invalid_output only: the repair block's inputs.
	errText, invalidText string
}

// Selectors run with context.Background(), not the stage context, on
// purpose: each is bounded by the selector deadline, and an interrupt or
// timeout during evaluation must not fail the selector and end the stage
// with the wrong reason. Interrupts are caught at the next attempt boundary.

// Run implements engine.StageRunner for agent stages.
func (r *Runner) Run(ctx context.Context, req engine.Request) engine.StageResult {
	prof, err := compile(req.Agent.Profile)
	if err != nil {
		// Unreachable: validation (§9) compiles every selector and fatal
		// pattern before run_started. Kept as a defensive fallback only.
		return runner.Failure(engine.ReasonCLIError, "invalid agent profile "+req.Agent.Profile.Name+": "+err.Error())
	}
	// The CLI gets the base envelope schema, since agent CLIs reject the
	// merged schema's root anyOf; the injected and repair blocks show the
	// merged schema, and rail checks replies against it (§6.2, ADR 0004).
	base := runner.BaseSchema()
	cliSchema, promptSchema := compactJSON(base), prettyJSON(runner.MergedSchema(req.OutputSchema))
	schemaFile := ""
	if req.Files != nil {
		if schemaFile, err = req.Files.WriteSchema([]byte(prettyJSON(base) + "\n")); err != nil {
			return runner.Failure(engine.ReasonExitCode, "cannot write the schema file: "+err.Error())
		}
	}

	// The stage timeout covers every attempt together (§6.4).
	ctx, cancel := context.WithTimeout(ctx, req.Timeout)
	defer cancel()

	prompt := req.Agent.Prompt
	if prof.InjectSchema {
		prompt = joinBlocks(prompt, InjectedBlock(promptSchema))
	}
	inv := invocation{sessionID: req.Agent.ResumeSession, prompt: prompt}
	var (
		out       engine.StageResult
		sessionID *string
	)
	for n := 0; ; n++ {
		if n > 0 && ctx.Err() != nil { // between attempts (§5.7)
			return stoppedBetween(out, ctx.Err(), req.Timeout)
		}
		resumed := inv.sessionID != ""
		o := r.attempt(ctx, prof, req, inv, cliSchema, schemaFile, n)
		if o.End != nil { // not started, or check 1: stdout is not parsed
			out.Result, out.Stops, out.ExitCode = o.End.Result, o.End.Stops, o.End.ExitCode
			return withAttempt(out, *o.End.Reason, resumed)
		}
		res := o.Res
		out.ExitCode = res.ExitCode

		parsed, parseErr := jsonx.ParseOne(res.Stdout)
		parseErr = runner.StdoutJSONError(parseErr)
		if parseErr == nil && prof.session != nil {
			// Background, not ctx: see the selector note above Run.
			if s, err := prof.session.Run(context.Background(), parsed); err == nil {
				if str, ok := s.(string); ok {
					sessionID = &str
				}
			}
		}
		v := check(prof, res, parsed, parseErr, req.OutputSchema)
		if v.reason == "" {
			out.Result = runner.EnvelopeResult(v.env).Result
			out.SessionID = sessionID
			return withAttempt(out, "", resumed)
		}
		out = withAttempt(out, v.reason, resumed)
		if v.reason != engine.ReasonInvalidOutput || n == prof.MaxRepairRetries {
			if v.reason == engine.ReasonInvalidOutput {
				v.message = fmt.Sprintf("invalid output after %d attempts: %s", n+1, runner.FirstLine([]byte(v.errText)))
			}
			out.Result = runner.ErrorResult(v.reason, v.message)
			out.SessionID = sessionID
			return out
		}
		inv = repair(prof, prompt, promptSchema, sessionID, v)
	}
}

// attempt runs attempt n of inv. The prompt log is written only when the
// subprocess started, next to the stdout and stderr logs Attempt writes.
func (r *Runner) attempt(ctx context.Context, prof *compiledProfile, req engine.Request, inv invocation, schema, schemaFile string, n int) runner.Outcome {
	args := prof.Cmd
	if inv.sessionID != "" {
		args = prof.ResumeCmd
	}
	values := map[string]string{"schema": schema, "schema_file": schemaFile, "session_id": inv.sessionID}
	var stdin []byte
	if prof.PromptVia == pipeline.PromptViaStdin {
		stdin = []byte(inv.prompt)
	} else {
		values["prompt"] = inv.prompt
	}
	o := runner.Attempt(ctx, r.proc, runner.Command{
		Args: substitute(args, values), Cwd: req.Cwd, Env: req.Env, Stdin: stdin, Force: req.Force,
	}, req.Files, n, req.Timeout)
	if req.Files != nil && o.Started() {
		_ = req.Files.WriteLog(n, "prompt", []byte(inv.prompt))
	}
	return o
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
func check(prof *compiledProfile, res runner.ProcResult, parsed any, parseErr error, outputSchema map[string]any) verdict {
	// Background, not ctx: see the selector note above Run.
	errorIf := parseErr == nil && prof.errorIf != nil && prof.errorIf.Truth(context.Background(), parsed)
	exitFailed := res.ExitCode == nil || *res.ExitCode != 0

	// 2. Exhausted, then fatal patterns: stderr always, stdout only when the
	// run failed. An exhausted pattern keeps the CLI's own words, which say
	// when the usage resets.
	for _, re := range prof.exhausted {
		switch {
		case re.Match(res.Stderr):
			return verdict{reason: engine.ReasonUsageExhausted, message: matchedLine(re, res.Stderr)}
		case (exitFailed || errorIf) && re.Match(res.Stdout):
			msg := matchedLine(re, res.Stdout)
			if parseErr == nil && prof.errorMessage != nil {
				msg = cliErrorMessage(prof, parsed, res.Stderr)
			}
			return verdict{reason: engine.ReasonUsageExhausted, message: msg}
		}
	}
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
		// Background, not ctx: see the selector note above Run.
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

// matchedLine is the line of b holding re's first match, trimmed of spaces.
func matchedLine(re *regexp.Regexp, b []byte) string {
	loc := re.FindIndex(b)
	start := bytes.LastIndexByte(b[:loc[0]], '\n') + 1
	end := len(b)
	if i := bytes.IndexByte(b[loc[0]:], '\n'); i >= 0 {
		end = loc[0] + i
	}
	return strings.TrimSpace(string(b[start:end]))
}

// cliErrorMessage is error_message_path's result, or the first line of
// stderr when that is unset or fails (§6.3).
func cliErrorMessage(prof *compiledProfile, parsed any, stderr []byte) string {
	if prof.errorMessage != nil {
		// Background, not ctx: see the selector note above Run.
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
// run cmd afresh with the original prompt (which already carries the
// injected block when injection is on). With injection on, only a resumed
// session gets the schema lines after the repair block; a fresh prompt
// already has them in its injected block.
func repair(prof *compiledProfile, prompt, pretty string, sessionID *string, v verdict) invocation {
	block := RepairBlock(v.errText, v.invalidText)
	if sessionID != nil && prof.ResumeCmd != nil {
		resumePrompt := strings.TrimPrefix(block, blockRule)
		if prof.InjectSchema {
			resumePrompt += schemaLinesOf(pretty)
		}
		return invocation{sessionID: *sessionID, prompt: resumePrompt}
	}
	return invocation{prompt: joinBlocks(prompt, block)}
}

// stoppedBetween ends a stage whose timeout elapsed, or that was
// interrupted, between two attempts: no further attempt starts.
func stoppedBetween(out engine.StageResult, ctxErr error, timeout time.Duration) engine.StageResult {
	cause := runner.CauseInterrupt
	if ctxErr == context.DeadlineExceeded {
		cause = runner.CauseTimeout
	}
	out.Result = runner.ErrorResult(runner.StopReason(cause, timeout))
	return out
}

// withAttempt appends the next attempt to the log; reason "" is a
// successful attempt.
func withAttempt(out engine.StageResult, reason string, resumed bool) engine.StageResult {
	a := engine.Attempt{Resumed: resumed}
	if reason != "" {
		a.FailureReason = &reason
	}
	out.AttemptLog = append(out.AttemptLog, a)
	return out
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
