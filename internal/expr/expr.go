// Package expr wraps expr-lang for rail's predicates and templates (spec
// §4): strict access to the context, EvalBool for `if`, Render for
// `${{ }}`, and listing an expression's context references for validate.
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

// Compile compiles src with the strict-access patch (spec §10.3).
func Compile(src string) (*Program, error) {
	config := newConfig()
	tree, err := parser.ParseWithConfig(src, config)
	if err != nil {
		return nil, oneLine(err)
	}
	strictify(tree)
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

// Eval compiles and evaluates src against the context.
func Eval(src string, context map[string]any) (any, error) {
	p, err := Compile(src)
	if err != nil {
		return nil, err
	}
	return p.Eval(context)
}

// EvalBool evaluates an `if` predicate (§4.5): it must yield a boolean.
func EvalBool(src string, context map[string]any) (bool, error) {
	v, err := Eval(src, context)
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

// oneLine drops expr-lang's source snippet, keeping the message and column.
func oneLine(err error) error {
	var fe *file.Error
	if errors.As(err, &fe) {
		msg := fe.Message
		if fe.Prev != nil {
			msg = fe.Prev.Error()
		}
		if fe.Column >= 0 && fe.Line > 0 {
			return fmt.Errorf("%s (column %d)", msg, fe.Column+1)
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
func strictify(tree *parser.Tree) {
	skip := map[ast.Node]bool{}
	locals := map[string]bool{}
	ast.Walk(&tree.Node, collector{skip: skip, locals: locals})
	ast.Walk(&tree.Node, &patcher{skip: skip, locals: locals})
}

// collector finds identifiers that are not context roots: function names
// and `let` variables.
type collector struct {
	skip   map[ast.Node]bool
	locals map[string]bool
}

func (c collector) Visit(node *ast.Node) {
	switch n := (*node).(type) {
	case *ast.CallNode:
		if id, ok := n.Callee.(*ast.IdentifierNode); ok {
			c.skip[id] = true
		}
	case *ast.VariableDeclaratorNode:
		c.locals[n.Name] = true
	}
}

type patcher struct {
	skip   map[ast.Node]bool
	locals map[string]bool
}

func (p *patcher) Visit(node *ast.Node) {
	switch n := (*node).(type) {
	case *ast.IdentifierNode:
		if p.skip[n] || p.locals[n.Value] || n.Value == "$env" {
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
