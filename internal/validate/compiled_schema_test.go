package validate_test

import (
	"testing"

	"github.com/abellagonzalo/rail/internal/validate/validatetest"
)

// After Validate, a stage with an output_schema carries it compiled, and a
// stage without one has none.
func TestValidateCompilesOutputSchema(t *testing.T) {
	p := validatetest.Pipeline(t, `version: 1
name: schema
stages:
  - id: with
    type: deterministic
    run: echo
    envelope: true
    output_schema:
      type: object
      required: [n]
  - id: without
    type: deterministic
    run: echo
    envelope: true
`)
	with, without := p.Stages[0].Compiled.OutputSchema, p.Stages[1].Compiled.OutputSchema
	if with == nil {
		t.Fatal("stage with output_schema: no compiled schema")
	}
	if with.Validate(map[string]any{}) == nil || with.Validate(map[string]any{"n": 1.0}) != nil {
		t.Error("the compiled schema is not the stage's output_schema")
	}
	if without != nil {
		t.Error("stage without output_schema: has a compiled schema")
	}
}
