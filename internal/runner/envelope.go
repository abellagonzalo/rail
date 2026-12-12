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

// MergedSchema is the base envelope schema with the `output` property's
// definition replaced by outputSchema when it is set (§6.2).
func MergedSchema(outputSchema map[string]any) map[string]any {
	output := any(map[string]any{"type": "object"})
	if outputSchema != nil {
		output = outputSchema
	}
	return map[string]any{
		"type": "object",
		"properties": map[string]any{
			"status":  map[string]any{"type": "string", "enum": []any{"completed", "needs-human", "error"}},
			"message": map[string]any{"type": "string"},
			"output":  output,
		},
		"required":             []any{"status", "message", "output"},
		"additionalProperties": false,
	}
}

// CheckEnvelope validates v (a decoded JSON value) against the merged schema.
// problems lists every validation error as "<instance path>: <message>",
// in instance-path order; it is empty when v is a valid envelope. err is
// set only when the merged schema itself does not compile.
func CheckEnvelope(v any, outputSchema map[string]any) (env Envelope, problems []string, err error) {
	c := jsonschema.NewCompiler()
	c.DefaultDraft(jsonschema.Draft2020)
	// Round-trip the schema through JSON so its values have the types the
	// compiler expects.
	raw, err := json.Marshal(MergedSchema(outputSchema))
	if err != nil {
		return env, nil, err
	}
	doc, err := jsonschema.UnmarshalJSON(bytes.NewReader(raw))
	if err != nil {
		return env, nil, err
	}
	if err := c.AddResource("envelope.json", doc); err != nil {
		return env, nil, err
	}
	sch, err := c.Compile("envelope.json")
	if err != nil {
		return env, nil, fmt.Errorf("output_schema: %v", err)
	}
	if verr := sch.Validate(v); verr != nil {
		ve, ok := verr.(*jsonschema.ValidationError)
		if !ok {
			return env, []string{"/: " + verr.Error()}, nil
		}
		for _, u := range ve.BasicOutput().Errors {
			if u.Error == nil {
				continue
			}
			loc := u.InstanceLocation
			if loc == "" {
				loc = "/"
			}
			problems = append(problems, loc+": "+u.Error.String())
		}
		sort.SliceStable(problems, func(i, j int) bool { return problems[i] < problems[j] })
		if len(problems) == 0 {
			problems = []string{"/: " + ve.Error()}
		}
		return env, problems, nil
	}
	m := v.(map[string]any)
	env.Status = m["status"].(string)
	env.Message = m["message"].(string)
	env.Output = m["output"].(map[string]any)
	return env, nil, nil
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
