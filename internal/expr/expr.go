// Package expr wraps expr-lang for rail's predicates and templates (spec
// §4): strict access to the context, Program.EvalBool for `if`, Text for
// `${{ }}`, and listing an expression's context references for validate.
// Validate compiles every expression once (Analyze, CompileText); the
// engine only evaluates what validate compiled.
package expr

import (
	"errors"
	"fmt"
	"reflect"
	"strconv"
	"strings"

	"github.com/expr-lang/expr"
	"github.com/expr-lang/expr/ast"
	"github.com/expr-lang/expr/checker"
	"github.com/expr-lang/expr/compiler"
	"github.com/expr-lang/expr/conf"
	"github.com/expr-lang/expr/file"
	"github.com/expr-lang/expr/parser"
	"github.com/expr-lang/expr/vm"
)

// keyFn is the function the strict-access patch inserts in front of every
// member access. Its name cannot be written by a pipeline author: it is not
// a valid identifier.
const keyFn = "$rail_key"

// Program is a compiled expression.
type Program struct {
	src  string
	prog *vm.Program
}

// parse is expr-lang's parser; a variable so that tests can count calls.
var parse = parser.ParseWithConfig

// compile compiles a parsed tree. It patches the tree in place.
func compile(src string, tree *parser.Tree, config *conf.Config) (*Program, error) {
	strictify(tree, config)
	if _, err := checker.Check(tree, config); err != nil {
		return nil, oneLine(err)
	}
	prog, err := compiler.Compile(tree, config)
	if err != nil {
		return nil, oneLine(err)
	}
	return &Program{src: src, prog: prog}, nil
}

func newConfig() *conf.Config {
	config := conf.CreateNew()
	expr.Optimize(false)(config)
	expr.Function(keyFn, strictKey)(config)
	// get(m, k) reads a missing key as nil, which strict access forbids.
	expr.DisableBuiltin("get")(config)
	for name := range config.Disabled { // as expr-lang's expr.Compile does
		delete(config.Builtins, name)
	}
	config.Check()
	return config
}

// Eval evaluates the program against the context.
func (p *Program) Eval(context map[string]any) (any, error) {
	v, err := expr.Run(p.prog, context)
	if err != nil {
		return nil, oneLine(err)
	}
	return v, nil
}

// EvalBool evaluates an `if` predicate (§4.5): it must yield a boolean.
func (p *Program) EvalBool(context map[string]any) (bool, error) {
	v, err := p.Eval(context)
	if err != nil {
		return false, err
	}
	b, ok := v.(bool)
	if !ok {
		return false, fmt.Errorf("must be a boolean, got %s", typeName(v))
	}
	return b, nil
}

func typeName(v any) string {
	switch v.(type) {
	case nil:
		return "null"
	case string:
		return "string"
	case bool:
		return "boolean"
	case int, int64, float64, float32, int32, uint, uint64:
		return "number"
	case []any:
		return "array"
	case map[string]any:
		return "object"
	}
	return fmt.Sprintf("%T", v)
}

// SourceError is an error at a known place in an expression's source.
type SourceError struct {
	Msg    string
	Offset int // 0-based rune offset in the source
	Line   int // 1-based line of the error within the source
	Column int // 1-based column (in runes) on the error's line
}

// Error ends with where the error is in the expression: "(column N)" on its
// first line, "(line L, column N)" on a later one. validate shows it when it
// cannot point at the error in the file (§9.5); run-time errors carry it too.
func (e *SourceError) Error() string {
	if e.Line > 1 {
		return fmt.Sprintf("%s (line %d, column %d)", e.Msg, e.Line, e.Column)
	}
	return fmt.Sprintf("%s (column %d)", e.Msg, e.Column)
}

// oneLine drops expr-lang's source snippet, keeping the message and, as a
// *SourceError, where the error is.
func oneLine(err error) error {
	var fe *file.Error
	if errors.As(err, &fe) {
		msg := fe.Message
		if fe.Prev != nil {
			msg = fe.Prev.Error()
		}
		if fe.Column >= 0 && fe.Line > 0 {
			return &SourceError{Msg: msg, Offset: fe.From, Line: fe.Line, Column: fe.Column + 1}
		}
		return errors.New(msg)
	}
	return errors.New(strings.ReplaceAll(err.Error(), "\n", " "))
}

// keyError is a strict-access failure raised at run time.
type keyError struct{ msg string }

func (e keyError) Error() string { return e.msg }

