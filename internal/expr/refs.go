package expr

import (
	"strconv"

	"github.com/expr-lang/expr/ast"
)

// Ref is one read of the context in an expression, for `rail validate`'s
// reference checks (§9.3).
type Ref struct {
	Root string   // inputs, env, run, loop, stages, trigger or any other name
	Keys []string // the literal keys read below the root, outermost first
	// Dynamic is set when the access below Keys uses a non-literal index,
	// as in stages[expr].
	Dynamic bool
	// Column is the 1-based column (in runes) of the root in the expression.
	Column int
	// Guards are the stage ids X whose `"X" in stages` guards this read
	// inside the expression (Guard forms (b) and (c) of §9.4); "" for a
	// guard whose left side is not a string literal.
	Guards []string
}

type lister struct {
	names      nonRoots
	inner      map[ast.Node]bool // nodes that are the object of a member access
	candidates []ast.Node
}

func (l *lister) Visit(node *ast.Node) {
	switch n := (*node).(type) {
	case *ast.IdentifierNode:
		l.candidates = append(l.candidates, n)
	case *ast.ChainNode:
		l.inner[n.Node] = true
		l.candidates = append(l.candidates, n)
	case *ast.MemberNode:
		l.inner[n.Node] = true
		l.candidates = append(l.candidates, n)
	}
}

// ref flattens a member chain ending at a context root.
func (l *lister) ref(n ast.Node) (Ref, bool) {
	var props []ast.Node
	for {
		switch m := n.(type) {
		case *ast.ChainNode:
			n = m.Node
			continue
		case *ast.MemberNode:
			props = append(props, m.Property)
			n = m.Node
			continue
		case *ast.IdentifierNode:
			// $env, expr-lang's handle on the whole context, is listed as a
			// root of its own so that validate rejects it.
			if !l.names.isRoot(m) && m.Value != "$env" {
				return Ref{}, false
			}
			r := Ref{Root: m.Value, Column: m.Location().From + 1}
			for i := len(props) - 1; i >= 0; i-- {
				switch p := props[i].(type) {
				case *ast.StringNode:
					r.Keys = append(r.Keys, p.Value)
					continue
				case *ast.IntegerNode:
					r.Keys = append(r.Keys, strconv.Itoa(p.Value))
					continue
				}
				r.Dynamic = true
				break
			}
			return r, true
		}
		return Ref{}, false
	}
}
