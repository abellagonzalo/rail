package expr

import (
	"testing"

	"github.com/expr-lang/expr/conf"
	"github.com/expr-lang/expr/parser"
)

// Validating an expression parses it once: Analyze also does compile's
// checks, on the same tree.
func TestAnalyzeParsesOnce(t *testing.T) {
	calls := 0
	defer func(orig func(string, *conf.Config) (*parser.Tree, error)) { parse = orig }(parse)
	parse = func(src string, config *conf.Config) (*parser.Tree, error) {
		calls++
		return parser.ParseWithConfig(src, config)
	}
	if _, err := Analyze(`"a" in stages && stages.a.output.x > 1`); err != nil {
		t.Fatal(err)
	}
	if calls != 1 {
		t.Errorf("parsed %d times, want 1", calls)
	}
}

// Analyze reports what only compile's checks catch, such as a call of a
// disabled builtin with the wrong arguments.
func TestAnalyzeReportsCompileErrors(t *testing.T) {
	for _, src := range []string{`len(1, 2)`, `1 + "a"`} {
		_, cerr := compileSource(src)
		_, aerr := Analyze(src)
		if cerr == nil {
			t.Fatalf("compileSource(%q) succeeded; pick another case", src)
		}
		if aerr == nil || aerr.Error() != cerr.Error() {
			t.Errorf("Analyze(%q) = %v, want %v", src, aerr, cerr)
		}
	}
}
