package runner_test

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/santhosh-tekuri/jsonschema/v6"

	"github.com/abellagonzalo/rail/internal/engine"
	"github.com/abellagonzalo/rail/internal/jsonx"
	"github.com/abellagonzalo/rail/internal/runner"
)

func decode(t *testing.T, s string) any {
	t.Helper()
	var v any
	if err := json.Unmarshal([]byte(s), &v); err != nil {
		t.Fatal(err)
	}
	return v
}

// compile compiles s, a JSON Schema, as validate would.
func compile(t *testing.T, s string) *jsonschema.Schema {
	t.Helper()
	sch, err := jsonx.CompileSchema("output_schema.json", decode(t, s).(map[string]any))
	if err != nil {
		t.Fatal(err)
	}
	return sch
}

// A request with an output_schema but no compiled form is a rail bug:
// OutputSchema panics rather than compile at run time.
func TestOutputSchemaRefusesAnUncompiledSchema(t *testing.T) {
	req := engine.Request{StageID: "a", OutputSchema: map[string]any{"type": "object"}}
	got := func() (msg string) {
		defer func() { msg = fmt.Sprint(recover()) }()
		runner.OutputSchema(req)
		return "no panic"
	}()
	want := "stage a: output_schema is not compiled: the pipeline was not compiled by validate.Validate"
	if !strings.Contains(got, want) {
		t.Errorf("got %q, want a panic with %q", got, want)
	}
	if runner.OutputSchema(engine.Request{}) != nil {
		t.Error("a request without output_schema has a compiled schema")
	}
	sch := compile(t, `{"type":"object"}`)
	req.CompiledOutputSchema = sch
	if runner.OutputSchema(req) != sch {
		t.Error("the compiled schema is not returned")
	}
}

func TestCheckEnvelopeAcceptsBaseEnvelope(t *testing.T) {
	env, problems := runner.CheckEnvelope(
		decode(t, `{"status":"needs-human","message":"which one?","output":{"x":1}}`), nil)
	if len(problems) != 0 {
		t.Fatalf("problems=%v", problems)
	}
	if env.Status != "needs-human" || env.Message != "which one?" || env.Output["x"] != float64(1) {
		t.Errorf("envelope = %+v", env)
	}
}

func TestCheckEnvelopeReportsEveryProblemWithInstancePath(t *testing.T) {
	_, problems := runner.CheckEnvelope(
		decode(t, `{"status":"done","output":[],"extra":true}`), nil)
	got := strings.Join(problems, "\n")
	for _, want := range []string{"/status: ", "/output: ", "missing property 'message'", "additional properties 'extra'"} {
		if !strings.Contains(got, want) {
			t.Errorf("problems lack %q:\n%s", want, got)
		}
	}
}

func TestCheckEnvelopeRootProblem(t *testing.T) {
	_, problems := runner.CheckEnvelope("just text", nil)
	if len(problems) != 1 || !strings.HasPrefix(problems[0], "/: ") {
		t.Errorf("problems = %q", problems)
	}
}

func TestCheckEnvelopeOutputSchemaReplacesOutput(t *testing.T) {
	schema := compile(t, `{"type":"object","properties":{"pr_url":{"type":"string"}},"required":["pr_url"]}`)
	_, problems := runner.CheckEnvelope(decode(t, `{"status":"completed","message":"","output":{}}`), schema)
	if len(problems) != 1 || !strings.Contains(problems[0], "/output: ") || !strings.Contains(problems[0], "pr_url") {
		t.Errorf("problems = %q", problems)
	}
	_, problems = runner.CheckEnvelope(decode(t, `{"status":"completed","message":"","output":{"pr_url":"u"}}`), schema)
	if len(problems) != 0 {
		t.Errorf("valid envelope rejected: %q", problems)
	}
}

func TestCheckEnvelopeOutputSchemaAppliesOnlyToCompleted(t *testing.T) {
	schema := compile(t, `{"type":"object","properties":{"pr_url":{"type":"string"}},"required":["pr_url"]}`)
	for _, status := range []string{"needs-human", "error"} {
		env, problems := runner.CheckEnvelope(decode(t, `{"status":"`+status+`","message":"why","output":{}}`), schema)
		if len(problems) != 0 {
			t.Errorf("%s with output {}: problems=%q", status, problems)
		}
		if env.Status != status || env.Message != "why" {
			t.Errorf("%s: envelope = %+v", status, env)
		}
	}
	_, problems := runner.CheckEnvelope(decode(t, `{"status":"error","message":"why","output":[]}`), schema)
	if len(problems) != 1 || !strings.HasPrefix(problems[0], "/output: ") {
		t.Errorf("error with non-object output: problems = %q", problems)
	}
}

func TestMergedSchemaWithoutOutputSchemaIsBase(t *testing.T) {
	b, _ := json.Marshal(runner.MergedSchema(nil))
	want := `{"additionalProperties":false,"properties":{"message":{"type":"string"},"output":{"type":"object"},"status":{"enum":["completed","needs-human","error"],"type":"string"}},"required":["status","message","output"],"type":"object"}`
	if string(b) != want {
		t.Errorf("merged = %s", b)
	}
}

func TestMergedSchemaAppliesOutputSchemaToCompletedBranch(t *testing.T) {
	b, _ := json.Marshal(runner.MergedSchema(map[string]any{"type": "object", "required": []any{"pr_url"}}))
	want := `{"anyOf":[` +
		`{"additionalProperties":false,"properties":{"message":{"type":"string"},"output":{"required":["pr_url"],"type":"object"},"status":{"const":"completed"}},"required":["status","message","output"],"type":"object"},` +
		`{"additionalProperties":false,"properties":{"message":{"type":"string"},"output":{"type":"object"},"status":{"enum":["needs-human","error"]}},"required":["status","message","output"],"type":"object"}` +
		`]}`
	if string(b) != want {
		t.Errorf("merged = %s", b)
	}
}
