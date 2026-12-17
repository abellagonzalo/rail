package agent_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/abellagonzalo/rail/internal/engine"
	"github.com/abellagonzalo/rail/internal/pipeline"
	"github.com/abellagonzalo/rail/internal/runner/agent"
	"github.com/abellagonzalo/rail/internal/runner/runnertest"
)

// --- helpers -------------------------------------------------------------

// steps is a fake process scripted with the given steps.
func steps(s ...runnertest.Scripted) *runnertest.Process { return &runnertest.Process{Script: s} }

func exited(code int, stdout, stderr string) runnertest.Scripted {
	return runnertest.Exited(code, stdout, stderr)
}

// hung is an attempt that runs until ctx ends, as one stopped with the stop
// sequence would.
func hung() runnertest.Scripted { return runnertest.Hung(`{"session_id":"late"}`) }

// during is s with f run inside Spawn, before it returns or hangs.
func during(s runnertest.Scripted, f func()) runnertest.Scripted {
	s.During = f
	return s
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
		FatalPatterns:    []pipeline.Field{{Value: "usage limit reached"}},
		MaxRepairRetries: 1,
	}
}

var summarySchema = map[string]any{
	"type":       "object",
	"properties": map[string]any{"summary": map[string]any{"type": "string"}},
	"required":   []any{"summary"},
}

func request(prof *pipeline.AgentProfile, files engine.StageFiles) engine.Request {
	return engine.Request{StageID: "implement", Cwd: "/work", Env: []string{"A=1"}, Timeout: time.Minute,
		Agent:        &engine.AgentRequest{Profile: prof, Prompt: "Implement issue #11\n"},
		OutputSchema: summarySchema, Files: files}
}

func run(t *testing.T, p *runnertest.Process, req engine.Request) engine.StageResult {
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
	p := steps(exited(0, reply("s-1", envelope("completed", "done", map[string]any{"summary": "it works"})), ""))
	logs := runnertest.NewFiles()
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
	if attempts(res) != "ok/fresh" {
		t.Errorf("attempt log %q", attempts(res))
	}
	if res.ExitCode == nil || *res.ExitCode != 0 {
		t.Errorf("exit code = %v", res.ExitCode)
	}
}

func TestCommandSubstitutesPlaceholdersAndSendsThePromptOnStdin(t *testing.T) {
	p := steps(exited(0, reply("s-1", envelope("completed", "", map[string]any{"summary": "x"})), ""))
	logs := runnertest.NewFiles()
	run(t, p, request(claudeProfile(), logs))

	c := p.Spawns[0].Cmd
	// The CLI gets the base envelope schema even though the stage sets an
	// output_schema: agent CLIs reject a root anyOf (§6.2, ADR 0004).
	schema := `{"additionalProperties":false,"properties":{"message":{"type":"string"},"output":{"type":"object"},"status":{"enum":["completed","needs-human","error"],"type":"string"}},"required":["status","message","output"],"type":"object"}`
	want := []string{"claude", "-p", "--json-schema=" + schema, "--schema-file", runnertest.SchemaPath}
	if toJSON(t, c.Args) != toJSON(t, want) {
		t.Errorf("args =\n%q\nwant\n%q", c.Args, want)
	}
	if string(c.Stdin) != "Implement issue #11\n" || c.Cwd != "/work" || toJSON(t, c.Env) != `["A=1"]` {
		t.Errorf("stdin %q cwd %q env %v", c.Stdin, c.Cwd, c.Env)
	}
	var pretty any
	if err := json.Unmarshal([]byte(logs.Schema), &pretty); err != nil || toJSON(t, pretty) != schema {
		t.Errorf("schema file = %s (%v)", logs.Schema, err)
	}
	if logs.Logs["0.prompt"] != "Implement issue #11\n" || logs.Logs["0.stdout"] == "" {
		t.Errorf("logs = %v", logs.Logs)
	}
}
