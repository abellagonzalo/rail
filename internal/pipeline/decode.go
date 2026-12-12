package pipeline

import (
	"fmt"
	"math"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"go.yaml.in/yaml/v3"
)

// Error is one problem found while decoding, at a position in the file.
type Error struct {
	Pos
	Code    string // a stable code from spec §9.5
	Path    string // YAML path, e.g. stages[1].run
	Message string
}

// Errors is every problem found in a file, sorted by position then code.
type Errors []Error

func (es Errors) Error() string {
	msgs := make([]string, len(es))
	for i, e := range es {
		msgs[i] = fmt.Sprintf("%d:%d: %s [%s]", e.Line, e.Column, e.Message, e.Code)
	}
	return strings.Join(msgs, "\n")
}

// Decode strictly decodes a pipeline file. Unknown keys, wrong types and
// missing required fields are errors; all of them are reported at once.
func Decode(src []byte) (*Pipeline, Errors) {
	var doc yaml.Node
	if err := yaml.Unmarshal(src, &doc); err != nil {
		return nil, Errors{syntaxError(err)}
	}
	d := &decoder{}
	p := &Pipeline{}
	if len(doc.Content) == 0 {
		d.fail(Pos{1, 1}, "wrong-type", "", "the pipeline must be a mapping")
	} else {
		d.pipeline(doc.Content[0], p)
	}
	if len(d.errs) > 0 {
		sort.SliceStable(d.errs, func(i, j int) bool {
			a, b := d.errs[i], d.errs[j]
			if a.Line != b.Line {
				return a.Line < b.Line
			}
			if a.Column != b.Column {
				return a.Column < b.Column
			}
			return a.Code < b.Code
		})
		return nil, d.errs
	}
	return p, nil
}

var syntaxLine = regexp.MustCompile(`^yaml: line (\d+): `)

func syntaxError(err error) Error {
	msg := err.Error()
	e := Error{Pos: Pos{1, 1}, Code: "yaml-syntax", Message: strings.TrimPrefix(msg, "yaml: ")}
	if m := syntaxLine.FindStringSubmatch(msg); m != nil {
		e.Line, _ = strconv.Atoi(m[1])
		e.Message = msg[len(m[0]):]
	}
	return e
}

type decoder struct {
	errs  Errors
	ids   map[string]bool
	loops int // loops seen so far
}

// where is the place a stage list sits in, for the placement rules of §5.5.
type where int

const (
	atTop          where = iota // the top-level stage list
	inBody                      // the loop body
	inLoopHook                  // the loop's on_error / on_needs_human
	inLoopFinally               // the loop's finally
	inPipelineHook              // any pipeline hook
)

func pos(n *yaml.Node) Pos { return Pos{n.Line, n.Column} }

func (d *decoder) fail(p Pos, code, path, format string, args ...any) {
	d.errs = append(d.errs, Error{Pos: p, Code: code, Path: path, Message: fmt.Sprintf(format, args...)})
}

// fields checks n is a mapping with only the allowed keys and returns the
// value node of each key present.
func (d *decoder) fields(n *yaml.Node, path, what string, allowed ...string) (map[string]*yaml.Node, bool) {
	if n.Kind != yaml.MappingNode {
		d.fail(pos(n), "wrong-type", path, "%s must be a mapping", what)
		return nil, false
	}
	out := map[string]*yaml.Node{}
	for i := 0; i+1 < len(n.Content); i += 2 {
		k, v := n.Content[i], n.Content[i+1]
		if !contains(allowed, k.Value) {
			d.fail(pos(k), "unknown-field", join(path, k.Value), "unknown field %q", k.Value)
			continue
		}
		out[k.Value] = v
	}
	return out, true
}

