package expr_test

import (
	"strings"
	"testing"

	"github.com/abellagonzalo/rail/internal/expr"
)

func ctx() map[string]any {
	return map[string]any{
		"inputs": map[string]any{"repo": "org/app", "n": float64(11), "none": nil},
		"env":    map[string]any{"HOME": "/home/u"},
		"run":    map[string]any{"status": "running", "message": ""},
		"stages": map[string]any{
			"pick": map[string]any{
				"status": "completed", "message": "", "session_id": nil, "reason": nil,
				"output": map[string]any{"found": true, "number": float64(11), "title": "Fix it"},
			},
			"empty": map[string]any{
				"status": "completed", "message": "", "session_id": nil, "reason": nil,
				"output": nil,
			},
		},
	}
}

func TestEvalBool(t *testing.T) {
	for _, tc := range []struct {
		src  string
		want bool
	}{
		{`stages.pick.output.found`, true},
		{`!stages.pick.output.found`, false},
		{`inputs.n == 11`, true},
		{`inputs.none == nil`, true},
		{`"pick" in stages`, true},
		{`"other" in stages`, false},
		{`stages["pick"].status == "completed"`, true},
		{`stages.empty.output?.number == nil`, true},
		{`stages.empty.output?.a.b == nil`, true},
		{`(stages.empty.output ?? "d") == "d"`, true},
		{`(inputs.none ?? 3) == 3`, true},
		{`(inputs.repo ?? "x") == "org/app"`, true},
		{`stages.pick.output?.number == 11`, true},
		{`"other" in stages && stages.other.status == "completed"`, false},
		{`"pick" in stages || stages.other.status == "completed"`, true},
		{`"other" in stages ? stages.other.status == "x" : true`, true},
		{`run.status == "running" && env.HOME == "/home/u"`, true},
		{`len(filter([1, 2, 3], # > 1)) == 2`, true},
		{`let x = inputs.n; x > 10`, true},
		{`stages.pick.reason in ["fatal_pattern", nil]`, true},
	} {
		got, err := expr.EvalBool(tc.src, ctx())
		if err != nil {
			t.Errorf("%s: unexpected error: %v", tc.src, err)
			continue
		}
		if got != tc.want {
			t.Errorf("%s = %v, want %v", tc.src, got, tc.want)
		}
	}
}

func TestEvalBoolErrors(t *testing.T) {
	for _, tc := range []struct {
		src  string
		want string // substring of the error
	}{
		// a missing key is always an error
		{`stages.other.status == "x"`, `stages has no key "other"`},
		{`stages.pick.output.missing == nil`, `stages.pick.output has no key "missing"`},
		{`inputs.undeclared == nil`, `inputs has no key "undeclared"`},
		{`trigger.reason == "x"`, `"trigger" is not available here`},
		{`loop.iteration == 1`, `"loop" is not available here`},
		// ?. and ?? do not tolerate a missing key
		{`stages.other?.status == nil`, `stages has no key "other"`},
		{`stages.pick.output?.missing == nil`, `stages.pick.output has no key "missing"`},
		{`(inputs.undeclared ?? 1) == 1`, `inputs has no key "undeclared"`},
		// member access on null is an error
		{`stages.empty.output.number == nil`, `stages.empty.output is null`},
		{`inputs.none.k == nil`, `inputs.none is null`},
		// short-circuit still raises on the evaluated side
		{`"pick" in stages && stages.other.status == "x"`, `stages has no key "other"`},
		{`false || stages.other.status == "x"`, `stages has no key "other"`},
		// non-boolean
		{`inputs.repo`, `must be a boolean, got string`},
		{`inputs.none`, `must be a boolean, got null`},
		// get() would read a missing key as nil: it is not available
		{`get(stages, "zz") == nil`, `"get" is not available here`},
		// syntax
		{`stages.pick.`, `unexpected`},
	} {
		_, err := expr.EvalBool(tc.src, ctx())
		if err == nil {
			t.Errorf("%s: expected an error containing %q", tc.src, tc.want)
			continue
		}
		if !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: error %q does not contain %q", tc.src, err, tc.want)
		}
		if strings.Contains(err.Error(), "\n") {
			t.Errorf("%s: error is not one line: %q", tc.src, err)
		}
	}
}

func TestShortCircuitSkipsUnevaluatedSide(t *testing.T) {
	for _, src := range []string{
		`false && stages.other.status == "x"`,
		`!(true || stages.other.status == "x")`,
	} {
		got, err := expr.EvalBool(src, ctx())
		if err != nil || got {
			t.Errorf("%s = %v, %v; want false, nil", src, got, err)
		}
	}
}
