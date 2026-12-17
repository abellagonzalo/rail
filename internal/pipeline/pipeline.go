// Package pipeline holds the typed structure of a pipeline file (spec §3)
// and its strict YAML decoding, which reports the structural errors of
// §9.1 it sees. It has no run-time behaviour.
package pipeline

import (
	"regexp"
	"time"
	"unicode/utf8"

	"github.com/santhosh-tekuri/jsonschema/v6"

	"github.com/abellagonzalo/rail/internal/expr"
	"github.com/abellagonzalo/rail/internal/selector"
)

// Pos is a 1-based line and column in the pipeline file.
type Pos struct {
	Line   int
	Column int
}

// Field locates one scalar field in the file, for validation errors.
type Field struct {
	Pos  Pos    // the node's start
	Path string // YAML path, e.g. stages[1].stages[2].prompt
	// cols is the column of each rune of the value; nil unless the scalar
	// is plain or quoted and written on one line.
	cols []int
	// Value is the scalar's value, or "" when the node is not a scalar.
	Value string
}

// TemplatedKeys are a stage's templated fields besides env.<KEY> (§4.6).
var TemplatedKeys = []string{"run", "prompt", "cwd", "resume_session", "message"}

// At is the position of the byte offset off in the field's value: inside
// the value when the scalar is plain or single-line quoted, otherwise the
// node's start (spec §9.5).
func (f Field) At(off int) Pos {
	p, _ := f.Exact(off)
	return p
}

// Exact is At, and whether the position is inside the value rather than
// the node's start it falls back to.
func (f Field) Exact(off int) (Pos, bool) {
	if off < 0 || off > len(f.Value) {
		return f.Pos, false
	}
	i := utf8.RuneCountInString(f.Value[:off])
	if i >= len(f.cols) {
		return f.Pos, false
	}
	return Pos{f.Pos.Line, f.cols[i]}, true
}

// Pipeline is a decoded pipeline file.
type Pipeline struct {
	Version      int
	Name         string
	DefaultAgent string
	Inputs       []Input // in declaration order
	Agents       map[string]*AgentProfile
	Stages       []Stage

	// Pipeline hooks (§3); nil when absent. They have no `then`.
	OnError      *Hook
	OnNeedsHuman *Hook
	Finally      *Hook
}

// Hook is one hook's stage list (§3.2), at either level.
type Hook struct {
	Pos    Pos
	Then   string // loop on_error / on_needs_human only; ThenAbort by default
	Stages []Stage
}

// Hook names.
const (
	HookOnError      = "on_error"
	HookOnNeedsHuman = "on_needs_human"
	HookFinally      = "finally"
)

// A hook's `then`.
const (
	ThenAbort         = "abort"
	ThenNextIteration = "next_iteration"
)

// Control actions (§3.2).
const (
	ActionBreak         = "break"
	ActionNextIteration = "next_iteration"
	ActionAbort         = "abort"
)

// Input is one declared input (§2.2).
type Input struct {
	Pos        Pos
	Name       string
	Required   bool
	HasDefault bool
	Default    any // a JSON value: nil, bool, float64, string, []any or map[string]any
}

// AgentProfile is how one agent CLI is invoked (§3.1).
type AgentProfile struct {
	Pos              Pos
	Name             string
	Cmd              []string
	ResumeCmd        []string // nil when absent
	PromptVia        string   // PromptViaArg or PromptViaStdin
	InjectSchema     bool
	Env              map[string]string
	ExtractPath      string // gojq selectors; empty when unset
	SessionIDPath    string
	ErrorIf          string
	ErrorMessagePath string
	// ExhaustedPatterns and FatalPatterns are Go RE2 regexes, each with its
	// location. Exhausted patterns are checked first (§6.3).
	ExhaustedPatterns []Pattern
	FatalPatterns     []Pattern
	MaxRepairRetries  int

	// Fields locates extract_path, session_id_path, error_if and
	// error_message_path.
	Fields map[string]Field

	// Selectors are the profile's selectors, compiled by validate.
	// Decoding leaves them nil.
	Selectors Selectors
}

// Selectors holds an agent profile's compiled selectors. One is nil
// exactly when the profile does not set it. validate.Validate fills them
// in; the agent runner runs them and never compiles from the source
// strings.
type Selectors struct {
	ExtractPath      *selector.Selector
	SessionIDPath    *selector.Selector
	ErrorIf          *selector.Selector
	ErrorMessagePath *selector.Selector
}

// Pattern is one exhausted or fatal pattern: its source and location, and
// the regex validate.Validate compiled from it (nil after decoding).
type Pattern struct {
	Field
	Regexp *regexp.Regexp
}

// prompt_via modes.
const (
	PromptViaArg   = "arg"
	PromptViaStdin = "stdin"
)

// DefaultMaxRepairRetries is a profile's max_repair_retries when it sets none.
const DefaultMaxRepairRetries = 1

// Stage types.
const (
	TypeDeterministic = "deterministic"
	TypeAgent         = "agent"
	TypeControl       = "control"
	TypeLoop          = "loop"
)

// parse_json modes.
const (
	ParseJSONAuto   = "auto"
	ParseJSONAlways = "always"
	ParseJSONNever  = "never"
)

