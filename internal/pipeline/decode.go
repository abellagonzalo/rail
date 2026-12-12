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
	errs Errors
	ids  map[string]bool
}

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
	m, ok := d.fields(n, "", "the pipeline", "version", "name", "inputs", "stages")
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
		p.Stages = d.stages(v, "stages")
	}
}

func (d *decoder) stages(n *yaml.Node, path string) []Stage {
	if n.Kind != yaml.SequenceNode {
		d.fail(pos(n), "wrong-type", path, "stages must be a list")
		return nil
	}
	if len(n.Content) == 0 {
		d.fail(pos(n), "missing-field", path, "stages must not be empty")
	}
	var out []Stage
	for i, item := range n.Content {
		if s, ok := d.stage(item, fmt.Sprintf("%s[%d]", path, i)); ok {
			out = append(out, s)
		}
	}
	return out
}

var stageTypes = []string{"deterministic", "agent", "control", "loop"}

func (d *decoder) stage(n *yaml.Node, path string) (Stage, bool) {
	if n.Kind != yaml.MappingNode {
		d.fail(pos(n), "wrong-type", path, "a stage must be a mapping")
		return Stage{}, false
	}
	s := Stage{Pos: pos(n), Timeout: DefaultTimeout, ParseJSON: ParseJSONAuto}
	m, _ := d.fields(n, path, "a stage", "id", "type", "if", "run", "cwd", "env", "timeout", "parse_json")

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
			case t != TypeDeterministic:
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
	if s.Type == TypeDeterministic {
		if v, ok := d.required(m, n, path, "run"); ok {
			s.Run, _ = d.str(v, join(path, "run"), "run")
		}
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
	return s, true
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
