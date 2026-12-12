// Package validate checks a pipeline file without running anything (spec
// §9): the structural catalogue, compilation of expressions, selectors and
// regexes, context references, and the presence model with its Guards.
package validate

import (
	"sort"

	"github.com/abellagonzalo/rail/internal/pipeline"
)

// Validate decodes src and checks it. It returns every error found, sorted
// by position then code, and the pipeline when there are none.
func Validate(src []byte) (*pipeline.Pipeline, pipeline.Errors) {
	p, errs := pipeline.Decode(src)
	if p != nil {
		c := &checker{p: p}
		c.check()
		errs = append(errs, c.errs...)
	}
	if len(errs) == 0 {
		return p, nil
	}
	sort.SliceStable(errs, func(i, j int) bool {
		a, b := errs[i], errs[j]
		if a.Line != b.Line {
			return a.Line < b.Line
		}
		if a.Column != b.Column {
			return a.Column < b.Column
		}
		return a.Code < b.Code
	})
	return nil, errs
}
