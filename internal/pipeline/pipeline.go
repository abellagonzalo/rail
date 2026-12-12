// Package pipeline holds the typed structure of a pipeline file (spec §3)
// and its strict YAML decoding. It has no behaviour.
package pipeline

import "time"

// Pos is a 1-based line and column in the pipeline file.
type Pos struct {
	Line   int
	Column int
}

// Pipeline is a decoded pipeline file.
type Pipeline struct {
	Version int
	Name    string
	Inputs  []Input // in declaration order
	Stages  []Stage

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

// Stage types.
const (
	TypeDeterministic = "deterministic"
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
	// absent. Only with Envelope.
	OutputSchema map[string]any

	// control stages
	Action  string
	Message string // templated

	// loop stages
	MaxIterations int
	Stages        []Stage // the loop body
	OnNeedsHuman  *Hook
	OnError       *Hook
	Finally       *Hook
}
