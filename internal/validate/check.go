package validate

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strings"

	"github.com/santhosh-tekuri/jsonschema/v6"
	"golang.org/x/text/language"
	"golang.org/x/text/message"

	"github.com/abellagonzalo/rail/internal/expr"
	"github.com/abellagonzalo/rail/internal/pipeline"
	"github.com/abellagonzalo/rail/internal/selector"
)

// scope is the stage list a stage sits in.
type scope int

const (
	top scope = iota
	body
	loopOnError
	loopOnNeedsHuman
	loopFinally
	pipeOnError
	pipeOnNeedsHuman
	pipeFinally
)

func (s scope) inLoop() bool { return s >= body && s <= loopFinally }

// hasTrigger: `trigger` is available in on_error / on_needs_human at both
// levels (§4.1).
func (s scope) hasTrigger() bool {
	return s == loopOnError || s == loopOnNeedsHuman || s == pipeOnError || s == pipeOnNeedsHuman
}

// place is where a stage sits: its list and its index in that list.
type place struct {
	scope scope
	index int
}

type presence int

const (
	never presence = iota
	maybe
	always
)

var (
	resultKeys  = []string{"status", "message", "output", "session_id", "reason"}
	triggerKeys = append(append([]string(nil), resultKeys...), "stage_id")
	runKeys     = []string{"status", "message"}
	loopKeys    = []string{"id", "iteration", "completed_count"}
)

type checker struct {
	p      *pipeline.Pipeline
	errs   pipeline.Errors
	places map[string]place // stage id → where it sits; the first wins
	loop   int              // the loop's index at the top level, or -1
	inputs map[string]bool
}

func (c *checker) fail(p pipeline.Pos, code, path, format string, args ...any) {
	c.errs = append(c.errs, pipeline.Error{Pos: p, Code: code, Path: path, Message: fmt.Sprintf(format, args...)})
}

func (c *checker) check() {
	c.places = map[string]place{}
	c.loop = -1
	c.inputs = map[string]bool{}
	for _, in := range c.p.Inputs {
		c.inputs[in.Name] = true
	}
	names := make([]string, 0, len(c.p.Agents))
	for name := range c.p.Agents {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		c.profile(c.p.Agents[name])
	}

	lists := c.lists()
	for _, l := range lists {
		for i, s := range l.stages {
			if _, dup := c.places[s.ID]; !dup && s.ID != "" {
				c.places[s.ID] = place{l.scope, i}
			}
			if l.scope == top && s.Type == pipeline.TypeLoop && c.loop < 0 {
				c.loop = i
			}
		}
	}
	for _, l := range lists {
		for i := range l.stages {
			c.stage(&l.stages[i], place{l.scope, i})
		}
	}
}

type stageList struct {
	scope  scope
	stages []pipeline.Stage
}

// lists is every stage list of the pipeline with its scope. Only the
// first top-level loop gives the loop scopes; a stray loop is already a
// loop-placement error and its lists are checked as top-level ones.
func (c *checker) lists() []stageList {
	out := []stageList{{top, c.p.Stages}}
	hook := func(h *pipeline.Hook, sc scope) {
		if h != nil {
			out = append(out, stageList{sc, h.Stages})
		}
	}
	for _, s := range c.p.Stages {
		if s.Type == pipeline.TypeLoop {
			out = append(out, stageList{body, s.Stages})
			hook(s.OnError, loopOnError)
			hook(s.OnNeedsHuman, loopOnNeedsHuman)
			hook(s.Finally, loopFinally)
			break
		}
	}
	hook(c.p.OnError, pipeOnError)
	hook(c.p.OnNeedsHuman, pipeOnNeedsHuman)
	hook(c.p.Finally, pipeFinally)
	return out
}

// profile compiles a profile's selectors and fatal patterns (§9.2).
func (c *checker) profile(p *pipeline.AgentProfile) {
	if p == nil {
		return
	}
	for _, sel := range []struct{ key, src string }{
		{"extract_path", p.ExtractPath}, {"session_id_path", p.SessionIDPath},
		{"error_if", p.ErrorIf}, {"error_message_path", p.ErrorMessagePath},
	} {
		f, ok := p.Fields[sel.key]
		if !ok {
			continue
		}
		if _, err := selector.Compile(sel.src); err != nil {
			c.fail(f.At(0), "selector-syntax", f.Path, "%s does not compile: %v", sel.key, err)
		}
	}
	for i, re := range p.FatalPatterns {
		f := p.Fields[fmt.Sprintf("fatal_patterns[%d]", i)]
		if _, err := regexp.Compile(re); err != nil {
			c.fail(f.At(0), "regex-syntax", f.Path, "fatal pattern does not compile: %v", err)
		}
	}
}

