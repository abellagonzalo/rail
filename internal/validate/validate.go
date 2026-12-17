// Package validate checks a pipeline file without running anything (spec
// §9). Decoding reports the structural errors; validate adds compilation
// of expressions, selectors and regexes, the output_schema metaschema
// check, context references, and the presence model with its Guards.
package validate

import (
	"github.com/abellagonzalo/rail/internal/pipeline"
)

// Validate decodes src and checks it. It returns every error found, sorted
// by position then code, and the pipeline when there are none.
func Validate(src []byte) (*pipeline.Pipeline, pipeline.Errors) {
	// One error set, so that one mistake gives one error (§9.5).
	var set pipeline.ErrorSet
	p := pipeline.DecodeInto(src, &set)
	if p != nil {
		c := &checker{p: p, errs: &set}
		c.check()
	}
	errs := set.Errors()
	if len(errs) == 0 {
		return p, nil
	}
	return nil, errs
}
