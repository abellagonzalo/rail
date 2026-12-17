package expr

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
)

// Template is one `${{ … }}` found in a templated field.
type Template struct {
	Expr   string // the text between `${{` and `}}`
	Offset int    // byte offset of Expr in the field
}

// segment is a piece of a templated field: literal text, or an expression
// and, once compiled, its program.
type segment struct {
	literal string
	tmpl    *Template
	prog    *Program
}

// Text is a compiled templated field (§4.6): its literal text and the
// compiled program of each of its `${{ }}`.
type Text struct {
	segs []segment
}

// CompileText scans the templated field s and compiles each of its
// `${{ }}` with compile, in order. compile reports its own failures and
// returns nil for an expression that does not compile; CompileText then
// still calls it for every other expression, and returns a nil Text and a
// nil error. The error is a scan error (an unterminated or empty `${{`).
func CompileText(s string, compile func(Template) *Program) (*Text, error) {
	segs, err := scan(s)
	if err != nil {
		return nil, err
	}
	ok := true
	for i := range segs {
		if segs[i].tmpl == nil {
			continue
		}
		if segs[i].prog = compile(*segs[i].tmpl); segs[i].prog == nil {
			ok = false
		}
	}
	if !ok {
		return nil, nil
	}
	return &Text{segs: segs}, nil
}

// scan splits a templated field (§4.6). The scanner tracks string literals
// and `{`/`}` nesting, so `}}` inside them does not end an expression;
// `$${{` is a literal `${{`.
func scan(s string) ([]segment, error) {
	var out []segment
	var lit strings.Builder
	for i := 0; i < len(s); {
		switch {
		case strings.HasPrefix(s[i:], "$${{"):
			lit.WriteString("${{")
			i += 4
		case strings.HasPrefix(s[i:], "${{"):
			start := i + 3
			end, err := exprEnd(s, start)
			if err != nil {
				return nil, err
			}
			if strings.TrimSpace(s[start:end]) == "" {
				return nil, fmt.Errorf("empty ${{ }} at offset %d", i)
			}
			if lit.Len() > 0 {
				out = append(out, segment{literal: lit.String()})
				lit.Reset()
			}
			out = append(out, segment{tmpl: &Template{Expr: s[start:end], Offset: start}})
			i = end + 2
		default:
			lit.WriteByte(s[i])
			i++
		}
	}
	if lit.Len() > 0 {
		out = append(out, segment{literal: lit.String()})
	}
	return out, nil
}

// exprEnd returns the offset of the `}}` that closes the expression
// starting at start.
func exprEnd(s string, start int) (int, error) {
	depth := 0
	var quote byte
	for i := start; i < len(s); i++ {
		c := s[i]
		if quote != 0 {
			switch {
			case c == '\\' && quote != '`':
				i++
			case c == quote:
				quote = 0
			}
			continue
		}
		switch c {
		case '"', '\'', '`':
			quote = c
		case '{':
			depth++
		case '}':
			if depth == 0 && i+1 < len(s) && s[i+1] == '}' {
				return i, nil
			}
			if depth > 0 {
				depth--
			}
		}
	}
	return 0, fmt.Errorf("unterminated ${{ at offset %d", start-3)
}

// Templates lists the `${{ }}` expressions of a templated field.
func Templates(s string) ([]Template, error) {
	segs, err := scan(s)
	if err != nil {
		return nil, err
	}
	var out []Template
	for _, seg := range segs {
		if seg.tmpl != nil {
			out = append(out, *seg.tmpl)
		}
	}
	return out, nil
}

// Render renders the field (§4.6): strings as-is; numbers, booleans,
// objects and arrays as compact JSON; null is an error.
func (t *Text) Render(context map[string]any) (string, error) {
	var out strings.Builder
	for _, seg := range t.segs {
		if seg.tmpl == nil {
			out.WriteString(seg.literal)
			continue
		}
		v, err := seg.prog.Eval(context)
		if err != nil {
			return "", fmt.Errorf("${{%s}}: %w", seg.tmpl.Expr, err)
		}
		text, err := renderValue(v)
		if err != nil {
			return "", fmt.Errorf("${{%s}} %w", seg.tmpl.Expr, err)
		}
		out.WriteString(text)
	}
	return out.String(), nil
}

// RenderSession renders a resume_session field (§4.6). When the field is
// exactly one ${{ }} with nothing around it the value keeps its type: a
// string is the session ("" selects cmd), null is "", and any other type is
// an error. Otherwise it renders like any templated field.
func (t *Text) RenderSession(context map[string]any) (string, error) {
	if len(t.segs) != 1 || t.segs[0].tmpl == nil {
		return t.Render(context)
	}
	seg := t.segs[0]
	v, err := seg.prog.Eval(context)
	if err != nil {
		return "", fmt.Errorf("${{%s}}: %w", seg.tmpl.Expr, err)
	}
	switch v := v.(type) {
	case nil:
		return "", nil
	case string:
		return v, nil
	}
	return "", fmt.Errorf("${{%s}} is a %T, want a string or null", seg.tmpl.Expr, v)
}

func renderValue(v any) (string, error) {
	switch v := v.(type) {
	case nil:
		return "", fmt.Errorf(`is null (write ?? "" to render it as empty)`)
	case string:
		return v, nil
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return "", fmt.Errorf("cannot be rendered: %v", err)
	}
	return strings.TrimSuffix(buf.String(), "\n"), nil
}
