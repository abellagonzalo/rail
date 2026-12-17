package expr_test

import (
	"strings"
	"testing"

	"github.com/abellagonzalo/rail/internal/expr"
)

func TestRender(t *testing.T) {
	c := ctx()
	c["inputs"].(map[string]any)["obj"] = map[string]any{"b": []any{float64(1), 2.5, true, nil, "<&>"}, "a": "x"}
	for _, tc := range []struct{ tmpl, want string }{
		{`no templates`, `no templates`},
		{`pick-next-issue "${{ inputs.repo }}"`, `pick-next-issue "org/app"`},
		{`#${{stages.pick.output.number}}: ${{ stages.pick.output.title }}`, `#11: Fix it`},
		// every JSON type
		{`${{ "s" }}`, `s`},
		{`${{ 3 }}|${{ 2.5 }}|${{ inputs.n }}|${{ -1 }}`, `3|2.5|11|-1`},
		{`${{ true }} ${{ false }}`, `true false`},
		{`${{ inputs.obj }}`, `{"a":"x","b":[1,2.5,true,null,"<&>"]}`},
		{`${{ [1, "two", {"k": nil}] }}`, `[1,"two",{"k":null}]`},
		{`${{ {} }}${{ [] }}`, `{}[]`},
		// null is opt-in
		{`[${{ inputs.none ?? "" }}]`, `[]`},
		// }} inside strings and braces does not end the expression
		{`${{ "}}" }}`, `}}`},
		{`${{ '}}' + "x" }}`, `}}x`},
		{"${{ `}}` }}", `}}`},
		{`${{ "a\"}}" }}`, `a"}}`},
		{`${{ {"k": {"j": 1}}.k }}`, `{"j":1}`},
		{`${{ {"k": "}}"}["k"] }}`, `}}`},
		// escape
		{`$${{ inputs.repo }}`, `${{ inputs.repo }}`},
		{`$$${{ inputs.repo }}`, `$${{ inputs.repo }}`},
		{`cost $5 ${{ inputs.repo }} $`, `cost $5 org/app $`},
		{`a $${{ x }} and ${{ inputs.repo }}`, `a ${{ x }} and org/app`},
		{`{{prompt}} }} {`, `{{prompt}} }} {`},
	} {
		got, err := expr.Render(tc.tmpl, c)
		if err != nil {
			t.Errorf("%s: unexpected error: %v", tc.tmpl, err)
			continue
		}
		if got != tc.want {
			t.Errorf("%s = %q, want %q", tc.tmpl, got, tc.want)
		}
	}
}

func TestRenderErrors(t *testing.T) {
	for _, tc := range []struct{ tmpl, want string }{
		{`x ${{ inputs.none }}`, `${{ inputs.none }} is null`},
		{`x ${{ stages.other.status }}`, `stages has no key "other"`},
		{`x ${{ inputs.repo`, `unterminated ${{`},
		{`x ${{ "}} `, `unterminated ${{`},
		{`x ${{ }}`, `empty ${{ }}`},
		{`x ${{ inputs. }}`, `unexpected`},
	} {
		_, err := expr.Render(tc.tmpl, ctx())
		if err == nil {
			t.Errorf("%s: expected an error containing %q", tc.tmpl, tc.want)
			continue
		}
		if !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: error %q does not contain %q", tc.tmpl, err, tc.want)
		}
	}
}

func TestTemplates(t *testing.T) {
	got, err := expr.Templates(`a ${{ x.y }} $${{ no }} ${{"}}"}}`)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 {
		t.Fatalf("got %d templates, want 2: %+v", len(got), got)
	}
	if got[0].Expr != " x.y " || got[0].Offset != 5 {
		t.Errorf("first = %+v, want Expr \" x.y \" at offset 5", got[0])
	}
	if got[1].Expr != `"}}"` || got[1].Offset != 27 {
		t.Errorf("second = %+v, want Expr \"}}\" (quoted) at offset 27", got[1])
	}
}

func TestRenderSession(t *testing.T) {
	ctx := map[string]any{"stages": map[string]any{"a": map[string]any{
		"session_id": "s-1", "none": nil, "empty": "", "n": 3.0, "obj": map[string]any{},
	}}}
	ok := map[string]string{
		"":                                  "",
		"${{ stages.a.session_id }}":        "s-1",
		"${{ stages.a.none }}":              "", // null selects cmd
		"${{ stages.a.empty }}":             "",
		"literal":                           "literal",
		"id-${{ stages.a.session_id }}":     "id-s-1", // not alone: an ordinary template
		"$${{ stages.a.session_id }}":       "${{ stages.a.session_id }}",
		"${{ stages.a.none ?? \"fresh\" }}": "fresh",
	}
	for src, want := range ok {
		got, err := expr.RenderSession(src, ctx)
		if err != nil || got != want {
			t.Errorf("%q: got %q, %v; want %q", src, got, err, want)
		}
	}
	for _, src := range []string{
		"${{ stages.a.n }}",
		"${{ stages.a.obj }}",
		"x ${{ stages.a.none }}", // null inside text is the ordinary error
		"${{ stages.b.session_id }}",
	} {
		if got, err := expr.RenderSession(src, ctx); err == nil {
			t.Errorf("%q: got %q, want an error", src, got)
		}
	}
}

// CompileText calls compile for every expression, even after one fails,
// and returns no Text when any failed.
func TestCompileTextCompilesEveryExpression(t *testing.T) {
	var seen []string
	text, err := expr.CompileText(`${{ a }} x ${{ b }}`, func(tmpl expr.Template) *expr.Program {
		seen = append(seen, strings.TrimSpace(tmpl.Expr))
		return nil
	})
	if text != nil || err != nil || strings.Join(seen, ",") != "a,b" {
		t.Errorf("got %v, %v after compiling %v", text, err, seen)
	}
}
