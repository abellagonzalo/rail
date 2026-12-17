package validate

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"sort"
	"strings"

	"github.com/santhosh-tekuri/jsonschema/v6"

	"github.com/abellagonzalo/rail/internal/expr"
	"github.com/abellagonzalo/rail/internal/pipeline"
	"github.com/abellagonzalo/rail/internal/selector"
)

// hasTrigger: `trigger` is available in on_error / on_needs_human at both
// levels (§4.1).
func hasTrigger(w pipeline.Placement) bool {
	switch w {
	case pipeline.PlaceLoopOnError, pipeline.PlaceLoopOnNeedsHuman, pipeline.PlacePipelineOnError, pipeline.PlacePipelineOnNeedsHuman:
		return true
	}
	return false
}

// place is where a stage sits: its list and its index in that list.
type place struct {
	where pipeline.Placement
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
	errs   *pipeline.ErrorSet // decoding's errors, added to
	places map[string]place   // stage id → where it sits; the first wins
	loop   int                // the loop's index at the top level, or -1
	inputs map[string]bool
}

// failUnkeyed reports an error that is not about one field: there may be several
// in one field, one per expression or reference.
func (c *checker) failUnkeyed(p pipeline.Pos, code, path, format string, args ...any) {
	c.errs.AddUnkeyed(pipeline.Error{Pos: p, Code: code, Path: path, Message: fmt.Sprintf(format, args...)})
}

// failField reports, at p, an error about the whole field f.
func (c *checker) failField(f pipeline.Field, p pipeline.Pos, code, format string, args ...any) {
	c.errs.Add(f, pipeline.Error{Pos: p, Code: code, Path: f.Path, Message: fmt.Sprintf(format, args...)})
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
				c.places[s.ID] = place{l.where, i}
			}
			if l.where == pipeline.PlaceTop && s.Type == pipeline.TypeLoop && c.loop < 0 {
				c.loop = i
			}
		}
	}
	for _, l := range lists {
		for i := range l.stages {
			c.stage(&l.stages[i], place{l.where, i})
		}
	}
}

type stageList struct {
	where  pipeline.Placement
	stages []pipeline.Stage
}

// lists is every stage list of the pipeline with where it sits. Only the
// first top-level loop gives the loop places; a stray loop is already a
// loop-placement error and its lists are checked as top-level ones.
func (c *checker) lists() []stageList {
	out := []stageList{{pipeline.PlaceTop, c.p.Stages}}
	hook := func(h *pipeline.Hook, w pipeline.Placement) {
		if h != nil {
			out = append(out, stageList{w, h.Stages})
		}
	}
	for _, s := range c.p.Stages {
		if s.Type == pipeline.TypeLoop {
			out = append(out, stageList{pipeline.PlaceLoopBody, s.Stages})
			hook(s.OnError, pipeline.PlaceLoopOnError)
			hook(s.OnNeedsHuman, pipeline.PlaceLoopOnNeedsHuman)
			hook(s.Finally, pipeline.PlaceLoopFinally)
			break
		}
	}
	hook(c.p.OnError, pipeline.PlacePipelineOnError)
	hook(c.p.OnNeedsHuman, pipeline.PlacePipelineOnNeedsHuman)
	hook(c.p.Finally, pipeline.PlacePipelineFinally)
	return out
}

// profile compiles a profile's selectors and fatal patterns (§9.2). A field
// already in error (template-not-allowed, wrong-type) is not compiled.
func (c *checker) profile(p *pipeline.AgentProfile) {
	if p == nil {
		return
	}
	for _, sel := range []struct{ key, src string }{
		{"extract_path", p.ExtractPath}, {"session_id_path", p.SessionIDPath},
		{"error_if", p.ErrorIf}, {"error_message_path", p.ErrorMessagePath},
	} {
		f, ok := p.Fields[sel.key]
		if !ok || c.errs.InError(f) {
			continue
		}
		if _, err := selector.Compile(sel.src); err != nil {
			c.failField(f, f.At(0), "selector-syntax", "%s does not compile: %v", sel.key, err)
		}
	}
	for _, f := range p.FatalPatterns {
		if c.errs.InError(f) {
			continue
		}
		if _, err := regexp.Compile(f.Value); err != nil {
			c.failField(f, f.At(0), "regex-syntax", "fatal pattern does not compile: %v", err)
		}
	}
}