// templatedFields are the fields that hold ${{ }} (§4.6), in a stable order.
func templatedFields(s *pipeline.Stage) []string {
	keys := []string{}
	for _, k := range []string{"run", "prompt", "cwd", "resume_session", "message"} {
		if _, ok := s.Fields[k]; ok {
			keys = append(keys, k)
		}
	}
	var env []string
	for k := range s.Fields {
		if strings.HasPrefix(k, "env.") {
			env = append(env, k)
		}
	}
	sort.Strings(env)
	return append(keys, env...)
}

// fieldValue is the value of one of templatedFields.
func fieldValue(s *pipeline.Stage, key string) string {
	switch key {
	case "run":
		return s.Run
	case "prompt":
		return s.Prompt
	case "cwd":
		return s.Cwd
	case "resume_session":
		return s.ResumeSession
	case "message":
		return s.Message
	}
	return s.Env[strings.TrimPrefix(key, "env.")]
}

func (c *checker) stage(s *pipeline.Stage, at place) {
	if f, ok := s.Fields["output_schema"]; ok && s.OutputSchema != nil {
		if err := checkSchema(s.OutputSchema); err != nil {
			c.fail(f.Pos, "invalid-output-schema", f.Path, "output_schema is not valid JSON Schema (Draft 2020-12): %v", err)
		}
	}

	// Guard form (a): the stage's own `if` guards all of its templates.
	var guards []string
	if f, ok := s.Fields["if"]; ok && !strings.Contains(s.If, "${{") {
		if a := c.compile(s.If, f, 0, "if"); a != nil {
			guards = a.Conjuncts
			c.refs(a, f, 0, s.If, at, nil)
		}
	}
	for _, key := range templatedFields(s) {
		f := s.Fields[key]
		value := fieldValue(s, key)
		tmpls, err := expr.Templates(value)
		if err != nil {
			c.fail(f.At(0), "expr-syntax", f.Path, "%v", err)
			continue
		}
		for _, t := range tmpls {
			if a := c.compile(t.Expr, f, t.Offset, "${{ }}"); a != nil {
				c.refs(a, f, t.Offset, t.Expr, at, guards)
			}
		}
	}
}

// compile compiles one expression found at byte offset off of field f.
func (c *checker) compile(src string, f pipeline.Field, off int, what string) *expr.Analysis {
	if _, err := expr.Compile(src); err != nil {
		c.fail(f.At(off), "expr-syntax", f.Path, "%s does not compile: %v", what, err)
		return nil
	}
	a, err := expr.Analyze(src)
	if err != nil {
		c.fail(f.At(off), "expr-syntax", f.Path, "%s does not compile: %v", what, err)
		return nil
	}
	return a
}

// refs checks an expression's references (§9.3) and stage reads (§9.4).
// guards are the stage ids guarded by the stage's own `if`.
func (c *checker) refs(a *expr.Analysis, f pipeline.Field, off int, src string, at place, guards []string) {
	posOf := func(col int) pipeline.Pos {
		r := []rune(src)
		if col-1 > len(r) {
			col = len(r) + 1
		}
		return f.At(off + len(string(r[:col-1])))
	}
	for _, t := range a.Tests {
		if !t.Literal {
			c.fail(posOf(t.Column), "invalid-guard", f.Path, "the left side of in stages must be a string literal naming a stage")
		} else if _, ok := c.places[t.Stage]; !ok {
			c.fail(posOf(t.Column), "invalid-guard", f.Path, "%q in stages names no stage", t.Stage)
		}
	}
	for _, r := range a.Refs {
		p := posOf(r.Column)
		fail := func(code, format string, args ...any) { c.fail(p, code, f.Path, format, args...) }
		keyOK := func(root string, allowed []string) {
			switch {
			case len(r.Keys) > 0 && !contains(allowed, r.Keys[0]):
				fail("unknown-key", "%s has no key %q (allowed: %s)", root, r.Keys[0], strings.Join(allowed, ", "))
			case len(r.Keys) == 0 && r.Dynamic:
				fail("unknown-key", "%s needs a literal key", root)
			}
		}
		switch r.Root {
		case "env":
		case "inputs":
			switch {
			case len(r.Keys) > 0 && !c.inputs[r.Keys[0]]:
				fail("undeclared-input", "input %q is not declared", r.Keys[0])
			case len(r.Keys) == 0 && r.Dynamic:
				fail("undeclared-input", "inputs needs a literal input name")
			}
		case "run":
			keyOK("run", runKeys)
		case "loop":
			if !at.scope.inLoop() {
				fail("unknown-root", "loop is only available in the loop body and loop hooks")
				continue
			}
			keyOK("loop", loopKeys)
		case "trigger":
			if !at.scope.hasTrigger() {
				fail("unknown-root", "trigger is only available in on_error and on_needs_human")
				continue
			}
			keyOK("trigger", triggerKeys)
		case "stages":
			c.stageRead(r, at, append(append([]string(nil), guards...), r.Guards...), fail)
		default:
			fail("unknown-root", "unknown root %q (allowed: inputs, env, run, loop, stages, trigger)", r.Root)
		}
	}
}

