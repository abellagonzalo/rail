package expr_test

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/abellagonzalo/rail/internal/expr"
)

// TestAnalyzeGuards covers the guard forms of spec §9.4: which stage ids
// guard each stages.X read inside one expression (forms (b) and (c)), and
// which `"X" in stages` checks are top-level && conjuncts (form (a)).
func TestAnalyzeGuards(t *testing.T) {
	for _, tc := range []struct {
		src       string
		reads     string // one stages read per line: id key... guarded-by
		conjuncts string
	}{
		{`"a" in stages`, ``, `["a"]`},
		{`"a" in stages && stages.a.status == "completed"`, `a status ["a"]`, `["a"]`},
		{`"a" in stages && "b" in stages && stages.b.output.x > stages.a.output.y`,
			"b output x [\"a\" \"b\"]\na output y [\"a\" \"b\"]", `["a" "b"]`},
		{`stages.a.status == "x" && "a" in stages`, `a status []`, `["a"]`},
		{`"a" in stages || stages.a.status == "x"`, `a status []`, `[]`},
		{`!("a" in stages) || stages.a.status == "x"`, `a status []`, `[]`},
		{`"a" in stages ? stages.a.output : stages.a.message`, "a output [\"a\"]\na message []", `[]`},
		{`x == 1 && ("a" in stages && stages["a"].output.ok)`, `a output ok ["a"]`, `["a"]`},
		{`"a" in stages && (stages.a.status == "x" || len(stages.a.message) > 0)`,
			"a status [\"a\"]\na message [\"a\"]", `["a"]`},
		// A non-literal left side guards like a stage id "", which names no stage.
		{`inputs.k in stages && stages.a.status == "x"`, `a status [""]`, `[""]`},
		{`inputs.k in stages ? stages.a.output : 1`, `a output [""]`, `[]`},
	} {
		a, err := expr.Analyze(tc.src)
		if err != nil {
			t.Errorf("%s: %v", tc.src, err)
			continue
		}
		var reads []string
		for _, r := range a.Refs {
			if r.Root != "stages" || len(r.Keys) == 0 {
				continue
			}
			reads = append(reads, fmt.Sprintf("%s %q", strings.Join(r.Keys, " "), r.Guards))
		}
		if got := strings.Join(reads, "\n"); got != tc.reads {
			t.Errorf("%s: reads:\n--- got ---\n%s\n--- want ---\n%s", tc.src, got, tc.reads)
		}
		if got := fmt.Sprintf("%q", a.TopGuards); got != tc.conjuncts {
			t.Errorf("%s: conjuncts = %s, want %s", tc.src, got, tc.conjuncts)
		}
	}
}

// TestAnalyzeMembershipTests lists every `<x> in stages`, literal or not.
func TestAnalyzeMembershipTests(t *testing.T) {
	a, err := expr.Analyze(`"a" in stages && inputs.k in stages || 3 in stages || "b" in ["b"]`)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, m := range a.Tests {
		got = append(got, fmt.Sprintf("%q literal=%v @%d", m.Stage, m.Literal, m.Column))
	}
	want := `"a" literal=true @1; "" literal=false @18; "" literal=false @40`
	if s := strings.Join(got, "; "); s != want {
		t.Errorf("tests:\n got %s\nwant %s", s, want)
	}
}

// TestAnalyzeRefs covers the context references Analyze lists, in source order.
func TestAnalyzeRefs(t *testing.T) {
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
		a, err := expr.Analyze(tc.src)
		if err != nil {
			t.Errorf("%s: %v", tc.src, err)
			continue
		}
		var lines []string
		for _, r := range a.Refs {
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

func TestAnalyzeSyntaxError(t *testing.T) {
	if _, err := expr.Analyze(`stages.`); err == nil {
		t.Error("expected a syntax error")
	}
}

// TestAnalyzeSyntaxErrorOffset: a syntax error carries the rune offset
// expr-lang reports, so validate can point at it, and its message names the
// line within the expression when that is not the first (§9.5).
func TestAnalyzeSyntaxErrorOffset(t *testing.T) {
	for _, tc := range []struct {
		src    string
		offset int
		msg    string
		want   string
	}{
		{` 1 + `, 4, `unexpected token EOF`, `unexpected token EOF (column 5)`},
		{`(true`, 4, `unexpected token EOF`, `unexpected token EOF (column 5)`},
		{`"é" + )`, 6, `unexpected token Bracket(")")`, `unexpected token Bracket(")") (column 7)`},
		{" 1 +\n  2 + ", 10, `unexpected token EOF`, `unexpected token EOF (line 2, column 6)`},
		{"1 +\n2 +\n  é )", 12, `unexpected token Bracket(")")`, `unexpected token Bracket(")") (line 3, column 5)`},
		{"1 + )\n2", 4, `unexpected token Bracket(")")`, `unexpected token Bracket(")") (column 5)`},
	} {
		_, err := expr.Analyze(tc.src)
		var se *expr.SourceError
		if !errors.As(err, &se) {
			t.Errorf("%q: %v is not a SourceError", tc.src, err)
			continue
		}
		if se.Offset != tc.offset || se.Msg != tc.msg {
			t.Errorf("%q: offset %d msg %q, want %d %q", tc.src, se.Offset, se.Msg, tc.offset, tc.msg)
		}
		if err.Error() != tc.want {
			t.Errorf("%q: %q, want %q", tc.src, err.Error(), tc.want)
		}
	}
}

// Analyze hands back the program it compiled, ready to evaluate.
func TestAnalyzeReturnsItsProgram(t *testing.T) {
	a, err := expr.Analyze(`inputs.n == 11`)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := a.Program.EvalBool(ctx()); err != nil || !got {
		t.Errorf("EvalBool = %v, %v; want true", got, err)
	}
}