func (d *decoder) required(m map[string]*yaml.Node, parent *yaml.Node, path, key string) (*yaml.Node, bool) {
	v, ok := m[key]
	if !ok || v.Tag == "!!null" || (v.Kind == yaml.ScalarNode && v.Value == "" && v.Style == 0) {
		d.fail(pos(parent), "missing-field", join(path, key), "%s is required", key)
		return nil, false
	}
	return v, true
}

func (d *decoder) str(n *yaml.Node, path, key string) (string, bool) {
	if n.Kind != yaml.ScalarNode || n.Tag != "!!str" {
		d.fail(pos(n), "wrong-type", path, "%s must be a string", key)
		return "", false
	}
	return n.Value, true
}

func (d *decoder) pipeline(n *yaml.Node, p *Pipeline) {
	m, ok := d.fields(n, "", "the pipeline", "version", "name", "inputs", "stages",
		HookOnError, HookOnNeedsHuman, HookFinally)
	if !ok {
		return
	}
	if v, ok := d.required(m, n, "", "version"); ok {
		i, err := strconv.Atoi(v.Value)
		switch {
		case v.Kind != yaml.ScalarNode || v.Tag != "!!int" || err != nil:
			d.fail(pos(v), "wrong-type", "version", "version must be an integer")
		case i != 1:
			d.fail(pos(v), "unsupported-version", "version", "version must be 1")
		default:
			p.Version = i
		}
	}
	if v, ok := d.required(m, n, "", "name"); ok {
		p.Name, _ = d.str(v, "name", "name")
	}
	if v, ok := m["inputs"]; ok {
		p.Inputs = d.inputs(v, "inputs")
	}
	d.ids = map[string]bool{}
	if v, ok := d.required(m, n, "", "stages"); ok {
		p.Stages = d.stages(v, "stages", atTop)
	}
	p.OnError = d.hook(m, HookOnError, "", inPipelineHook, false)
	p.OnNeedsHuman = d.hook(m, HookOnNeedsHuman, "", inPipelineHook, false)
	p.Finally = d.hook(m, HookFinally, "", inPipelineHook, false)
}

// hook decodes the hook named key of m, if present. withThen allows `then`.
// A hook's `stages` may be empty or absent (§3.2).
func (d *decoder) hook(m map[string]*yaml.Node, key, parent string, w where, withThen bool) *Hook {
	n, ok := m[key]
	if !ok {
		return nil
	}
	path := join(parent, key)
	h := &Hook{Pos: pos(n), Then: ThenAbort}
	allowed := []string{"stages"}
	if withThen {
		allowed = append(allowed, "then")
	}
	hm, ok := d.fields(n, path, "a hook", allowed...)
	if !ok {
		return h
	}
	if v, ok := hm["then"]; ok {
		thens := []string{ThenAbort, ThenNextIteration}
		if v.Kind != yaml.ScalarNode || !contains(thens, v.Value) {
			d.fail(pos(v), "wrong-type", join(path, "then"), "then must be one of %s", strings.Join(thens, ", "))
		} else {
			h.Then = v.Value
		}
	}
	if v, ok := hm["stages"]; ok && v.Tag != "!!null" {
		if v.Kind != yaml.SequenceNode {
			d.fail(pos(v), "wrong-type", join(path, "stages"), "stages must be a list")
		} else {
			h.Stages = d.stageList(v, join(path, "stages"), w)
		}
	}
	return h
}

// stages decodes a non-empty stage list.
func (d *decoder) stages(n *yaml.Node, path string, w where) []Stage {
	if n.Kind != yaml.SequenceNode {
		d.fail(pos(n), "wrong-type", path, "stages must be a list")
		return nil
	}
	if len(n.Content) == 0 {
		d.fail(pos(n), "missing-field", path, "stages must not be empty")
	}
	return d.stageList(n, path, w)
}

func (d *decoder) stageList(n *yaml.Node, path string, w where) []Stage {
	var out []Stage
	for i, item := range n.Content {
		if s, ok := d.stage(item, fmt.Sprintf("%s[%d]", path, i), w); ok {
			out = append(out, s)
		}
	}
	return out
}

