package agent_test

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/santhosh-tekuri/jsonschema/v6"

	"github.com/abellagonzalo/rail/internal/engine"
	"github.com/abellagonzalo/rail/internal/jsonx"
	"github.com/abellagonzalo/rail/internal/pipeline"
	"github.com/abellagonzalo/rail/internal/runner/agent"
	"github.com/abellagonzalo/rail/internal/runner/runnertest"
	"github.com/abellagonzalo/rail/internal/validate/validatetest"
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

// claudeKeys are claudeProfile's keys, in order, with their YAML values:
// Appendix B's profile shape, with the prompt on stdin.
var claudeKeys = [][2]string{
	{"cmd", `[claude, "-p", "--json-schema={{schema}}", "--schema-file", "{{schema_file}}"]`},
	{"resume_cmd", `[claude, "-p", "--json-schema={{schema}}", "--resume={{session_id}}"]`},
	{"prompt_via", "stdin"},
	{"extract_path", ".structured_output"},
	{"session_id_path", ".session_id"},
	{"error_if", `'.is_error or .subtype != "success"'`},
	{"error_message_path", ".result"},
	{"fatal_patterns", `["usage limit reached"]`},
	{"max_repair_retries", "1"},
}

// claudeProfile is the claude profile built through validate.Validate, so
// its selectors and patterns are compiled. set is key, YAML value pairs
// that replace or add keys; an empty value drops the key.
func claudeProfile(t testing.TB, set ...string) *pipeline.AgentProfile {
	t.Helper()
	if len(set)%2 != 0 {
		t.Fatalf("claudeProfile: odd key/value list %q", set)
	}
	keys := slices.Clone(claudeKeys)
	for i := 0; i+1 < len(set); i += 2 {
		j := slices.IndexFunc(keys, func(kv [2]string) bool { return kv[0] == set[i] })
		if j < 0 {
			keys = append(keys, [2]string{set[i], set[i+1]})
		} else {
			keys[j][1] = set[i+1]
		}
	}
	var b strings.Builder
	b.WriteString("version: 1\nname: agent-test\ndefault_agent: claude\nagents:\n  claude:\n")
	for _, kv := range keys {
		if kv[1] != "" {
			fmt.Fprintf(&b, "    %s: %s\n", kv[0], kv[1])
		}
	}
	b.WriteString("stages:\n  - id: implement\n    type: agent\n    prompt: go\n")
	return validatetest.Pipeline(t, b.String()).Agents["claude"]
}

var summarySchema = map[string]any{
	"type":       "object",
	"properties": map[string]any{"summary": map[string]any{"type": "string"}},
	"required":   []any{"summary"},
}

var compiledSummarySchema = func() *jsonschema.Schema {
	sch, err := jsonx.CompileSchema("output_schema.json", summarySchema)
	if err != nil {
		panic(err)
	}
	return sch
}()

func request(prof *pipeline.AgentProfile, files engine.StageFiles) engine.Request {
	return engine.Request{StageID: "implement", Cwd: "/work", Env: []string{"A=1"}, Timeout: time.Minute,
		Agent:        &engine.AgentRequest{Profile: prof, Prompt: "Implement issue #11\n"},
		OutputSchema: summarySchema, CompiledOutputSchema: compiledSummarySchema, Files: files}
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
	res := run(t, p, request(claudeProfile(t), logs))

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
	run(t, p, request(claudeProfile(t), logs))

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

// Only validate.Validate makes a runnable profile: a set selector or a
// pattern without its compiled form is a rail bug, not a stage failure.
func TestUncompiledProfilePanics(t *testing.T) {
	for name, edit := range map[string]func(*pipeline.AgentProfile){
		"selector": func(p *pipeline.AgentProfile) { p.Selectors.ErrorIf = nil },
		"pattern":  func(p *pipeline.AgentProfile) { p.FatalPatterns[0].Regexp = nil },
	} {
		t.Run(name, func(t *testing.T) {
			prof := claudeProfile(t)
			edit(prof)
			p := steps(exited(0, reply("s-1", envelope("completed", "", map[string]any{"summary": "x"})), ""))
			defer func() {
				r := recover()
				if msg, _ := r.(string); !strings.Contains(msg, "not compiled by validate.Validate") {
					t.Fatalf("recovered %v, want a not-compiled panic", r)
				}
				if len(p.Spawns) != 0 {
					t.Errorf("started %d attempts before panicking", len(p.Spawns))
				}
			}()
			run(t, p, request(prof, runnertest.NewFiles()))
		})
	}
}

// A request whose output_schema has no compiled form is a rail bug too:
// the runner panics before starting an attempt, rather than compile it.
func TestUncompiledOutputSchemaPanics(t *testing.T) {
	req := request(claudeProfile(t), runnertest.NewFiles())
	req.CompiledOutputSchema = nil
	p := steps(exited(0, reply("s-1", envelope("completed", "", map[string]any{"summary": "x"})), ""))
	defer func() {
		r := recover()
		if msg, _ := r.(string); !strings.Contains(msg, "stage implement: output_schema is not compiled: the pipeline was not compiled by validate.Validate") {
			t.Fatalf("recovered %v, want a not-compiled panic", r)
		}
		if len(p.Spawns) != 0 {
			t.Errorf("started %d attempts before panicking", len(p.Spawns))
		}
	}()
	run(t, p, req)
}
