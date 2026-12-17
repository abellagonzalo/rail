package validate_test

import (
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
