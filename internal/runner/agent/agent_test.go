package agent_test

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/abellagonzalo/rail/internal/engine"
	"github.com/abellagonzalo/rail/internal/pipeline"
	"github.com/abellagonzalo/rail/internal/runner"
	"github.com/abellagonzalo/rail/internal/runner/agent"
)

// --- fakes ---------------------------------------------------------------

// step is one scripted attempt: a result, or a hang until ctx ends (as a
// process stopped with the stop sequence would). during runs inside Spawn.
type step struct {
	result runner.ProcResult
	hang   bool
	during func()
}

type call struct {
	cmd      runner.Command
	deadline time.Time
}

type fakeProcess struct {
	steps []step
	calls []call
}

func (p *fakeProcess) Spawn(ctx context.Context, cmd runner.Command) (runner.ProcResult, error) {
	dl, _ := ctx.Deadline()
	p.calls = append(p.calls, call{cmd: cmd, deadline: dl})
	if len(p.steps) == 0 {
		return runner.ProcResult{}, fmt.Errorf("fakeProcess: no step left for call %d", len(p.calls))
	}
	s := p.steps[0]
	p.steps = p.steps[1:]
	if s.during != nil {
		s.during()
	}
	if s.hang {
		<-ctx.Done()
		cause := runner.CauseInterrupt
		if ctx.Err() == context.DeadlineExceeded {
			cause = runner.CauseTimeout
		}
		return runner.ProcResult{Stdout: []byte(`{"session_id":"late"}`),
			Stops: []runner.Stop{{Step: runner.StepSIGTERM, Cause: cause}}}, nil
	}
	return s.result, nil
}

type memLogs struct {
	files  map[string]string
	schema string
}

func newLogs() *memLogs { return &memLogs{files: map[string]string{}} }

func (l *memLogs) Write(attempt int, stream string, data []byte) error {
	l.files[fmt.Sprintf("%d.%s", attempt, stream)] = string(data)
	return nil
}

func (l *memLogs) WriteSchema(data []byte) (string, error) {
	l.schema = string(data)
	return "/run/schemas/implement.json", nil
}

// --- helpers -------------------------------------------------------------

func exited(code int, stdout, stderr string) step {
	return step{result: runner.ProcResult{Stdout: []byte(stdout), Stderr: []byte(stderr), ExitCode: &code}}
}

// reply is a claude-like result object carrying payload as structured_output.
func reply(session string, payload any) string {
	b, _ := json.Marshal(map[string]any{"type": "result", "subtype": "success", "is_error": false,
		"session_id": session, "result": "", "structured_output": payload})
	return string(b)
}

func envelope(status, message string, output map[string]any) map[string]any {
	return map[string]any{"status": status, "message": message, "output": output}
}

// claudeProfile is Appendix B's profile shape, with the prompt on stdin.
func claudeProfile() *pipeline.AgentProfile {
	return &pipeline.AgentProfile{
		Name:             "claude",
		Cmd:              []string{"claude", "-p", "--json-schema={{schema}}", "--schema-file", "{{schema_file}}"},
		ResumeCmd:        []string{"claude", "-p", "--json-schema={{schema}}", "--resume={{session_id}}"},
		PromptVia:        pipeline.PromptViaStdin,
		ExtractPath:      ".structured_output",
		SessionIDPath:    ".session_id",
		ErrorIf:          `.is_error or .subtype != "success"`,
		ErrorMessagePath: ".result",
		FatalPatterns:    []string{"usage limit reached"},
		MaxRepairRetries: 1,
	}
}

var summarySchema = map[string]any{
	"type":       "object",
	"properties": map[string]any{"summary": map[string]any{"type": "string"}},
	"required":   []any{"summary"},
}

func request(prof *pipeline.AgentProfile, logs engine.Logs) engine.Request {
	return engine.Request{StageID: "implement", Cwd: "/work", Env: []string{"A=1"}, Timeout: time.Minute,
		Agent: prof, Prompt: "Implement issue #11\n", OutputSchema: summarySchema, Logs: logs}
}