var stageTypes = []string{"deterministic", "agent", "control", "loop"}

// fieldsByType are the keys each stage type accepts (§3.2).
var fieldsByType = map[string][]string{
	TypeDeterministic: {"id", "type", "if", "cwd", "env", "timeout", "run", "parse_json", "envelope", "output_schema"},
	TypeControl:       {"id", "type", "if", "action", "message"},
	TypeLoop:          {"id", "type", "if", "max_iterations", "stages", HookOnNeedsHuman, HookOnError, HookFinally},
}

// allStageFields is every key some stage type accepts, for stages whose
// type is unknown.
var allStageFields = func() []string {
	var all []string
	for _, t := range stageTypes {
		for _, f := range fieldsByType[t] {
			if !contains(all, f) {
				all = append(all, f)
			}
		}
	}
	return all
}()

var actions = []string{ActionBreak, ActionNextIteration, ActionAbort}

func (d *decoder) stage(n *yaml.Node, path string, w where) (Stage, bool) {
	if n.Kind != yaml.MappingNode {
		d.fail(pos(n), "wrong-type", path, "a stage must be a mapping")
		return Stage{}, false
	}
	s := Stage{Pos: pos(n), Timeout: DefaultTimeout, ParseJSON: ParseJSONAuto}

	// The type decides which keys are allowed, so it is read first.
	allowed := allStageFields
	for i := 0; i+1 < len(n.Content); i += 2 {
		if k, v := n.Content[i], n.Content[i+1]; k.Value == "type" {
			if f, ok := fieldsByType[v.Value]; ok && v.Kind == yaml.ScalarNode {
				allowed = f
			}
		}
	}
	m, _ := d.fields(n, path, "a stage", allowed...)

	if v, ok := d.required(m, n, path, "id"); ok {
		if id, ok := d.str(v, join(path, "id"), "id"); ok {
			if d.ids[id] {
				d.fail(pos(v), "duplicate-stage-id", join(path, "id"), "stage id %q is already used", id)
			}
			d.ids[id] = true
			s.ID = id
		}
	}
	if v, ok := d.required(m, n, path, "type"); ok {
		if t, ok := d.str(v, join(path, "type"), "type"); ok {
			switch {
			case !contains(stageTypes, t):
				d.fail(pos(v), "wrong-type", join(path, "type"), "type must be one of %s", strings.Join(stageTypes, ", "))
			case fieldsByType[t] == nil:
				d.fail(pos(v), "wrong-type", join(path, "type"), "stage type %q is not supported yet", t)
			default:
				s.Type = t
			}
		}
	}
	if v, ok := m["if"]; ok {
		// A YAML boolean is the expression of the same text.
		if v.Kind != yaml.ScalarNode || (v.Tag != "!!str" && v.Tag != "!!bool") {
			d.fail(pos(v), "wrong-type", join(path, "if"), "if must be a string")
		} else {
			s.If = v.Value
		}
	}
	switch s.Type {
	case TypeDeterministic:
		d.deterministic(n, m, path, &s)
	case TypeControl:
		d.control(n, m, path, w, &s)
	case TypeLoop:
		d.loop(n, m, path, w, &s)
	}
	return s, true
}