// DefaultTimeout is a stage's timeout when it sets none (§3.2).
const DefaultTimeout = 10 * time.Minute

// Placement is the stage list a stage sits in. It decides where control
// stages and loops may go (§5.5), which stages a read may see (§9.4) and
// which roots are available (§4.1).
type Placement int

const (
	PlaceTop                  Placement = iota // the top-level stage list
	PlaceLoopBody                              // the loop body
	PlaceLoopOnError                           // the loop's on_error
	PlaceLoopOnNeedsHuman                      // the loop's on_needs_human
	PlaceLoopFinally                           // the loop's finally
	PlacePipelineOnError                       // the pipeline's on_error
	PlacePipelineOnNeedsHuman                  // the pipeline's on_needs_human
	PlacePipelineFinally                       // the pipeline's finally
)

// InLoop reports whether p is the loop body or a loop hook.
func (p Placement) InLoop() bool { return p >= PlaceLoopBody && p <= PlaceLoopFinally }

// InLoopHook reports whether p is one of the loop's hooks.
func (p Placement) InLoopHook() bool { return p.InLoop() && p != PlaceLoopBody }

// InPipelineHook reports whether p is a pipeline hook.
func (p Placement) InPipelineHook() bool {
	return p >= PlacePipelineOnError && p <= PlacePipelineFinally
}

// StageList is one stage list of a pipeline and where it sits.
type StageList struct {
	Placement Placement
	Stages    []Stage
}

// StageLists is every stage list of p with its placement: the top-level
// list; the first top-level loop's body and its on_needs_human, on_error and
// finally hooks; then the pipeline's on_error, on_needs_human and finally
// hooks. Absent hooks are left out. Each group of hooks is in the order the
// decoder reads it, so the first list a duplicate stage id sits in is the one
// that is not reported as a duplicate. Only the first top-level loop counts: a
// misplaced loop is a loop-placement error when decoding, and its lists are
// left out.
func (p *Pipeline) StageLists() []StageList {
	out := []StageList{{PlaceTop, p.Stages}}
	hook := func(h *Hook, w Placement) {
		if h != nil {
			out = append(out, StageList{w, h.Stages})
		}
	}
	for _, s := range p.Stages {
		if s.Type == TypeLoop {
			out = append(out, StageList{PlaceLoopBody, s.Stages})
			hook(s.OnNeedsHuman, PlaceLoopOnNeedsHuman)
			hook(s.OnError, PlaceLoopOnError)
			hook(s.Finally, PlaceLoopFinally)
			break
		}
	}
	hook(p.OnError, PlacePipelineOnError)
	hook(p.OnNeedsHuman, PlacePipelineOnNeedsHuman)
	hook(p.Finally, PlacePipelineFinally)
	return out
}

// Stage is one stage of a stage list.
type Stage struct {
	Pos  Pos
	ID   string
	Type string
	If   string // a bare expression (§4.5); empty when the stage sets none

	// deterministic and agent stages
	Cwd     string
	Env     map[string]string
	Timeout time.Duration

	// deterministic stages
	Run       string
	ParseJSON string
	Envelope  bool
	// OutputSchema is the stage's output_schema as a JSON value; nil when
	// absent. Deterministic stages have one only with Envelope.
	OutputSchema map[string]any

	// agent stages
	Agent         string // the profile's name, default_agent resolved
	Prompt        string // templated
	ResumeSession string // templated; empty when unset

	// control stages
	Action  string
	Message string // templated

	// loop stages
	MaxIterations int
	Stages        []Stage // the loop body
	OnNeedsHuman  *Hook
	OnError       *Hook
	Finally       *Hook

	// Fields locates id, if, run, prompt, cwd, resume_session, message
	// and output_schema.
	Fields map[string]Field
	// EnvFields locates each value of Env, by key.
	EnvFields map[string]Field

	// Compiled is the stage's `if`, templated fields and output_schema,
	// compiled by validate. Decoding leaves it empty.
	Compiled Compiled
}

// Compiled holds a stage's compiled expressions: the `if` predicate and
// each templated field (§4.6), and its compiled output_schema. A field is
// nil exactly when the stage does not set it. validate.Validate fills it
// in; the engine and runners use it and never compile from the sources.
type Compiled struct {
	If            *expr.Program
	Run           *expr.Text
	Prompt        *expr.Text
	Cwd           *expr.Text
	ResumeSession *expr.Text
	Message       *expr.Text
	Env           map[string]*expr.Text // by key; nil when the stage sets no env
	// OutputSchema is Stage.OutputSchema compiled as Draft 2020-12; nil
	// when the stage has none.
	OutputSchema *jsonschema.Schema
}

// SetText records the compiled form of the templated field key, one of
// TemplatedKeys.
func (c *Compiled) SetText(key string, t *expr.Text) {
	switch key {
	case "run":
		c.Run = t
	case "prompt":
		c.Prompt = t
	case "cwd":
		c.Cwd = t
	case "resume_session":
		c.ResumeSession = t
	case "message":
		c.Message = t
	default:
		panic("pipeline: " + key + " is not a templated field")
	}
}

// SetEnv records the compiled form of env.<key>.
func (c *Compiled) SetEnv(key string, t *expr.Text) {
	if c.Env == nil {
		c.Env = map[string]*expr.Text{}
	}
	c.Env[key] = t
}
