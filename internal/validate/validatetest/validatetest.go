// Package validatetest builds runnable pipelines for tests. A pipeline is
// runnable only once validate.Validate has compiled its expressions and
// its agent profiles' selectors and patterns, so tests that run the engine
// or the agent runner build their pipeline from YAML through here rather
// than by hand.
package validatetest

import (
	"testing"

	"github.com/abellagonzalo/rail/internal/pipeline"
	"github.com/abellagonzalo/rail/internal/validate"
)

// Pipeline validates the pipeline file src and returns it, failing the
// test when src has errors.
func Pipeline(t testing.TB, src string) *pipeline.Pipeline {
	t.Helper()
	p, errs := validate.Validate([]byte(src))
	if len(errs) > 0 {
		t.Fatalf("pipeline does not validate:\n%s\n--- pipeline ---\n%s", errs, src)
	}
	return p
}
