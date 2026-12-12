package runner_test

import (
	"encoding/json"
	"strings"
	"testing"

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

func TestCheckEnvelopeAcceptsBaseEnvelope(t *testing.T) {
	env, problems, err := runner.CheckEnvelope(
		decode(t, `{"status":"needs-human","message":"which one?","output":{"x":1}}`), nil)
	if err != nil || len(problems) != 0 {
		t.Fatalf("err=%v problems=%v", err, problems)
	}
	if env.Status != "needs-human" || env.Message != "which one?" || env.Output["x"] != float64(1) {
		t.Errorf("envelope = %+v", env)
	}
}

func TestCheckEnvelopeReportsEveryProblemWithInstancePath(t *testing.T) {
	_, problems, err := runner.CheckEnvelope(
		decode(t, `{"status":"done","output":[],"extra":true}`), nil)
	if err != nil {
		t.Fatal(err)
	}
	got := strings.Join(problems, "\n")
	for _, want := range []string{"/status: ", "/output: ", "missing property 'message'", "additional properties 'extra'"} {
		if !strings.Contains(got, want) {
			t.Errorf("problems lack %q:\n%s", want, got)
		}
	}
}

func TestCheckEnvelopeRootProblem(t *testing.T) {
	_, problems, err := runner.CheckEnvelope("just text", nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(problems) != 1 || !strings.HasPrefix(problems[0], "/: ") {
		t.Errorf("problems = %q", problems)
	}
}

func TestCheckEnvelopeOutputSchemaReplacesOutput(t *testing.T) {
	schema := decode(t, `{"type":"object","properties":{"pr_url":{"type":"string"}},"required":["pr_url"]}`).(map[string]any)
	_, problems, err := runner.CheckEnvelope(decode(t, `{"status":"completed","message":"","output":{}}`), schema)
	if err != nil {
		t.Fatal(err)
	}
	if len(problems) != 1 || !strings.Contains(problems[0], "/output: ") || !strings.Contains(problems[0], "pr_url") {
		t.Errorf("problems = %q", problems)
	}
	_, problems, _ = runner.CheckEnvelope(decode(t, `{"status":"completed","message":"","output":{"pr_url":"u"}}`), schema)
	if len(problems) != 0 {
		t.Errorf("valid envelope rejected: %q", problems)
	}
}

func TestCheckEnvelopeOutputSchemaAppliesOnlyToCompleted(t *testing.T) {
	schema := decode(t, `{"type":"object","properties":{"pr_url":{"type":"string"}},"required":["pr_url"]}`).(map[string]any)
	for _, status := range []string{"needs-human", "error"} {
		env, problems, err := runner.CheckEnvelope(decode(t, `{"status":"`+status+`","message":"why","output":{}}`), schema)
		if err != nil || len(problems) != 0 {
			t.Errorf("%s with output {}: err=%v problems=%q", status, err, problems)
		}
		if env.Status != status || env.Message != "why" {
			t.Errorf("%s: envelope = %+v", status, env)
		}
	}
	_, problems, _ := runner.CheckEnvelope(decode(t, `{"status":"error","message":"why","output":[]}`), schema)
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
