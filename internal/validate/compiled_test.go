package validate_test

import (
	"fmt"
	"slices"
	"testing"

	"github.com/abellagonzalo/rail/internal/pipeline"
	"github.com/abellagonzalo/rail/internal/validate/validatetest"
)

const compiledSrc = `version: 1
name: compiled
default_agent: claude
inputs:
  n: {}
agents:
  claude:
    cmd: [claude]
    resume_cmd: [claude, "--resume={{session_id}}"]
    prompt_via: stdin
stages:
  - id: top
    type: deterministic
    if: inputs.n == 1
    cwd: "wt/${{ inputs.n }}"
    env:
      A: "${{ inputs.n }}"
      B: plain
    run: echo ${{ inputs.n }}
  - id: q
    type: loop
    if: "true"
    max_iterations: 2
    stages:
      - id: body
        type: agent
        if: loop.iteration > 1
        prompt: "go ${{ loop.iteration }}"
        resume_session: "${{ stages.top.session_id }}"
      - id: stop
        type: control
        action: break
        message: "done ${{ loop.iteration }}"
on_error:
  stages:
    - id: hook
      type: deterministic
      if: trigger.reason == "exit_code"
      run: echo "${{ trigger.message }}"
`

// After Validate, every `if` and every templated field a stage sets has
// its compiled form, and only those: top-level, loop-body and hook stages.
func TestValidateCompilesEveryExpression(t *testing.T) {
	p := validatetest.Pipeline(t, compiledSrc)
	loop := p.Stages[1]
	for _, tc := range []struct {
		name string
		s    pipeline.Stage
		want map[string]bool // which compiled fields are set
	}{
		{"top", p.Stages[0], map[string]bool{"if": true, "run": true, "cwd": true, "env.A": true, "env.B": true}},
		{"loop", loop, map[string]bool{"if": true}},
		{"body", loop.Stages[0], map[string]bool{"if": true, "prompt": true, "resume_session": true}},
		{"stop", loop.Stages[1], map[string]bool{"message": true}},
		{"hook", p.OnError.Stages[0], map[string]bool{"if": true, "run": true}},
	} {
		c := tc.s.Compiled
		got := map[string]bool{
			"if": c.If != nil, "run": c.Run != nil, "prompt": c.Prompt != nil, "cwd": c.Cwd != nil,
			"resume_session": c.ResumeSession != nil, "message": c.Message != nil,
		}
		for k, v := range c.Env {
			got["env."+k] = v != nil
		}
		for k, v := range got {
			if v != tc.want[k] {
				t.Errorf("%s: compiled %s set = %v, want %v", tc.name, k, v, tc.want[k])
			}
		}
		for k := range tc.want {
			if !got[k] {
				t.Errorf("%s: compiled %s missing", tc.name, k)
			}
		}
	}

	ctx := map[string]any{"inputs": map[string]any{"n": 1.0}}
	if ok, err := p.Stages[0].Compiled.If.EvalBool(ctx); err != nil || !ok {
		t.Errorf("top if = %v, %v", ok, err)
	}
	if got, err := p.Stages[0].Compiled.Cwd.Render(ctx); err != nil || got != "wt/1" {
		t.Errorf("top cwd = %q, %v", got, err)
	}
}

const compiledProfilesSrc = `version: 1
name: profiles
default_agent: full
agents:
  full:
    cmd: [full]
    prompt_via: stdin
    extract_path: .structured_output
    session_id_path: .session_id
    error_if: .is_error
    error_message_path: .result
    exhausted_patterns: ["hit your .* limit"]
    fatal_patterns: ["usage limit", "fatal: .*"]
  bare:
    cmd: [bare]
    prompt_via: stdin
    error_if: .is_error
stages:
  - id: a
    type: agent
    prompt: go
  - id: b
    type: agent
    agent: bare
    prompt: go
`

// After Validate, every selector and pattern a profile sets has its
// compiled form, built from its own source, and unset selectors are nil.
func TestValidateCompilesEveryAgentSelectorAndPattern(t *testing.T) {
	p := validatetest.Pipeline(t, compiledProfilesSrc)

	full := p.Agents["full"]
	for _, sel := range []struct {
		src  string
		got  fmt.Stringer
		null bool
	}{
		{full.ExtractPath, full.Selectors.ExtractPath, full.Selectors.ExtractPath == nil},
		{full.SessionIDPath, full.Selectors.SessionIDPath, full.Selectors.SessionIDPath == nil},
		{full.ErrorIf, full.Selectors.ErrorIf, full.Selectors.ErrorIf == nil},
		{full.ErrorMessagePath, full.Selectors.ErrorMessagePath, full.Selectors.ErrorMessagePath == nil},
	} {
		if sel.null || sel.got.String() != sel.src {
			t.Errorf("selector %q: compiled = %v", sel.src, sel.got)
		}
	}
	patterns := append(slices.Clone(full.ExhaustedPatterns), full.FatalPatterns...)
	if len(patterns) != 3 {
		t.Fatalf("got %d patterns, want 3", len(patterns))
	}
	for _, pt := range patterns {
		if pt.Regexp == nil || pt.Regexp.String() != pt.Value {
			t.Errorf("%s: compiled = %v", pt.Path, pt.Regexp)
		}
	}

	bare := p.Agents["bare"].Selectors
	if bare.ErrorIf == nil || bare.ExtractPath != nil || bare.SessionIDPath != nil || bare.ErrorMessagePath != nil {
		t.Errorf("bare selectors = %+v, want only error_if", bare)
	}
}

// After Validate, a stage with an output_schema carries it compiled, and a
// stage without one has none.
func TestValidateCompilesOutputSchema(t *testing.T) {
	p := validatetest.Pipeline(t, `version: 1
name: schema
stages:
  - id: with
    type: deterministic
    run: echo
    envelope: true
    output_schema:
      type: object
      required: [n]
  - id: without
    type: deterministic
    run: echo
    envelope: true
`)
	with, without := p.Stages[0].Compiled.OutputSchema, p.Stages[1].Compiled.OutputSchema
	if with == nil {
		t.Fatal("stage with output_schema: no compiled schema")
	}
	if with.Validate(map[string]any{}) == nil || with.Validate(map[string]any{"n": 1.0}) != nil {
		t.Error("the compiled schema is not the stage's output_schema")
	}
	if without != nil {
		t.Error("stage without output_schema: has a compiled schema")
	}
}
