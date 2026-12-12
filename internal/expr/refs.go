package expr

import (
	"strconv"

	"github.com/expr-lang/expr/ast"
	"github.com/expr-lang/expr/parser"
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
}

// Refs lists every context reference in src, in source order.
func Refs(src string) ([]Ref, error) {
	tree, err := parser.Parse(src)
	if err != nil {
		return nil, oneLine(err)
	}
	skip := map[ast.Node]bool{}
	locals := map[string]bool{}
	ast.Walk(&tree.Node, collector{skip: skip, locals: locals})
	l := &lister{skip: skip, locals: locals, inner: map[ast.Node]bool{}}
	ast.Walk(&tree.Node, l)

	var refs []Ref
	for _, n := range l.candidates {
		if l.inner[n] {
			continue
		}
		if r, ok := l.ref(n); ok {
			refs = append(refs, r)
		}
	}
	// candidates are in post-order; source order is by column.
	for i := 1; i < len(refs); i++ {
		for j := i; j > 0 && refs[j].Column < refs[j-1].Column; j-- {
			refs[j], refs[j-1] = refs[j-1], refs[j]
		}
	}
	return refs, nil
}

type lister struct {
	skip       map[ast.Node]bool
	locals     map[string]bool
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

func (l *lister) isRoot(id *ast.IdentifierNode) bool {
	return !l.skip[id] && !l.locals[id.Value] && id.Value != "$env"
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
			if !l.isRoot(m) {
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