func (c *checker) stageRead(r expr.Ref, at place, guards []string, fail func(code, format string, args ...any)) {
	if len(r.Keys) == 0 {
		if r.Dynamic {
			fail("dynamic-stage-index", "stages[...] needs a string literal stage id")
		}
		return
	}
	id := r.Keys[0]
	to, ok := c.places[id]
	if !ok {
		fail("unknown-stage", "no stage has id %q", id)
		return
	}
	switch {
	case len(r.Keys) > 1 && !contains(resultKeys, r.Keys[1]):
		fail("unknown-key", "stages.%s has no key %q (allowed: %s)", id, r.Keys[1], strings.Join(resultKeys, ", "))
	case len(r.Keys) == 1 && r.Dynamic:
		fail("unknown-key", "stages.%s needs a literal key", id)
	}
	switch c.presence(at, to) {
	case never:
		fail("stage-never-present", "stages.%s is never present here", id)
	case maybe:
		if !contains(guards, id) {
			fail("unguarded-maybe-present", "stages.%s may not have run here; guard the read with %q in stages", id, id)
		}
	}
}

// presence classifies a read from `from` of the stage at `to`, purely by
// position (§9.4).
func (c *checker) presence(from, to place) presence {
	if from.scope == to.scope {
		if to.index < from.index {
			return always
		}
		return never
	}
	switch to.scope {
	case top:
		switch {
		case from.scope.inLoop():
			if to.index < c.loop {
				return always
			}
		case from.scope >= pipeOnError:
			return maybe
		}
	case body:
		if from.scope == loopOnError || from.scope == loopOnNeedsHuman || from.scope == loopFinally {
			return maybe
		}
	case loopOnError, loopOnNeedsHuman:
		if from.scope == loopFinally {
			return maybe
		}
	case pipeOnError, pipeOnNeedsHuman:
		if from.scope == pipeFinally {
			return maybe
		}
	}
	return never
}

// checkSchema compiles an output_schema as Draft 2020-12, which checks it
// against the metaschema.
func checkSchema(schema map[string]any) error {
	raw, err := json.Marshal(schema)
	if err != nil {
		return err
	}
	doc, err := jsonschema.UnmarshalJSON(bytes.NewReader(raw))
	if err != nil {
		return err
	}
	comp := jsonschema.NewCompiler()
	comp.DefaultDraft(jsonschema.Draft2020)
	if err := comp.AddResource("output_schema.json", doc); err != nil {
		return err
	}
	_, err = comp.Compile("output_schema.json")
	var se *jsonschema.SchemaValidationError
	if errors.As(err, &se) {
		var ve *jsonschema.ValidationError
		if errors.As(se.Err, &ve) {
			var problems []string
			leaves(ve, &problems)
			sort.Strings(problems)
			return errors.New(strings.Join(problems, "; "))
		}
	}
	if err != nil {
		return oneLine(err)
	}
	return nil
}

// leaves lists the innermost causes of a validation error, as
// "<instance path>: <message>".
func leaves(ve *jsonschema.ValidationError, out *[]string) {
	if len(ve.Causes) == 0 {
		loc := "/" + strings.Join(ve.InstanceLocation, "/")
		*out = append(*out, loc+": "+ve.ErrorKind.LocalizedString(printer))
		return
	}
	for _, c := range ve.Causes {
		leaves(c, out)
	}
}

var printer = message.NewPrinter(language.English)

func oneLine(err error) error {
	return fmt.Errorf("%s", strings.Join(strings.Fields(err.Error()), " "))
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}