// templatedFields are a stage's templated fields (§4.6), in a stable order.
func templatedFields(s *pipeline.Stage) []pipeline.Field {
	var out []pipeline.Field
	for _, k := range pipeline.TemplatedKeys {
		if f, ok := s.Fields[k]; ok {
			out = append(out, f)
		}
	}
	for _, k := range slices.Sorted(maps.Keys(s.EnvFields)) {
		out = append(out, s.EnvFields[k])
	}
	return out
}

func (c *checker) stage(s *pipeline.Stage, at place) {
	if f, ok := s.Fields["output_schema"]; ok && s.OutputSchema != nil {
		if err := checkSchema(s.OutputSchema); err != nil {
			c.failField(f, f.Pos, "invalid-output-schema", "output_schema is not valid JSON Schema (Draft 2020-12): %v", err)
		}
	}

	// Guard form (a): the stage's own `if` guards all of its templates. An
	// `if` already in error (wrong-type, template-not-allowed) is not
	// compiled.
	var ifGuards []string
	if f, ok := s.Fields["if"]; ok && !c.errs.InError(f) {
		if a := c.compile(s.If, f, 0, "if"); a != nil {
			ifGuards = a.TopGuards
			c.refs(a, f, 0, s.If, at, nil)
		}
	}
	for _, f := range templatedFields(s) {
		if c.errs.InError(f) {
			continue
		}
		tmpls, err := expr.Templates(f.Value)
		if err != nil {
			c.failUnkeyed(f.At(0), "expr-syntax", f.Path, "%v", err)
			continue
		}
		for _, t := range tmpls {
			if a := c.compile(t.Expr, f, t.Offset, "${{ }}"); a != nil {
				c.refs(a, f, t.Offset, t.Expr, at, ifGuards)
			}
		}
	}
}

// compile analyzes and compiles one expression found at byte offset off of field f.
func (c *checker) compile(src string, f pipeline.Field, off int, what string) *expr.Analysis {
	a, err := expr.Analyze(src)
	if err != nil {
		// Point at the error itself when its place in the file is exact.
		var se *expr.SourceError
		if errors.As(err, &se) {
			if p, ok := f.Exact(off + runeOffset(src, se.Offset)); ok {
				c.failUnkeyed(p, "expr-syntax", f.Path, "%s does not compile: %s", what, se.Msg)
				return nil
			}
		}
		c.failUnkeyed(f.At(off), "expr-syntax", f.Path, "%s does not compile: %v", what, err)
		return nil
	}
	return a
}

// runeOffset is the byte offset of the i-th rune of src, clamped to its end.
func runeOffset(src string, i int) int {
	r := []rune(src)
	i = max(0, min(i, len(r)))
	return len(string(r[:i]))
}

// refs checks an expression's references (§9.3) and stage reads (§9.4).
// ifGuards are the stage ids guarded by the stage's own `if`.
func (c *checker) refs(a *expr.Analysis, f pipeline.Field, off int, src string, at place, ifGuards []string) {
	posOf := func(col int) pipeline.Pos { return f.At(off + runeOffset(src, col-1)) }
	for _, t := range a.Tests {
		if !t.Literal {
			c.failUnkeyed(posOf(t.Column), "invalid-guard", f.Path, "the left side of in stages must be a string literal naming a stage")
		} else if _, ok := c.places[t.Stage]; !ok {
			c.failUnkeyed(posOf(t.Column), "invalid-guard", f.Path, "%q in stages names no stage", t.Stage)
		}
	}
	for _, r := range a.Refs {
		p := posOf(r.Column)
		fail := func(code, format string, args ...any) { c.failUnkeyed(p, code, f.Path, format, args...) }
		keyOK := func(root string, allowed []string) {
			switch {
			case len(r.Keys) > 0 && !slices.Contains(allowed, r.Keys[0]):
				fail("unknown-key", "%s has no key %q (allowed: %s)", root, r.Keys[0], strings.Join(allowed, ", "))
			case dynamicAt(r, 0):
				fail("unknown-key", "%s", needsLiteral(root, "key"))
			}
		}
		switch r.Root {
		case "env":
		case "inputs":
			switch {
			case len(r.Keys) > 0 && !c.inputs[r.Keys[0]]:
				fail("undeclared-input", "input %q is not declared", r.Keys[0])
			case dynamicAt(r, 0):
				fail("undeclared-input", "%s", needsLiteral("inputs", "input name"))
			}
		case "run":
			keyOK("run", runKeys)
		case "loop":
			if !at.where.InLoop() {
				fail("unknown-root", "loop is only available in the loop body and loop hooks")
				continue
			}
			keyOK("loop", loopKeys)
		case "trigger":
			if !hasTrigger(at.where) {
				fail("unknown-root", "trigger is only available in on_error and on_needs_human")
				continue
			}
			keyOK("trigger", triggerKeys)
		case "stages":
			c.stageRead(r, at, ifGuards, fail)
		default: // $env included: it would bypass every check
			fail("unknown-root", "unknown root %q (allowed: inputs, env, run, loop, stages, trigger)", r.Root)
		}
	}
}

