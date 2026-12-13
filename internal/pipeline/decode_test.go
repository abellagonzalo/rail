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
		"agent stage":    "missing-field",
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

func TestDecodeInputsAndIf(t *testing.T) {
	p, errs := pipeline.Decode([]byte(`version: 1
name: demo
inputs:
  repo:
    required: true
  root:
    default: ".rail-worktrees"
  limits:
    default: { n: 3, tags: [a, b], on: true, none: null }
  plain: {}
stages:
  - id: a
    type: deterministic
    if: '"x" in stages'
    run: echo
  - id: b
    type: deterministic
    if: false
    run: echo
`))
	if len(errs) != 0 {
		t.Fatalf("errors: %v", errs)
	}
	got := fmt.Sprintf("%+v", p.Inputs)
	want := `[{Pos:{Line:4 Column:3} Name:repo Required:true HasDefault:false Default:<nil>} ` +
		`{Pos:{Line:6 Column:3} Name:root Required:false HasDefault:true Default:.rail-worktrees} ` +
		`{Pos:{Line:8 Column:3} Name:limits Required:false HasDefault:true Default:map[n:3 none:<nil> on:true tags:[a b]]} ` +
		`{Pos:{Line:10 Column:3} Name:plain Required:false HasDefault:false Default:<nil>}]`
	if got != want {
		t.Errorf("inputs:\n got %s\nwant %s", got, want)
	}
	if n, ok := p.Inputs[2].Default.(map[string]any)["n"].(float64); !ok || n != 3 {
		t.Errorf("defaults are JSON values: n = %#v", p.Inputs[2].Default.(map[string]any)["n"])
	}
	if p.Stages[0].If != `"x" in stages` || p.Stages[1].If != "false" {
		t.Errorf("if = %q, %q", p.Stages[0].If, p.Stages[1].If)
	}
}

func TestDecodeInputErrors(t *testing.T) {
	_, errs := pipeline.Decode([]byte(`version: 1
name: demo
inputs:
  a:
    required: yes please
    colour: red
  b: 3
  c:
    default: { 1: x }
stages:
  - id: s
    type: deterministic
    if: [1]
    run: echo
`))
	want := `5:15 wrong-type inputs.a.required: required must be a boolean
6:5 unknown-field inputs.a.colour: unknown field "colour"
7:6 wrong-type inputs.b: an input must be a mapping
9:14 wrong-type inputs.c.default: default must be a JSON value: object keys must be strings
13:9 wrong-type stages[0].if: if must be a string or boolean`
	if got := render(errs); got != want {
		t.Errorf("errors:\n--- got ---\n%s\n--- want ---\n%s", got, want)
	}
}