func (d *decoder) deterministic(n *yaml.Node, m map[string]*yaml.Node, path string, s *Stage) {
	if v, ok := d.required(m, n, path, "run"); ok {
		s.Run, _ = d.str(v, join(path, "run"), "run")
	}
	if v, ok := m["cwd"]; ok {
		s.Cwd, _ = d.str(v, join(path, "cwd"), "cwd")
	}
	if v, ok := m["env"]; ok {
		s.Env = d.env(v, join(path, "env"))
	}
	if v, ok := m["timeout"]; ok {
		if str, ok := d.str(v, join(path, "timeout"), "timeout"); ok {
			dur, err := time.ParseDuration(str)
			if err != nil || dur <= 0 {
				d.fail(pos(v), "invalid-duration", join(path, "timeout"), "invalid duration %q", str)
			} else {
				s.Timeout = dur
			}
		}
	}
	if v, ok := m["parse_json"]; ok {
		modes := []string{ParseJSONAuto, ParseJSONAlways, ParseJSONNever}
		if v.Kind != yaml.ScalarNode || !contains(modes, v.Value) {
			d.fail(pos(v), "wrong-type", join(path, "parse_json"), "parse_json must be one of %s", strings.Join(modes, ", "))
		} else {
			s.ParseJSON = v.Value
		}
	}
	if v, ok := m["envelope"]; ok {
		if v.Kind != yaml.ScalarNode || v.Tag != "!!bool" {
			d.fail(pos(v), "wrong-type", join(path, "envelope"), "envelope must be a boolean")
		} else {
			s.Envelope = v.Value == "true"
		}
	}
	if _, ok := m["parse_json"]; ok && s.Envelope {
		d.fail(pos(n), "envelope-parse-json", path, "envelope: true cannot be combined with parse_json")
	}
	if v, ok := m["output_schema"]; ok {
		s.OutputSchema = d.outputSchema(v, join(path, "output_schema"), s.Envelope)
	}
}

// outputSchema decodes an output_schema. Whether it is valid Draft 2020-12
// is left to validation.
func (d *decoder) outputSchema(v *yaml.Node, path string, allowed bool) map[string]any {
	if !allowed {
		d.fail(pos(v), "invalid-output-schema", path, "output_schema is only allowed with envelope: true")
		return nil
	}
	var raw any
	if err := v.Decode(&raw); err != nil {
		d.fail(pos(v), "invalid-output-schema", path, "output_schema must be a JSON object: %v", err)
		return nil
	}
	val, err := jsonValue(raw)
	if err != nil {
		d.fail(pos(v), "invalid-output-schema", path, "output_schema must be a JSON object: %v", err)
		return nil
	}
	obj, ok := val.(map[string]any)
	if !ok || obj["type"] != "object" {
		d.fail(pos(v), "invalid-output-schema", path, "output_schema must have type: object")
		return nil
	}
	return obj
}

func (d *decoder) control(n *yaml.Node, m map[string]*yaml.Node, path string, w where, s *Stage) {
	if v, ok := d.required(m, n, path, "action"); ok {
		apath := join(path, "action")
		if v.Kind != yaml.ScalarNode || !contains(actions, v.Value) {
			d.fail(pos(v), "wrong-type", apath, "action must be one of %s", strings.Join(actions, ", "))
		} else {
			s.Action = v.Value
			switch {
			case w == inLoopFinally:
				d.fail(pos(v), "control-placement", apath, "control stages are not allowed in a loop's finally")
			case w == inPipelineHook:
				d.fail(pos(v), "control-placement", apath, "control stages are not allowed in pipeline hooks")
			case w == atTop && s.Action != ActionAbort:
				d.fail(pos(v), "control-placement", apath, "action %q is not allowed at the top level", s.Action)
			}
		}
	}
	if v, ok := m["message"]; ok {
		s.Message, _ = d.str(v, join(path, "message"), "message")
	}
}

