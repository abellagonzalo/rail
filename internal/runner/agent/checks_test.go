package agent_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/abellagonzalo/rail/internal/engine"
	"github.com/abellagonzalo/rail/internal/pipeline"
	"github.com/abellagonzalo/rail/internal/runner"
	"github.com/abellagonzalo/rail/internal/runner/agent"
)

var okSummary = map[string]any{"summary": "x"}

func cliError(session, result string) string {
	return `{"type":"result","subtype":"error_max_turns","is_error":true,"session_id":"` + session + `","result":"` + result + `"}`
}

// --- check 1: timeout and interrupts -------------------------------------

func TestTimeoutStopsTheAttemptWithoutParsingStdout(t *testing.T) {
	p := &fakeProcess{steps: []step{{hang: true}}}
	req := request(claudeProfile(), newLogs())
	req.Timeout = 20 * time.Millisecond
	res := run(t, p, req)

	if reason(res) != engine.ReasonTimeout || !strings.Contains(res.Message, "timed out after 20ms") {
		t.Fatalf("got %+v", res.Result)
	}
	if session(res) != "<nil>" || res.Output != nil {
		t.Errorf("session %s, output %v: stdout must not be parsed", session(res), res.Output)
	}
	if len(res.Stops) != 1 || res.Stops[0].Cause != runner.CauseTimeout {
		t.Errorf("stops = %+v", res.Stops)
	}
	if attempts(res) != "timeout/fresh" {
		t.Errorf("attempts = %q", attempts(res))
	}
}

func TestTheTimeoutCoversEveryAttemptTogether(t *testing.T) {
	p := &fakeProcess{steps: []step{exited(0, "not json", ""), {hang: true}}}
	req := request(claudeProfile(), newLogs())
	req.Timeout = 20 * time.Millisecond
	if res := run(t, p, req); reason(res) != engine.ReasonTimeout {
		t.Fatalf("got %+v", res.Result)
	}
	if len(p.calls) != 2 {
		t.Fatalf("calls = %d", len(p.calls))
	}
	if p.calls[0].deadline.IsZero() || !p.calls[0].deadline.Equal(p.calls[1].deadline) {
		t.Errorf("deadlines %v and %v: want one deadline for both attempts", p.calls[0].deadline, p.calls[1].deadline)
	}
}

func TestTimeoutBetweenAttemptsStartsNoFurtherAttempt(t *testing.T) {
	p := &fakeProcess{steps: []step{
		{result: exited(0, "not json", "").result, during: func() { time.Sleep(40 * time.Millisecond) }},
		exited(0, reply("s", envelope("completed", "", okSummary)), ""),
	}}
	req := request(claudeProfile(), newLogs())
	req.Timeout = 20 * time.Millisecond
	res := run(t, p, req)

	if reason(res) != engine.ReasonTimeout || res.Message != "timed out after 20ms" || len(p.calls) != 1 {
		t.Fatalf("got %+v after %d calls", res.Result, len(p.calls))
	}
	if session(res) != "<nil>" {
		t.Errorf("session = %s", session(res))
	}
}

func TestInterruptStopsTheRunningAttempt(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	p := &fakeProcess{steps: []step{{hang: true, during: cancel}}}
	res := agent.New(p).Run(ctx, request(claudeProfile(), newLogs()))

	if reason(res) != engine.ReasonInterrupted || session(res) != "<nil>" || res.Output != nil {
		t.Fatalf("got %+v", res.Result)
	}
	if len(res.Stops) != 1 || res.Stops[0].Cause != runner.CauseInterrupt {
		t.Errorf("stops = %+v", res.Stops)
	}
}

func TestInterruptBetweenAttemptsStartsNoFurtherAttempt(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	p := &fakeProcess{steps: []step{
		{result: exited(0, reply("s-1", "not an envelope"), "").result, during: cancel},
		exited(0, reply("s-1", envelope("completed", "", okSummary)), ""),
	}}
	res := agent.New(p).Run(ctx, request(claudeProfile(), newLogs()))

	if reason(res) != engine.ReasonInterrupted || len(p.calls) != 1 || len(res.Stops) != 0 {
		t.Fatalf("got %+v, %d calls, stops %v", res.Result, len(p.calls), res.Stops)
	}
	if session(res) != "<nil>" {
		t.Errorf("session = %s", session(res))
	}
}

// --- check 2: fatal patterns ---------------------------------------------

func TestFatalPatternOnStderrWinsEvenOverAValidReply(t *testing.T) {
	p := &fakeProcess{steps: []step{exited(0, reply("s-1", envelope("completed", "", okSummary)), "Claude AI usage limit reached|1765555200")}}
	res := run(t, p, request(claudeProfile(), newLogs()))

	if reason(res) != engine.ReasonFatalPattern || res.Message != `fatal pattern "usage limit reached" matched` {
		t.Fatalf("got %+v", res.Result)
	}
	if len(p.calls) != 1 || attempts(res) != "fatal_pattern/fresh" {
		t.Errorf("calls %d, attempts %q: no repair retry", len(p.calls), attempts(res))
	}
}

