package expr_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/abellagonzalo/rail/internal/expr"
)

func TestRefs(t *testing.T) {
	for _, tc := range []struct {
		src  string
		want string // one ref per line: root keys... [dynamic] @column
	}{
		{`stages.pick.output.number`, `stages pick output number @1`},
		{`!stages.pick.output?.found`, `stages pick output found @2`},
		{`"x" in stages && stages["x"].status == "completed"`, "stages @8\nstages x status @18"},
		{`stages[inputs.k].status`, "stages [dynamic] @1\ninputs k @8"},
		{`env[inputs.k] ?? toJSON(run)`, "env [dynamic] @1\ninputs k @5\nrun @25"},
		{`trigger.reason in ["a"] || loop.iteration > 1`, "trigger reason @1\nloop iteration @28"},
		{`let x = inputs.n; x + len(filter([1], # > 0))`, `inputs n @9`},
		{`all(stages.pick.output.items, .ok)`, `stages pick output items @5`},
		{`$env.stages != nil`, `$env stages @1`},
		{`1 + 2`, ``},
	} {
		refs, err := expr.Refs(tc.src)
		if err != nil {
			t.Errorf("%s: %v", tc.src, err)
			continue
		}
		var lines []string
		for _, r := range refs {
			parts := append([]string{r.Root}, r.Keys...)
			if r.Dynamic {
				parts = append(parts, "[dynamic]")
			}
			lines = append(lines, fmt.Sprintf("%s @%d", strings.Join(parts, " "), r.Column))
		}
		if got := strings.Join(lines, "\n"); got != tc.want {
			t.Errorf("%s:\n--- got ---\n%s\n--- want ---\n%s", tc.src, got, tc.want)
		}
	}
}

func TestRefsSyntaxError(t *testing.T) {
	if _, err := expr.Refs(`stages.`); err == nil {
		t.Error("expected a syntax error")
	}
}
