package pipeline_test

import (
	"strings"
	"testing"

	"github.com/abellagonzalo/rail/internal/pipeline"
)

// Validation errors point inside an expression when its scalar is plain or
// single-line quoted, otherwise at the node's start (spec §9.5).
func TestFieldPositionsPointInsideSingleLineScalars(t *testing.T) {
	src := "version: 1\nname: x\nagents:\n  c:\n    cmd: [c, \"{{prompt}}\"]\n    error_if: '.a == ''b'' and .c'\n    fatal_patterns: [\"x\\ty\", abc]\n" +
		"stages:\n" +
		"  - id: a\n" +
		"    type: deterministic\n" +
		"    if: x == 1\n" + //            line 11, value at col 9
		"    run: \"é\\\"${{ a }}\"\n" + // line 12, quote at col 10
		"    env:\n      K: 'it''s ${{ b }}'\n" + // line 14, quote at col 10
		"    cwd: |\n      ${{ c }}\n" + //   line 15, block: node start
		"  - id: b\n    type: control\n    action: abort\n    message: one\n      two ${{ d }}\n"
	p, errs := pipeline.Decode([]byte(src))
	if len(errs) != 0 {
		t.Fatalf("errors: %s", render(errs))
	}
	s := p.Stages[0]
	for _, tc := range []struct {
		f      pipeline.Field
		offset int // byte offset in the value
		want   pipeline.Pos
		path   string
	}{
		{s.Fields["if"], 5, pipeline.Pos{Line: 11, Column: 14}, "stages[0].if"},
		{s.Fields["run"], strings.Index(s.Run, "a }}"), pipeline.Pos{Line: 12, Column: 18}, "stages[0].run"},
		{s.EnvFields["K"], strings.Index(s.Env["K"], "b }}"), pipeline.Pos{Line: 14, Column: 21}, "stages[0].env.K"},
		{s.Fields["cwd"], 4, pipeline.Pos{Line: 15, Column: 10}, "stages[0].cwd"},
		{p.Stages[1].Fields["message"], 8, pipeline.Pos{Line: 20, Column: 14}, "stages[1].message"},
		{p.Agents["c"].Fields["error_if"], 8, pipeline.Pos{Line: 6, Column: 25}, "agents.c.error_if"},
		{p.Agents["c"].FatalPatternFields[1], 1, pipeline.Pos{Line: 7, Column: 31}, "agents.c.fatal_patterns[1]"},
	} {
		if got := tc.f.At(tc.offset); got != tc.want || tc.f.Path != tc.path {
			t.Errorf("%s @%d: got %v %s, want %v", tc.path, tc.offset, got, tc.f.Path, tc.want)
		}
		// Exact says whether the position is inside the value: not for
		// the block (cwd) and folded multi-line (message) scalars.
		wantExact := tc.f.Path != "stages[0].cwd" && tc.f.Path != "stages[1].message"
		if _, exact := tc.f.Exact(tc.offset); exact != wantExact {
			t.Errorf("%s @%d: exact = %v, want %v", tc.path, tc.offset, exact, wantExact)
		}
	}
}

// A template-not-allowed node gets no other error, such as a value check
// that saw the raw ${{ (timeout). An output_schema that is already an
// error is not searched for templates, like an unknown field (§9).
func TestDecodeRejectsTemplatesOutsideTemplatedFields(t *testing.T) {
	_, errs := pipeline.Decode([]byte(`version: 1
name: ${{ inputs.n }}
inputs:
  n:
    default: "${{ x }}"
agents:
  c:
    cmd: [c, "{{prompt}}"]
    env: { K: "${{ y }}" }
stages:
  - id: a
    type: deterministic
    run: echo $${{ ok }} ${{ inputs.n }}
    timeout: ${{ t }}
    env: { K: "${{ inputs.n }}" }
    output_schema: { type: object, description: "${{ z }}" }
    colour: ${{ ignored }}
`))
	want := `2:7 template-not-allowed name: ${{ }} is not allowed in name
5:14 template-not-allowed inputs.n.default: ${{ }} is not allowed in inputs.n.default
9:15 template-not-allowed agents.c.env.K: ${{ }} is not allowed in agents.c.env.K
14:14 template-not-allowed stages[0].timeout: ${{ }} is not allowed in stages[0].timeout
16:20 invalid-output-schema stages[0].output_schema: output_schema is only allowed with envelope: true
17:5 unknown-field stages[0].colour: unknown field "colour"`
	if got := render(errs); got != want {
		t.Errorf("errors:\n--- got ---\n%s\n--- want ---\n%s", got, want)
	}
}

// Validation goes on past decoding errors, so the partial pipeline is kept.
func TestDecodeKeepsThePartialPipeline(t *testing.T) {
	p, errs := pipeline.Decode([]byte("version: 2\nname: x\nstages:\n  - id: a\n    type: deterministic\n    run: echo\n"))
	if len(errs) != 1 || p == nil || len(p.Stages) != 1 || p.Stages[0].ID != "a" {
		t.Errorf("p = %+v, errs = %s", p, render(errs))
	}
}