func TestFatalPatternOnStdoutCountsOnlyWhenTheRunFailed(t *testing.T) {
	text := "usage limit reached"
	cases := []struct {
		name   string
		step   step
		reason string
	}{
		{"exit 0, valid reply", exited(0, reply("s", envelope("completed", text, okSummary)), ""), "<nil>"},
		{"non-zero exit", exited(1, reply("s", envelope("completed", text, okSummary)), ""), engine.ReasonFatalPattern},
		{"error_if true", exited(0, cliError("s", text), ""), engine.ReasonFatalPattern},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			res := run(t, &fakeProcess{steps: []step{c.step}}, request(claudeProfile(), newLogs()))
			if reason(res) != c.reason {
				t.Fatalf("reason = %s, want %s (%+v)", reason(res), c.reason, res.Result)
			}
		})
	}
}

// --- checks 3–4: error_if ------------------------------------------------

func TestErrorIfIsACLIErrorWithTheSelectedMessage(t *testing.T) {
	p := &fakeProcess{steps: []step{exited(1, cliError("s-9", "Reached max turns"), "some stderr")}}
	res := run(t, p, request(claudeProfile(), newLogs()))

	if reason(res) != engine.ReasonCLIError || res.Message != "Reached max turns" || res.Output != nil {
		t.Fatalf("got %+v", res.Result)
	}
	if session(res) != "s-9" {
		t.Errorf("session = %s: recorded on every status", session(res))
	}
	if len(p.calls) != 1 || res.ExitCode == nil || *res.ExitCode != 1 {
		t.Errorf("calls %d, exit %v", len(p.calls), res.ExitCode)
	}
}

func TestCLIErrorMessageFallsBackToStderrAndRendersNonStringsAsJSON(t *testing.T) {
	cases := []struct {
		path, stdout, want string
	}{
		{"", `{"is_error":true,"subtype":"x","result":"r"}`, "first line"},
		{".missing.deep[0]", `{"is_error":true,"subtype":"x","missing":"str"}`, "first line"},
		{".result", `{"is_error":true,"subtype":"x","result":null}`, "null"},
		{".detail", `{"is_error":true,"subtype":"x","detail":{"code":7}}`, `{"code":7}`},
	}
	for _, c := range cases {
		prof := claudeProfile()
		prof.ErrorMessagePath = c.path
		res := run(t, &fakeProcess{steps: []step{exited(0, c.stdout, "first line\nsecond")}}, request(prof, newLogs()))
		if reason(res) != engine.ReasonCLIError || res.Message != c.want {
			t.Errorf("%q: got %s %q, want %q", c.path, reason(res), res.Message, c.want)
		}
	}
}

func TestErrorIfIsSkippedWhenStdoutDoesNotParse(t *testing.T) {
	prof := claudeProfile()
	prof.ErrorIf = "true"
	res := run(t, &fakeProcess{steps: []step{exited(2, "boom", "it broke\nmore")}}, request(prof, newLogs()))

	if reason(res) != engine.ReasonExitCode || res.Message != "exit code 2: it broke" {
		t.Fatalf("got %+v", res.Result)
	}
}

// --- check 5: exit code --------------------------------------------------

func TestNonZeroExitIsNotRepairedEvenWithAValidReply(t *testing.T) {
	p := &fakeProcess{steps: []step{exited(3, reply("s-1", envelope("completed", "", okSummary)), "")}}
	res := run(t, p, request(claudeProfile(), newLogs()))

	if reason(res) != engine.ReasonExitCode || res.Output != nil || len(p.calls) != 1 {
		t.Fatalf("got %+v after %d calls", res.Result, len(p.calls))
	}
	if session(res) != "s-1" {
		t.Errorf("session = %s", session(res))
	}
}

// --- check 6: invalid output ---------------------------------------------

func TestInvalidOutputCases(t *testing.T) {
	cases := map[string]string{
		"stdout is not JSON":             "Sure! Here is what I did",
		"extract_path yields null":       reply("s", nil),
		"extract_path fails":             `{"is_error":false,"subtype":"success","structured_output":[1,2]}`,
		"payload fails the schema":       reply("s", envelope("completed", "", map[string]any{})),
		"a string payload is not JSON'd": reply("s", `{"status":"completed","message":"","output":{"summary":"x"}}`),
	}
	for name, stdout := range cases {
		t.Run(name, func(t *testing.T) {
			prof := claudeProfile()
			prof.MaxRepairRetries = 0
			if name == "extract_path fails" {
				prof.ExtractPath = ".structured_output[]" // two results
			}
			res := run(t, &fakeProcess{steps: []step{exited(0, stdout, "")}}, request(prof, newLogs()))
			if reason(res) != engine.ReasonInvalidOutput || res.Output != nil {
				t.Fatalf("got %+v", res.Result)
			}
			if !strings.HasPrefix(res.Message, "invalid output after 1 attempts: ") {
				t.Errorf("message = %q", res.Message)
			}
		})
	}
}

