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

// segment is a piece of a templated field: literal text, or an expression.
type segment struct {
	literal string
	tmpl    *Template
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

// Render renders a templated field (§4.6): strings as-is; numbers,
// booleans, objects and arrays as compact JSON; null is an error.
func Render(s string, context map[string]any) (string, error) {
	segs, err := scan(s)
	if err != nil {
		return "", err
	}
	var out strings.Builder
	for _, seg := range segs {
		if seg.tmpl == nil {
			out.WriteString(seg.literal)
			continue
		}
		v, err := Eval(seg.tmpl.Expr, context)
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
func RenderSession(s string, context map[string]any) (string, error) {
	segs, err := scan(s)
	if err != nil {
		return "", err
	}
	if len(segs) != 1 || segs[0].tmpl == nil {
		return Render(s, context)
	}
	t := segs[0].tmpl
	v, err := Eval(t.Expr, context)
	if err != nil {
		return "", fmt.Errorf("${{%s}}: %w", t.Expr, err)
	}
	switch v := v.(type) {
	case nil:
		return "", nil
	case string:
		return v, nil
	}
	return "", fmt.Errorf("${{%s}} is a %T, want a string or null", t.Expr, v)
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
