package runner

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sort"

	"github.com/santhosh-tekuri/jsonschema/v6"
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

// CheckEnvelope validates v (a decoded JSON value) against the merged
// schema (§6.2). Rather than report the anyOf as one failure, it checks the
// base envelope schema and, unless the status is `needs-human` or `error`,
// the `output` value against outputSchema, so that problems name the
// properties at fault. problems lists every validation error as
// "<instance path>: <message>", in instance-path order; it is empty when v
// is a valid envelope. err is set only when a schema does not compile.
func CheckEnvelope(v any, outputSchema map[string]any) (env Envelope, problems []string, err error) {
	if problems, err = validate(BaseSchema(), v, ""); err != nil {
		return env, nil, err
	}
	m, _ := v.(map[string]any)
	// A non-object output is already a base problem.
	output, isObject := m["output"].(map[string]any)
	if outputSchema != nil && isObject && !isUnfinished(m["status"]) {
		more, err := validate(outputSchema, output, "/output")
		if err != nil {
			return env, nil, err
		}
		problems = append(problems, more...)
	}
	if len(problems) > 0 {
		sort.SliceStable(problems, func(i, j int) bool { return problems[i] < problems[j] })
		return env, problems, nil
	}
	env.Status = m["status"].(string)
	env.Message = m["message"].(string)
	env.Output = m["output"].(map[string]any)
	return env, nil, nil
}

// validate checks v against schema and returns its problems, each
// instance path prefixed with at (v's own path).
func validate(schema any, v any, at string) ([]string, error) {
	c := jsonschema.NewCompiler()
	c.DefaultDraft(jsonschema.Draft2020)
	// Round-trip the schema through JSON so its values have the types the
	// compiler expects.
	raw, err := json.Marshal(schema)
	if err != nil {
		return nil, err
	}
	doc, err := jsonschema.UnmarshalJSON(bytes.NewReader(raw))
	if err != nil {
		return nil, err
	}
	if err := c.AddResource("envelope.json", doc); err != nil {
		return nil, err
	}
	sch, err := c.Compile("envelope.json")
	if err != nil {
		return nil, fmt.Errorf("output_schema: %v", err)
	}
	verr := sch.Validate(v)
	if verr == nil {
		return nil, nil
	}
	ve, ok := verr.(*jsonschema.ValidationError)
	if !ok {
		return []string{instancePath(at, "") + ": " + verr.Error()}, nil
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
	return problems, nil
}

// instancePath is loc (a JSON pointer within the validated value) under at,
// or "/" for the envelope's root.
func instancePath(at, loc string) string {
	if at+loc == "" {
		return "/"
	}
	return at + loc
}

// ParseJSON parses b as exactly one JSON document.
func ParseJSON(b []byte) (any, error) {
	dec := json.NewDecoder(bytes.NewReader(b))
	var v any
	if err := dec.Decode(&v); err != nil {
		if err == io.EOF {
			return nil, errors.New("empty output")
		}
		return nil, err
	}
	if _, err := dec.Token(); err != io.EOF {
		return nil, errors.New("more than one JSON document")
	}
	return v, nil
}