// --- check 7: the envelope's status --------------------------------------

func TestEnvelopeStatusBecomesTheStageStatus(t *testing.T) {
	cases := []struct {
		status, reason string
	}{
		{engine.StatusNeedsHuman, "<nil>"},
		{engine.StatusError, engine.ReasonReported},
	}
	for _, c := range cases {
		out := map[string]any{"summary": "partial"}
		p := &fakeProcess{steps: []step{exited(0, reply("s-2", envelope(c.status, "Which policy?", out)), "")}}
		res := run(t, p, request(claudeProfile(), newLogs()))
		if res.Status != c.status || reason(res) != c.reason || res.Message != "Which policy?" {
			t.Errorf("%s: got %+v", c.status, res.Result)
		}
		if toJSON(t, res.Output) != `{"summary":"partial"}` || session(res) != "s-2" {
			t.Errorf("%s: output %v, session %s", c.status, res.Output, session(res))
		}
	}
}

// output_schema applies to completed envelopes only (§6.2): a needs-human
// or error reply need not fill its required properties, and is not repaired.
func TestNonCompletedEnvelopeSkipsTheOutputSchema(t *testing.T) {
	for _, status := range []string{engine.StatusNeedsHuman, engine.StatusError} {
		p := &fakeProcess{steps: []step{exited(0, reply("s-2", envelope(status, "Which policy?", map[string]any{})), "")}}
		res := run(t, p, request(claudeProfile(), newLogs()))
		if res.Status != status || res.Attempts == nil || *res.Attempts != 1 || toJSON(t, res.Output) != `{}` {
			t.Errorf("%s: got %+v, attempts %v", status, res.Result, res.Attempts)
		}
	}
}

func TestWithoutExtractPathTheWholeStdoutIsTheEnvelope(t *testing.T) {
	prof := claudeProfile()
	prof.ExtractPath, prof.SessionIDPath, prof.ErrorIf = "", "", ""
	stdout := toJSON(t, envelope("completed", "ok", okSummary))
	res := run(t, &fakeProcess{steps: []step{exited(0, stdout, "")}}, request(prof, newLogs()))
	if res.Status != engine.StatusCompleted || session(res) != "<nil>" {
		t.Fatalf("got %+v", res.Result)
	}
}

// --- session ids ---------------------------------------------------------

func TestTheLatestStringSessionIDWinsAndOthersAreIgnored(t *testing.T) {
	p := &fakeProcess{steps: []step{
		exited(0, reply("s-1", "bad"), ""),
		exited(0, `{"subtype":"success","is_error":false,"session_id": 42, "structured_output": {"status":"completed","message":"","output":{"summary":"x"}}}`, ""),
	}}
	res := run(t, p, request(claudeProfile(), newLogs()))
	if res.Status != engine.StatusCompleted || session(res) != "s-1" {
		t.Fatalf("got %+v, session %s", res.Result, session(res))
	}
}

// --- repair retries ------------------------------------------------------

func TestResumeRepairResumesTheCapturedSession(t *testing.T) {
	p := &fakeProcess{steps: []step{
		exited(0, reply("s-1", nil), ""),
		exited(0, reply("s-1", envelope("completed", "fixed", okSummary)), ""),
	}}
	logs := newLogs()
	res := run(t, p, request(claudeProfile(), logs))

	if res.Status != engine.StatusCompleted || res.Message != "fixed" {
		t.Fatalf("got %+v", res.Result)
	}
	if *res.Attempts != 2 || attempts(res) != "invalid_output/fresh ok/resumed" {
		t.Errorf("attempts %d, log %q", *res.Attempts, attempts(res))
	}
	args := p.calls[1].cmd.Args
	if args[len(args)-1] != "--resume=s-1" {
		t.Errorf("repair args = %q", args)
	}
	prompt := string(p.calls[1].cmd.Stdin)
	if !strings.HasPrefix(prompt, "The previous reply to this task was invalid.\n") {
		t.Errorf("resume repair prompt = %q", prompt)
	}
	if logs.files["1.prompt"] != prompt || logs.files["1.stdout"] == "" {
		t.Errorf("attempt 1 logs = %v", logs.files)
	}
}

