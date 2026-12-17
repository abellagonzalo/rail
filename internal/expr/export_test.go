package expr

// The string-based helpers below compile and evaluate in one call, for
// tests only: outside tests, validate compiles and the engine evaluates.

// compileSource compiles src with the strict-access patch (spec §10.3).
func compileSource(src string) (*Program, error) {
	config := newConfig()
	tree, err := parse(src, config)
	if err != nil {
		return nil, oneLine(err)
	}
	return compile(src, tree, config)
}

// compileText compiles the templated field s, failing with the first
// expression that does not compile.
func compileText(s string) (*Text, error) {
	var first error
	t, err := CompileText(s, func(tmpl Template) *Program {
		p, err := compileSource(tmpl.Expr)
		if err != nil && first == nil {
			first = err
		}
		return p
	})
	switch {
	case err != nil:
		return nil, err
	case t == nil:
		return nil, first
	}
	return t, nil
}

// EvalBool compiles src and evaluates it as an `if` predicate.
func EvalBool(src string, context map[string]any) (bool, error) {
	p, err := compileSource(src)
	if err != nil {
		return false, err
	}
	return p.EvalBool(context)
}

// Render compiles the templated field s and renders it.
func Render(s string, context map[string]any) (string, error) {
	t, err := compileText(s)
	if err != nil {
		return "", err
	}
	return t.Render(context)
}

// RenderSession compiles the resume_session field s and renders it.
func RenderSession(s string, context map[string]any) (string, error) {
	t, err := compileText(s)
	if err != nil {
		return "", err
	}
	return t.RenderSession(context)
}
