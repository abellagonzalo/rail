package engine_test

import (
	"slices"
	"testing"

	"go.yaml.in/yaml/v3"

	"github.com/abellagonzalo/rail/internal/pipeline"
	"github.com/abellagonzalo/rail/internal/validate/validatetest"
)

// The builders below write a pipeline file, which build validates into a
// runnable pipeline: the engine runs only what validate compiled.

// stage is one stage of a pipeline file.
type stage struct {
	ID            string            `yaml:"id"`
	Type          string            `yaml:"type"`
	If            string            `yaml:"if,omitempty"`
	Agent         string            `yaml:"agent,omitempty"`
	Cwd           string            `yaml:"cwd,omitempty"`
	Env           map[string]string `yaml:"env,omitempty"`
	Timeout       string            `yaml:"timeout,omitempty"`
	Run           string            `yaml:"run,omitempty"`
	ParseJSON     string            `yaml:"parse_json,omitempty"`
	Prompt        string            `yaml:"prompt,omitempty"`
	ResumeSession string            `yaml:"resume_session,omitempty"`
	OutputSchema  map[string]any    `yaml:"output_schema,omitempty"`
	Action        string            `yaml:"action,omitempty"`
	Message       string            `yaml:"message,omitempty"`
	MaxIterations int               `yaml:"max_iterations,omitempty"`
	Stages        []stage           `yaml:"stages,omitempty"`
	OnNeedsHuman  *hookDef          `yaml:"on_needs_human,omitempty"`
	OnError       *hookDef          `yaml:"on_error,omitempty"`
	Finally       *hookDef          `yaml:"finally,omitempty"`
}

// hookDef is a hook of a pipeline file.
type hookDef struct {
	Then   string  `yaml:"then,omitempty"`
	Stages []stage `yaml:"stages"`
}

// pipe is a pipeline file.
type pipe struct {
	Version      int                       `yaml:"version"`
	Name         string                    `yaml:"name"`
	DefaultAgent string                    `yaml:"default_agent,omitempty"`
	Inputs       map[string]map[string]any `yaml:"inputs,omitempty"`
	Agents       map[string]map[string]any `yaml:"agents,omitempty"`
	Stages       []stage                   `yaml:"stages"`
	OnError      *hookDef                  `yaml:"on_error,omitempty"`
	OnNeedsHuman *hookDef                  `yaml:"on_needs_human,omitempty"`
	Finally      *hookDef                  `yaml:"finally,omitempty"`

	// after, when set, changes the validated pipeline: to reach run-time
	// checks that validate rules out, by moving a compiled stage to where
	// validate would have rejected it.
	after func(*pipeline.Pipeline)
}

func demo(stages ...stage) *pipe {
	return &pipe{Version: 1, Name: "demo", Stages: stages}
}

// build validates p into a runnable pipeline. Each input the run is given
// is declared, so that expressions may read it.
func (p *pipe) build(t *testing.T, inputs map[string]any) *pipeline.Pipeline {
	t.Helper()
	q := *p
	for name := range inputs {
		if _, ok := q.Inputs[name]; !ok {
			q.Inputs = mapsWith(q.Inputs, name)
		}
	}
	b, err := yaml.Marshal(q)
	if err != nil {
		t.Fatal(err)
	}
	out := validatetest.Pipeline(t, string(b))
	if p.after != nil {
		p.after(out)
	}
	return out
}

func mapsWith(m map[string]map[string]any, name string) map[string]map[string]any {
	out := map[string]map[string]any{name: {}}
	for k, v := range m {
		out[k] = v
	}
	return out
}

func shellStage(id, run string) stage {
	return stage{ID: id, Type: pipeline.TypeDeterministic, Run: run}
}

func control(id, action, msg string) stage {
	return stage{ID: id, Type: pipeline.TypeControl, Action: action, Message: msg}
}

func loopStage(id string, max int, body ...stage) stage {
	return stage{ID: id, Type: pipeline.TypeLoop, MaxIterations: max, Stages: body}
}

// hook is a hook running stages; then is omitted when "" (abort, for a
// loop hook).
func hook(then string, stages ...stage) *hookDef {
	return &hookDef{Then: then, Stages: slices.Clone(stages)}
}

func withIf(s stage, cond string) stage {
	s.If = cond
	return s
}
