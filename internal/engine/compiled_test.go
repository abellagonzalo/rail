package engine_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/abellagonzalo/rail/internal/engine"
	"github.com/abellagonzalo/rail/internal/pipeline"
)

// The engine evaluates only what validate compiled: a stage that sets an
// `if` or a templated field without its compiled form is a rail bug, and
// the engine panics rather than compile at run time.
func TestEngineRefusesAStageValidateDidNotCompile(t *testing.T) {
	s := withIf(shellStage("a", "echo ${{ inputs.n }}"), "inputs.n == 1")
	s.Cwd = "wt/${{ inputs.n }}"
	s.Env = map[string]string{"K": "${{ inputs.n }}"}
	for field, drop := range map[string]func(*pipeline.Compiled){
		"if":    func(c *pipeline.Compiled) { c.If = nil },
		"run":   func(c *pipeline.Compiled) { c.Run = nil },
		"cwd":   func(c *pipeline.Compiled) { c.Cwd = nil },
		"env.K": func(c *pipeline.Compiled) { c.Env = nil },
	} {
		p := demo(s)
		p.after = func(p *pipeline.Pipeline) { drop(&p.Stages[0].Compiled) }
		got := func() (msg string) {
			defer func() { msg = fmt.Sprint(recover()) }()
			runWith(t, p, map[string]any{"n": 1.0}, map[string]engine.StageResult{"a": completed(nil)})
			return "no panic"
		}()
		want := "stage a: " + field + " is not compiled: the pipeline was not compiled by validate.Validate"
		if !strings.Contains(got, want) {
			t.Errorf("%s: got %q, want a panic with %q", field, got, want)
		}
	}
}

// An agent stage's prompt and resume_session, and a control stage's
// message, are checked the same way.
func TestEngineRefusesAnUncompiledAgentOrControlField(t *testing.T) {
	impl := agentStage("a", "go ${{ inputs.n }}")
	impl.ResumeSession = "${{ inputs.n }}"
	for _, tc := range []struct {
		field string
		p     *pipe
		drop  func(*pipeline.Compiled)
	}{
		{"prompt", agentPipeline(impl), func(c *pipeline.Compiled) { c.Prompt = nil }},
		{"resume_session", agentPipeline(impl), func(c *pipeline.Compiled) { c.ResumeSession = nil }},
		{"message", demo(control("a", "abort", "no ${{ inputs.n }}")), func(c *pipeline.Compiled) { c.Message = nil }},
	} {
		tc.p.after = func(p *pipeline.Pipeline) { tc.drop(&p.Stages[0].Compiled) }
		got := func() (msg string) {
			defer func() { msg = fmt.Sprint(recover()) }()
			runWith(t, tc.p, map[string]any{"n": 1.0}, nil)
			return "no panic"
		}()
		if want := "stage a: " + tc.field + " is not compiled"; !strings.Contains(got, want) {
			t.Errorf("%s: got %q, want a panic with %q", tc.field, got, want)
		}
	}
}