// dynamicAt reports whether r has exactly depth literal keys followed by
// a non-literal index, as in inputs[x] (depth 0) or stages.build[x]
// (depth 1).
func dynamicAt(r expr.Ref, depth int) bool {
	return len(r.Keys) == depth && r.Dynamic
}

// needsLiteral is the message for a read whose index after prefix is not a
// string literal; what names the missing literal ("key", "input name", ...).
func needsLiteral(prefix, what string) string {
	return prefix + "[...] needs a string literal " + what
}

// stageRead checks one read of stages. ifGuards are the stage ids guarded
// by the stage's own `if` (form (a) applied to a template); r.Guards are
// those guarding the read inside its own expression.
func (c *checker) stageRead(r expr.Ref, at place, ifGuards []string, fail func(code, format string, args ...any)) {
	if dynamicAt(r, 0) {
		fail("dynamic-stage-index", "%s", needsLiteral("stages", "stage id"))
		return
	}
	if len(r.Keys) == 0 {
		return
	}
	id := r.Keys[0]
	to, ok := c.places[id]
	if !ok {
		fail("unknown-stage", "no stage has id %q", id)
		return
	}
	switch {
	case len(r.Keys) > 1 && !slices.Contains(resultKeys, r.Keys[1]):
		fail("unknown-key", "stages.%s has no key %q (allowed: %s)", id, r.Keys[1], strings.Join(resultKeys, ", "))
	case dynamicAt(r, 1):
		fail("unknown-key", "%s", needsLiteral("stages."+id, "key"))
	}
	switch c.presence(at, to) {
	case never:
		fail("stage-never-present", "stages.%s is never present here", id)
	case maybe:
		// A guard in the read's own expression that names no stage is
		// already an invalid-guard; the read it was meant to protect is
		// not reported again. A stage's templates are still checked when
		// its `if` holds such a guard (§9.5).
		guardNamesNoStage := slices.ContainsFunc(r.Guards, func(g string) bool { _, ok := c.places[g]; return !ok })
		if !slices.Contains(ifGuards, id) && !slices.Contains(r.Guards, id) && !guardNamesNoStage {
			fail("unguarded-maybe-present", "stages.%s may not have run here; guard the read with %q in stages", id, id)
		}
	}
}

// presence classifies a read from `from` of the stage at `to`, purely by
// position (§9.4).
func (c *checker) presence(from, to place) presence {
	if from.where == to.where {
		if to.index < from.index {
			return always
		}
		return never
	}
	switch to.where {
	case pipeline.PlaceTop:
		switch {
		case from.where.InLoop():
			if to.index < c.loop {
				return always
			}
		case from.where.InPipelineHook():
			return maybe
		}
	case pipeline.PlaceLoopBody:
		if from.where.InLoopHook() {
			return maybe
		}
	case pipeline.PlaceLoopOnError, pipeline.PlaceLoopOnNeedsHuman:
		if from.where == pipeline.PlaceLoopFinally {
			return maybe
		}
	case pipeline.PlacePipelineOnError, pipeline.PlacePipelineOnNeedsHuman:
		if from.where == pipeline.PlacePipelineFinally {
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
		// A leaf reads "at '<instance path>': <message>".
		msg := strings.TrimPrefix(ve.Error(), "at ")
		if loc, rest, ok := strings.Cut(msg, ": "); ok {
			msg = strings.Trim(loc, "'") + ": " + rest
		}
		*out = append(*out, msg)
		return
	}
	for _, c := range ve.Causes {
		leaves(c, out)
	}
}

func oneLine(err error) error {
	return fmt.Errorf("%s", strings.Join(strings.Fields(err.Error()), " "))
}
