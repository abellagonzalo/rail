package pipeline_test

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/abellagonzalo/rail/internal/pipeline"
)

func TestDecodeAppliesDefaults(t *testing.T) {
	p, errs := pipeline.Decode([]byte(`version: 1
name: demo
stages:
  - id: setup
    type: deterministic
    run: echo hi
  - id: second
    type: deterministic
    run: "./x.sh"
    cwd: sub
    env: { A: "1", B: two }
    timeout: 1h30m
    parse_json: always
`))
	if len(errs) != 0 {
		t.Fatalf("errors: %v", errs)
	}
	if p.Version != 1 || p.Name != "demo" || len(p.Stages) != 2 {
		t.Fatalf("pipeline = %+v", p)
	}
	s := p.Stages[0]
	if s.ID != "setup" || s.Type != "deterministic" || s.Run != "echo hi" || s.Cwd != "" ||
		s.Timeout != 10*time.Minute || s.ParseJSON != "auto" || s.Pos != (pipeline.Pos{Line: 4, Column: 5}) {
		t.Errorf("stage 0 = %+v", s)
	}
	s = p.Stages[1]
	if s.Cwd != "sub" || s.Env["A"] != "1" || s.Env["B"] != "two" || len(s.Env) != 2 ||
		s.Timeout != 90*time.Minute || s.ParseJSON != "always" {
		t.Errorf("stage 1 = %+v", s)
	}
}

func render(errs pipeline.Errors) string {
	var lines []string
	for _, e := range errs {
		lines = append(lines, fmt.Sprintf("%d:%d %s %s: %s", e.Line, e.Column, e.Code, e.Path, e.Message))
	}
	return strings.Join(lines, "\n")
}

func TestDecodeReportsEveryErrorWithPosition(t *testing.T) {
	_, errs := pipeline.Decode([]byte(`version: 2
stages:
  - id: a
    type: deterministic
    run: echo
    colour: red
    timeout: soon
    parse_json: sometimes
  - id: a
    type: deterministic
  - just a string
  - id: b
    type: deterministic
    run: [not, a, string]
    env: { K: { nested: 1 } }
`))
	want := strings.Join([]string{
		`1:1 missing-field name: name is required`,
		`1:10 unsupported-version version: version must be 1`,
		`6:5 unknown-field stages[0].colour: unknown field "colour"`,
		`7:14 invalid-duration stages[0].timeout: invalid duration "soon"`,
		`8:17 wrong-type stages[0].parse_json: parse_json must be one of auto, always, never`,
		`9:5 missing-field stages[1].run: run is required`,
		`9:9 duplicate-stage-id stages[1].id: stage id "a" is already used`,
		`11:5 wrong-type stages[2]: a stage must be a mapping`,
		`14:10 wrong-type stages[3].run: run must be a string`,
		`15:15 wrong-type stages[3].env.K: env values must be strings`,
	}, "\n")
	if got := render(errs); got != want {
		t.Errorf("errors:\n%s\nwant:\n%s", got, want)
	}
}

func TestDecodeRejectsUnsupportedShapes(t *testing.T) {
	cases := map[string]string{
		"not yaml":       "version: [1\n",
		"empty stages":   "version: 1\nname: x\nstages: []\n",
		"missing stages": "version: 1\nname: x\n",
		"agent stage":    "version: 1\nname: x\nstages:\n  - id: a\n    type: agent\n",
		"top not map":    "- 1\n",
	}
	wantCode := map[string]string{
		"not yaml":       "yaml-syntax",
		"empty stages":   "missing-field",
		"missing stages": "missing-field",
		"agent stage":    "wrong-type",
		"top not map":    "wrong-type",
	}
	for name, src := range cases {
		_, errs := pipeline.Decode([]byte(src))
		if len(errs) == 0 || errs[0].Code != wantCode[name] {
			t.Errorf("%s: errors = %s", name, render(errs))
		}
	}
}

func TestDecodeYAMLSyntaxErrorHasLine(t *testing.T) {
	_, errs := pipeline.Decode([]byte("version: 1\nname: x\nstages:\n  - id: a\n    run: echo {\"a\": 1}\n    x: [\n"))
	if len(errs) != 1 || errs[0].Code != "yaml-syntax" || errs[0].Line < 5 || strings.HasPrefix(errs[0].Message, "line") {
		t.Errorf("errors = %s", render(errs))
	}
}
