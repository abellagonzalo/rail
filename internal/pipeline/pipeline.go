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
}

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
}