func (d *decoder) loop(n *yaml.Node, m map[string]*yaml.Node, path string, w where, s *Stage) {
	switch {
	case w != atTop:
		d.fail(pos(n), "loop-placement", path, "a loop is only allowed at the top level")
	case d.loops > 0:
		d.fail(pos(n), "loop-placement", path, "only one loop is allowed per pipeline")
	}
	d.loops++
	if v, ok := d.required(m, n, path, "max_iterations"); ok {
		i, err := strconv.Atoi(v.Value)
		if v.Kind != yaml.ScalarNode || v.Tag != "!!int" || err != nil || i <= 0 {
			d.fail(pos(v), "invalid-max-iterations", join(path, "max_iterations"), "max_iterations must be a positive integer")
		} else {
			s.MaxIterations = i
		}
	}
	if v, ok := d.required(m, n, path, "stages"); ok {
		s.Stages = d.stages(v, join(path, "stages"), inBody)
	}
	s.OnNeedsHuman = d.hook(m, HookOnNeedsHuman, path, inLoopHook, true)
	s.OnError = d.hook(m, HookOnError, path, inLoopHook, true)
	s.Finally = d.hook(m, HookFinally, path, inLoopFinally, false)
}

func (d *decoder) inputs(n *yaml.Node, path string) []Input {
	if n.Kind != yaml.MappingNode {
		d.fail(pos(n), "wrong-type", path, "inputs must be a mapping")
		return nil
	}
	var out []Input
	for i := 0; i+1 < len(n.Content); i += 2 {
		k, v := n.Content[i], n.Content[i+1]
		ipath := join(path, k.Value)
		in := Input{Pos: pos(k), Name: k.Value}
		if v.Kind != yaml.MappingNode {
			d.fail(pos(v), "wrong-type", ipath, "an input must be a mapping")
			continue
		}
		m, _ := d.fields(v, ipath, "an input", "required", "default")
		if r, ok := m["required"]; ok {
			if r.Kind != yaml.ScalarNode || r.Tag != "!!bool" {
				d.fail(pos(r), "wrong-type", join(ipath, "required"), "required must be a boolean")
			} else {
				in.Required = r.Value == "true"
			}
		}
		if def, ok := m["default"]; ok {
			var raw any
			if err := def.Decode(&raw); err != nil {
				d.fail(pos(def), "wrong-type", join(ipath, "default"), "default must be a JSON value: %v", err)
			} else if val, err := jsonValue(raw); err != nil {
				d.fail(pos(def), "wrong-type", join(ipath, "default"), "default must be a JSON value: %v", err)
			} else {
				in.HasDefault = true
				in.Default = val
			}
		}
		out = append(out, in)
	}
	return out
}

// jsonValue converts a decoded YAML value to the JSON value model.
func jsonValue(v any) (any, error) {
	switch v := v.(type) {
	case nil, bool, string:
		return v, nil
	case float64:
		if math.IsInf(v, 0) || math.IsNaN(v) {
			return nil, fmt.Errorf("%v is not a JSON number", v)
		}
		return v, nil
	case int:
		return float64(v), nil
	case int64:
		return float64(v), nil
	case uint64:
		return float64(v), nil
	case []any:
		out := make([]any, len(v))
		for i, x := range v {
			y, err := jsonValue(x)
			if err != nil {
				return nil, err
			}
			out[i] = y
		}
		return out, nil
	case map[string]any:
		out := make(map[string]any, len(v))
		for k, x := range v {
			y, err := jsonValue(x)
			if err != nil {
				return nil, err
			}
			out[k] = y
		}
		return out, nil
	case map[any]any:
		return nil, fmt.Errorf("object keys must be strings")
	}
	return nil, fmt.Errorf("unsupported value of type %T", v)
}

func (d *decoder) env(n *yaml.Node, path string) map[string]string {
	if n.Kind != yaml.MappingNode {
		d.fail(pos(n), "wrong-type", path, "env must be a mapping")
		return nil
	}
	out := map[string]string{}
	for i := 0; i+1 < len(n.Content); i += 2 {
		k, v := n.Content[i], n.Content[i+1]
		if v.Kind != yaml.ScalarNode || v.Tag == "!!null" {
			d.fail(pos(v), "wrong-type", join(path, k.Value), "env values must be strings")
			continue
		}
		out[k.Value] = v.Value
	}
	return out
}

func join(path, key string) string {
	if path == "" {
		return key
	}
	return path + "." + key
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}
