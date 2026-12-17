package runner

import (
	"errors"
	"sort"
	"sync"

	"github.com/santhosh-tekuri/jsonschema/v6"

	"github.com/abellagonzalo/rail/internal/engine"
	"github.com/abellagonzalo/rail/internal/jsonx"
)

// Envelope is a validated envelope (spec §6.2).
type Envelope struct {
	Status  string
	Message string
	Output  map[string]any
}

// unfinished are the envelope statuses that output_schema does not bind
// (§6.2, ADR 0004).
var unfinished = []any{"needs-human", "error"}

func isUnfinished(status any) bool { return status == unfinished[0] || status == unfinished[1] }

// MergedSchema is the schema an envelope must pass (§6.2). Without an
// output schema it is the base envelope schema. With one, it is the anyOf
// of two branches: a `completed` envelope whose `output` is outputSchema,
// and a `needs-human` or `error` envelope whose `output` is any object.
func MergedSchema(outputSchema map[string]any) map[string]any {
	if outputSchema == nil {
		return BaseSchema()
	}
	return map[string]any{"anyOf": []any{
		envelopeSchema(map[string]any{"const": "completed"}, outputSchema),
		envelopeSchema(map[string]any{"enum": unfinished}, map[string]any{"type": "object"}),
	}}
}

// BaseSchema is the base envelope schema (§6.2): `status` is one of
// `completed`, `needs-human` or `error`, and `output` is any object for every
// status, even `completed` (unlike MergedSchema given an output schema, it
// does not bind `output` to output_schema). It is the schema rail gives the
// agent CLI ({{schema}}, {{schema_file}}), since agent CLIs such as Claude
// Code reject a root anyOf; rail alone enforces output_schema (ADR 0004).
func BaseSchema() map[string]any {
	return envelopeSchema(map[string]any{"type": "string", "enum": []any{"completed", "needs-human", "error"}},
		map[string]any{"type": "object"})
}

func envelopeSchema(status, output any) map[string]any {
	return map[string]any{
		"type": "object",
		"properties": map[string]any{
			"status":  status,
			"message": map[string]any{"type": "string"},
			"output":  output,
		},
		"required":             []any{"status", "message", "output"},
		"additionalProperties": false,
	}
}

// baseSchema is BaseSchema compiled, once per process.
var baseSchema = sync.OnceValue(func() *jsonschema.Schema {
	sch, err := jsonx.CompileSchema("envelope.json", BaseSchema())
	if err != nil {
		panic("rail bug: the base envelope schema does not compile: " + err.Error())
	}
	return sch
})

// OutputSchema is req's compiled output_schema, nil when the stage has
// none. A request with an output_schema but no compiled form is a rail bug,
// and it panics: only validate.Validate makes a runnable pipeline, and the
// runners never compile from the source.
func OutputSchema(req engine.Request) *jsonschema.Schema {
	if req.OutputSchema != nil && req.CompiledOutputSchema == nil {
		panic("rail bug: stage " + req.StageID + ": output_schema is not compiled: the pipeline was not compiled by validate.Validate")
	}
	return req.CompiledOutputSchema
}

// CheckEnvelope validates v (a decoded JSON value) against the merged
// schema (§6.2), given the compiled output schema (nil when there is none).
// Rather than report the anyOf as one failure, it checks the base envelope
// schema and, unless the status is `needs-human` or `error`, the `output`
// value against outputSchema, so that problems name the properties at
// fault. problems lists every validation error as
// "<instance path>: <message>", in instance-path order; it is empty when v
// is a valid envelope.
func CheckEnvelope(v any, outputSchema *jsonschema.Schema) (env Envelope, problems []string) {
	problems = validate(baseSchema(), v, "")
	m, _ := v.(map[string]any)
	// A non-object output is already a base problem.
	output, isObject := m["output"].(map[string]any)
	if outputSchema != nil && isObject && !isUnfinished(m["status"]) {
		problems = append(problems, validate(outputSchema, output, "/output")...)
	}
	if len(problems) > 0 {
		sort.SliceStable(problems, func(i, j int) bool { return problems[i] < problems[j] })
		return env, problems
	}
	env.Status = m["status"].(string)
	env.Message = m["message"].(string)
	env.Output = m["output"].(map[string]any)
	return env, nil
}

// validate checks v against sch and returns its problems, each instance
// path prefixed with at (v's own path).
func validate(sch *jsonschema.Schema, v any, at string) []string {
	verr := sch.Validate(v)
	if verr == nil {
		return nil
	}
	ve, ok := verr.(*jsonschema.ValidationError)
	if !ok {
		return []string{instancePath(at, "") + ": " + verr.Error()}
	}
	var problems []string
	for _, u := range ve.BasicOutput().Errors {
		if u.Error == nil {
			continue
		}
		problems = append(problems, instancePath(at, u.InstanceLocation)+": "+u.Error.String())
	}
	sort.SliceStable(problems, func(i, j int) bool { return problems[i] < problems[j] })
	if len(problems) == 0 {
		problems = []string{instancePath(at, "") + ": " + ve.Error()}
	}
	return problems
}

// instancePath is loc (a JSON pointer within the validated value) under at,
// or "/" for the envelope's root.
func instancePath(at, loc string) string {
	if at+loc == "" {
		return "/"
	}
	return at + loc
}

// StdoutJSONError words a jsonx.ParseOne error for a stage's stdout: empty
// input reads "empty output"; other errors pass through unchanged.
func StdoutJSONError(err error) error {
	if errors.Is(err, jsonx.ErrEmpty) {
		return errors.New("empty output")
	}
	return err
}