func run(t *testing.T, p *fakeProcess, req engine.Request) engine.StageResult {
	t.Helper()
	return agent.New(p).Run(context.Background(), req)
}

func reason(r engine.StageResult) string {
	if r.Reason == nil {
		return "<nil>"
	}
	return *r.Reason
}

func session(r engine.StageResult) string {
	if r.SessionID == nil {
		return "<nil>"
	}
	return *r.SessionID
}

func toJSON(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// attempts renders the attempt log as "<failure reason or ok>/<fresh or resumed>".
func attempts(r engine.StageResult) string {
	var out []string
	for _, a := range r.AttemptLog {
		s := "ok"
		if a.FailureReason != nil {
			s = *a.FailureReason
		}
		if a.Resumed {
			s += "/resumed"
		} else {
			s += "/fresh"
		}
		out = append(out, s)
	}
	return strings.Join(out, " ")
}

// --- tests ---------------------------------------------------------------

func TestCompletedEnvelopeBecomesTheResult(t *testing.T) {
	p := &fakeProcess{steps: []step{exited(0, reply("s-1", envelope("completed", "done", map[string]any{"summary": "it works"})), "")}}
	logs := newLogs()
	res := run(t, p, request(claudeProfile(), logs))

	if res.Status != engine.StatusCompleted || res.Message != "done" || res.Reason != nil {
		t.Fatalf("got %+v", res.Result)
	}
	if got := toJSON(t, res.Output); got != `{"summary":"it works"}` {
		t.Errorf("output = %s", got)
	}
	if session(res) != "s-1" {
		t.Errorf("session_id = %s", session(res))
	}
	if res.Attempts == nil || *res.Attempts != 1 || attempts(res) != "ok/fresh" {
		t.Errorf("attempts = %v, log %q", res.Attempts, attempts(res))
	}
	if res.ExitCode == nil || *res.ExitCode != 0 {
		t.Errorf("exit code = %v", res.ExitCode)
	}
}

func TestCommandSubstitutesPlaceholdersAndSendsThePromptOnStdin(t *testing.T) {
	p := &fakeProcess{steps: []step{exited(0, reply("s-1", envelope("completed", "", map[string]any{"summary": "x"})), "")}}
	logs := newLogs()
	run(t, p, request(claudeProfile(), logs))

	c := p.calls[0].cmd
	schema := `{"anyOf":[` +
		`{"additionalProperties":false,"properties":{"message":{"type":"string"},"output":{"properties":{"summary":{"type":"string"}},"required":["summary"],"type":"object"},"status":{"const":"completed"}},"required":["status","message","output"],"type":"object"},` +
		`{"additionalProperties":false,"properties":{"message":{"type":"string"},"output":{"type":"object"},"status":{"enum":["needs-human","error"]}},"required":["status","message","output"],"type":"object"}` +
		`]}`
	want := []string{"claude", "-p", "--json-schema=" + schema, "--schema-file", "/run/schemas/implement.json"}
	if toJSON(t, c.Args) != toJSON(t, want) {
		t.Errorf("args =\n%q\nwant\n%q", c.Args, want)
	}
	if string(c.Stdin) != "Implement issue #11\n" || c.Cwd != "/work" || toJSON(t, c.Env) != `["A=1"]` {
		t.Errorf("stdin %q cwd %q env %v", c.Stdin, c.Cwd, c.Env)
	}
	var pretty any
	if err := json.Unmarshal([]byte(logs.schema), &pretty); err != nil || toJSON(t, pretty) != schema {
		t.Errorf("schema file = %s (%v)", logs.schema, err)
	}
	if logs.files["0.prompt"] != "Implement issue #11\n" || logs.files["0.stdout"] == "" {
		t.Errorf("logs = %v", logs.files)
	}
}
