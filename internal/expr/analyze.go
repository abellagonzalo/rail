package expr

import (
	"sort"

	"github.com/expr-lang/expr/ast"
)

// Analysis is what `rail validate` needs to know about one expression
// (§9.3, §9.4).
type Analysis struct {
	// Refs is every context reference, in source order.
	Refs []Ref
	// Tests is every `<x> in stages` membership test, in source order.
	Tests []MembershipTest
	// TopGuards are the stage ids X for which `"X" in stages` is a
	// top-level && conjunct of the whole expression (Guard form (a)); ""
	// for a conjunct whose left side is not a string literal.
	TopGuards []string
	// Program is the expression, compiled.
	Program *Program
}

// MembershipTest is one `<x> in stages` test.
type MembershipTest struct {
	Stage   string // the stage id when Literal
	Literal bool   // the left side is a string literal
	Column  int    // 1-based column (in runes) of the left side
}

// Analyze lists src's context references, each with the stage ids that
// guard it inside the expression (Guard forms (b) and (c) of §9.4), its
// membership tests and its top-level guards, and compiles it. Validate
// thus parses and compiles each expression once.
func Analyze(src string) (*Analysis, error) {
	config := newConfig()
	tree, err := parse(src, config)
	if err != nil {
		return nil, oneLine(err)
	}
	l := &lister{names: findNonRoots(tree, config), inner: map[ast.Node]bool{}}
	ast.Walk(&tree.Node, l)

	g := &guarder{names: l.names, guards: map[ast.Node][]string{}}
	g.walk(tree.Node, nil)

	a := &Analysis{Tests: g.tests}
	for _, n := range l.candidates {
		if l.inner[n] {
			continue
		}
		if r, ok := l.ref(n); ok {
			r.Guards = g.guards[n]
			a.Refs = append(a.Refs, r)
		}
	}
	sort.SliceStable(a.Refs, func(i, j int) bool { return a.Refs[i].Column < a.Refs[j].Column })
	sort.SliceStable(a.Tests, func(i, j int) bool { return a.Tests[i].Column < a.Tests[j].Column })
	for _, c := range conjuncts(tree.Node) {
		if id, ok := g.guardOf(c); ok {
			a.TopGuards = append(a.TopGuards, id)
		}
	}
	// compile's checks run last: they patch the tree analyzed above.
	p, err := compile(src, tree, config)
	if err != nil {
		return nil, err
	}
	a.Program = p
	return a, nil
}

func isAnd(n ast.Node) (*ast.BinaryNode, bool) {
	b, ok := n.(*ast.BinaryNode)
	return b, ok && (b.Operator == "&&" || b.Operator == "and")
}

// conjuncts flattens an && chain into its operands, left to right.
func conjuncts(n ast.Node) []ast.Node {
	if b, ok := isAnd(n); ok {
		return append(conjuncts(b.Left), conjuncts(b.Right)...)
	}
	return []ast.Node{n}
}

type guarder struct {
	names  nonRoots
	guards map[ast.Node][]string // reference node → guarding stage ids
	tests  []MembershipTest
}

// guardOf reports whether n is exactly `<x> in stages`, and the stage id
// x names: "" when x is not a string literal. Such a guard names no stage
// and is an invalid-guard, but it still marks the reads its author meant
// to protect (§9.4).
func (g *guarder) guardOf(n ast.Node) (string, bool) {
	b, ok := n.(*ast.BinaryNode)
	if !ok || b.Operator != "in" || !g.isStages(b.Right) {
		return "", false
	}
	if s, ok := b.Left.(*ast.StringNode); ok {
		return s.Value, true
	}
	return "", true
}

func (g *guarder) isStages(n ast.Node) bool {
	id, ok := n.(*ast.IdentifierNode)
	return ok && id.Value == "stages" && g.names.isRoot(id)
}

// walk records the guards in force at every node below n.
func (g *guarder) walk(n ast.Node, guards []string) {
	if n == nil {
		return
	}
	g.guards[n] = guards
	switch n := n.(type) {
	case *ast.BinaryNode:
		if _, ok := isAnd(n); ok {
			var acc []string
			acc = append(acc, guards...)
			for _, op := range conjuncts(n) {
				g.walk(op, acc)
				if id, ok := g.guardOf(op); ok {
					acc = append(append([]string(nil), acc...), id)
				}
			}
			return
		}
		if n.Operator == "in" && g.isStages(n.Right) {
			t := MembershipTest{Column: leftmost(n.Left).Location().From + 1}
			if s, ok := n.Left.(*ast.StringNode); ok {
				t.Stage, t.Literal = s.Value, true
			}
			g.tests = append(g.tests, t)
		}
		g.walk(n.Left, guards)
		g.walk(n.Right, guards)
	case *ast.ConditionalNode:
		g.walk(n.Cond, guards)
		if id, ok := g.guardOf(n.Cond); ok {
			g.walk(n.Exp1, append(append([]string(nil), guards...), id))
		} else {
			g.walk(n.Exp1, guards)
		}
		g.walk(n.Exp2, guards)
	case *ast.UnaryNode:
		g.walk(n.Node, guards)
	case *ast.ChainNode:
		g.walk(n.Node, guards)
	case *ast.MemberNode:
		g.walk(n.Node, guards)
		g.walk(n.Property, guards)
	case *ast.SliceNode:
		g.walk(n.Node, guards)
		g.walk(n.From, guards)
		g.walk(n.To, guards)
	case *ast.CallNode:
		g.walk(n.Callee, guards)
		for _, a := range n.Arguments {
			g.walk(a, guards)
		}
	case *ast.BuiltinNode:
		for _, a := range n.Arguments {
			g.walk(a, guards)
		}
	case *ast.PredicateNode:
		g.walk(n.Node, guards)
	case *ast.VariableDeclaratorNode:
		g.walk(n.Value, guards)
		g.walk(n.Expr, guards)
	case *ast.SequenceNode:
		for _, x := range n.Nodes {
			g.walk(x, guards)
		}
	case *ast.ArrayNode:
		for _, x := range n.Nodes {
			g.walk(x, guards)
		}
	case *ast.MapNode:
		for _, x := range n.Pairs {
			g.walk(x, guards)
		}
	case *ast.PairNode:
		g.walk(n.Key, guards)
		g.walk(n.Value, guards)
	}
}

// leftmost is the node a member chain starts at, for its column.
func leftmost(n ast.Node) ast.Node {
	for {
		switch m := n.(type) {
		case *ast.ChainNode:
			n = m.Node
		case *ast.MemberNode:
			n = m.Node
		default:
			return n
		}
	}
}