func TestFreshRepairWithoutASessionOrResumeCmd(t *testing.T) {
	noSession := claudeProfile()
	noSession.SessionIDPath = ""
	noResume := claudeProfile()
	noResume.ResumeCmd = nil
	for name, prof := range map[string]*pipeline.AgentProfile{"no session": noSession, "no resume_cmd": noResume} {
		t.Run(name, func(t *testing.T) {
			p := &fakeProcess{steps: []step{
				exited(0, reply("s-1", nil), ""),
				exited(0, reply("s-1", envelope("completed", "", okSummary)), ""),
			}}
			res := run(t, p, request(prof, newLogs()))
			if res.Status != engine.StatusCompleted || attempts(res) != "invalid_output/fresh ok/fresh" {
				t.Fatalf("got %+v, attempts %q", res.Result, attempts(res))
			}
			if p.calls[1].cmd.Args[0] != "claude" || strings.Contains(strings.Join(p.calls[1].cmd.Args, " "), "--resume") {
				t.Errorf("args = %q", p.calls[1].cmd.Args)
			}
			prompt := string(p.calls[1].cmd.Stdin)
			if !strings.HasPrefix(prompt, "Implement issue #11\n\n---\nThe previous reply") {
				t.Errorf("fresh repair prompt = %q", prompt)
			}
		})
	}
}

func TestRepairExhausted(t *testing.T) {
	p := &fakeProcess{steps: []step{
		exited(0, "Sure! Here is what I did", ""),
		exited(0, reply("s-1", envelope("completed", "", map[string]any{})), ""),
		exited(0, reply("s-1", envelope("completed", "", okSummary)), ""),
	}}
	res := run(t, p, request(claudeProfile(), newLogs()))

	if reason(res) != engine.ReasonInvalidOutput || res.Output != nil || len(p.calls) != 2 {
		t.Fatalf("got %+v after %d calls", res.Result, len(p.calls))
	}
	if res.Message != "invalid output after 2 attempts: /output: missing property 'summary'" {
		t.Errorf("message = %q", res.Message)
	}
	if session(res) != "s-1" || attempts(res) != "invalid_output/fresh invalid_output/fresh" {
		t.Errorf("session %s, attempts %q", session(res), attempts(res))
	}
}

func TestZeroRepairRetriesDisablesRepair(t *testing.T) {
	prof := claudeProfile()
	prof.MaxRepairRetries = 0
	p := &fakeProcess{steps: []step{exited(0, "nope", ""), exited(0, reply("s", envelope("completed", "", okSummary)), "")}}
	res := run(t, p, request(prof, newLogs()))
	if reason(res) != engine.ReasonInvalidOutput || len(p.calls) != 1 {
		t.Fatalf("got %+v after %d calls", res.Result, len(p.calls))
	}
}

// --- resume_session and prompt_via ---------------------------------------

func TestResumeSessionSelectsResumeCmd(t *testing.T) {
	p := &fakeProcess{steps: []step{exited(0, reply("s-7", envelope("completed", "", okSummary)), "")}}
	req := request(claudeProfile(), newLogs())
	req.ResumeSession = "s-7"
	res := run(t, p, req)
	args := p.calls[0].cmd.Args
	if args[len(args)-1] != "--resume=s-7" || attempts(res) != "ok/resumed" {
		t.Fatalf("args %q, attempts %q", args, attempts(res))
	}
}

func TestPromptViaArgSubstitutesOncePerArgument(t *testing.T) {
	prof := claudeProfile()
	prof.PromptVia = pipeline.PromptViaArg
	prof.Cmd = []string{"agent", "--prompt={{prompt}}", "{{unknown}}"}
	p := &fakeProcess{steps: []step{exited(0, reply("s", envelope("completed", "", okSummary)), "")}}
	req := request(prof, newLogs())
	req.Prompt = "use {{schema}} literally"
	run(t, p, req)

	c := p.calls[0].cmd
	if toJSON(t, c.Args) != `["agent","--prompt=use {{schema}} literally","{{unknown}}"]` || len(c.Stdin) != 0 {
		t.Fatalf("args %q stdin %q", c.Args, c.Stdin)
	}
}

// --- start-up failures (§5.1: exit_code also covers "could not be started or prepared")

type failingSchemaLogs struct{ *memLogs }

func (failingSchemaLogs) WriteSchema([]byte) (string, error) {
	return "", errors.New("disk full")
}

func TestUnwritableSchemaFileIsExitCodeAndStartsNothing(t *testing.T) {
	p := &fakeProcess{}
	res := run(t, p, request(claudeProfile(), failingSchemaLogs{newLogs()}))

	if res.Status != engine.StatusError || reason(res) != engine.ReasonExitCode ||
		res.Message != "cannot write the schema file: disk full" || res.Output != nil {
		t.Fatalf("got %+v", res.Result)
	}
	if len(p.calls) != 0 {
		t.Errorf("calls = %d, want none", len(p.calls))
	}
}