// strictKey(obj, key, path, optional) returns obj when obj[key] may be
// read: it errors when obj is a map without key, or when obj is null and
// the access is not optional (§4.4).
func strictKey(params ...any) (any, error) {
	obj, key, path, optional := params[0], params[1], params[2].(string), params[3].(bool)
	if obj == nil {
		if optional {
			return nil, nil
		}
		return nil, keyError{fmt.Sprintf("cannot read %s: %s is null", describeKey(key), path)}
	}
	v := reflect.ValueOf(obj)
	if v.Kind() != reflect.Map {
		return obj, nil
	}
	k, ok := key.(string)
	if !ok || v.Type().Key().Kind() != reflect.String {
		return obj, nil
	}
	if !v.MapIndex(reflect.ValueOf(k).Convert(v.Type().Key())).IsValid() {
		if path == "$env" {
			return nil, keyError{fmt.Sprintf("%q is not available here", k)}
		}
		return nil, keyError{fmt.Sprintf("%s has no key %q", path, k)}
	}
	return obj, nil
}

func describeKey(key any) string {
	if s, ok := key.(string); ok {
		return strconv.Quote(s)
	}
	return fmt.Sprint(key)
}

// strictify rewrites the tree so that every context root and every member
// access goes through strictKey:
//
//	stages.x   →   $rail_key($rail_key($env, "stages", "$env", false).stages, "x", "stages", false).x
//
// The member access itself is kept, so `?.` still short-circuits its chain
// on null.
func strictify(tree *parser.Tree, config *conf.Config) {
	ast.Walk(&tree.Node, &patcher{names: findNonRoots(tree, config)})
}

// nonRoots are the identifiers of an expression that are not context
// roots: calls of known functions and `let` variables.
type nonRoots struct {
	callees map[ast.Node]bool
	locals  map[string]bool
}

func findNonRoots(tree *parser.Tree, config *conf.Config) nonRoots {
	nr := nonRoots{callees: map[ast.Node]bool{}, locals: map[string]bool{}}
	ast.Walk(&tree.Node, collector{nr: nr, config: config})
	return nr
}

// isRoot reports whether id reads the context.
func (nr nonRoots) isRoot(id *ast.IdentifierNode) bool {
	return !nr.callees[id] && !nr.locals[id.Value] && id.Value != "$env"
}

type collector struct {
	nr     nonRoots
	config *conf.Config
}

func (c collector) Visit(node *ast.Node) {
	switch n := (*node).(type) {
	case *ast.CallNode:
		// An unknown (or disabled) function name is left as a root, so
		// that strict access reports it.
		if id, ok := n.Callee.(*ast.IdentifierNode); ok {
			_, fn := c.config.Functions[id.Value]
			_, builtin := c.config.Builtins[id.Value]
			if fn || builtin {
				c.nr.callees[id] = true
			}
		}
	case *ast.VariableDeclaratorNode:
		c.nr.locals[n.Name] = true
	}
}

type patcher struct {
	names nonRoots
}

func (p *patcher) Visit(node *ast.Node) {
	switch n := (*node).(type) {
	case *ast.IdentifierNode:
		if !p.names.isRoot(n) {
			return
		}
		env := &ast.IdentifierNode{Value: "$env"}
		prop := &ast.StringNode{Value: n.Value}
		member := &ast.MemberNode{Node: guard(env, prop, "$env", false, n.Location()), Property: prop}
		member.SetLocation(n.Location())
		ast.Patch(node, member)
	case *ast.MemberNode:
		if _, isPointer := n.Node.(*ast.PointerNode); isPointer {
			return // closure element access (`.k` inside filter/map)
		}
		n.Node = guard(n.Node, n.Property, pathOf(n.Node), n.Optional, n.Property.Location())
	}
}

// guard wraps obj in a strictKey call checking that obj[prop] may be read.
// loc is where a failure is reported: the key being read.
func guard(obj, prop ast.Node, path string, optional bool, loc file.Location) ast.Node {
	call := &ast.CallNode{
		Callee: &ast.IdentifierNode{Value: keyFn},
		Arguments: []ast.Node{
			obj, prop,
			&ast.StringNode{Value: path},
			&ast.BoolNode{Value: optional},
		},
	}
	call.SetLocation(loc)
	return call
}

// pathOf renders an already-patched object node back to its source path,
// e.g. stages.pick.output, for error messages.
func pathOf(n ast.Node) string {
	switch n := n.(type) {
	case *ast.CallNode:
		if id, ok := n.Callee.(*ast.IdentifierNode); ok && id.Value == keyFn {
			return pathOf(n.Arguments[0])
		}
	case *ast.MemberNode:
		base := pathOf(n.Node)
		prop, ok := n.Property.(*ast.StringNode)
		switch {
		case base == "$env" && ok:
			return prop.Value
		case ok && isIdent(prop.Value):
			return base + "." + prop.Value
		case ok:
			return base + "[" + strconv.Quote(prop.Value) + "]"
		}
		if i, ok := n.Property.(*ast.IntegerNode); ok {
			return fmt.Sprintf("%s[%d]", base, i.Value)
		}
		return base + "[…]"
	case *ast.IdentifierNode:
		return n.Value
	case *ast.ChainNode:
		return pathOf(n.Node)
	}
	return "value"
}

func isIdent(s string) bool {
	for i, r := range s {
		if !(r == '_' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || i > 0 && r >= '0' && r <= '9') {
			return false
		}
	}
	return s != ""
}
