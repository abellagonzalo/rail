package pipeline

import (
	"fmt"
	"math"
	"regexp"
	"slices"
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

// Sort orders errors by position, then code (spec §9.5).
func (es Errors) Sort() {
	sort.SliceStable(es, func(i, j int) bool {
		a, b := es[i], es[j]
		if a.Line != b.Line {
			return a.Line < b.Line
		}
		if a.Column != b.Column {
			return a.Column < b.Column
		}
		return a.Code < b.Code
	})
}

// Decode strictly decodes a pipeline file. Unknown keys, wrong types and
// missing required fields are errors; all of them are reported at once.
// Unless the file is not YAML, the pipeline is returned even with errors,
// holding what could be decoded, so that validation can go on.
func Decode(src []byte) (*Pipeline, Errors) {
	var errs ErrorSet
	p := DecodeInto(src, &errs)
	return p, errs.Errors()
}

// DecodeInto is Decode adding its errors to errs, so that validation can
// go on adding to the same set (spec §9.5). It returns nil only when the
// file is not YAML.
func DecodeInto(src []byte, errs *ErrorSet) *Pipeline {
	var doc yaml.Node
	if err := yaml.Unmarshal(src, &doc); err != nil {
		errs.AddUnkeyed(syntaxError(err))
		return nil
	}
	d := &decoder{
		errs:      errs,
		lines:     strings.Split(string(src), "\n"),
		templated: map[*yaml.Node]bool{},
	}
	p := &Pipeline{}
	if len(doc.Content) == 0 {
		d.fail(Pos{1, 1}, "wrong-type", "", "the pipeline must be a mapping")
	} else {
		d.pipeline(doc.Content[0], p)
		d.templates(doc.Content[0], "")
	}
	return p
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
	errs  *ErrorSet
	ids   map[string]bool
	loops int // loops seen so far

	agents       map[string]*AgentProfile
	defaultAgent string

	lines     []string            // the source, for Field columns
	templated map[*yaml.Node]bool // scalars of templated fields (§4.6)
}

func pos(n *yaml.Node) Pos { return Pos{n.Line, n.Column} }

// fail reports an error about the field at p, path.
func (d *decoder) fail(p Pos, code, path, format string, args ...any) {
	d.failField(Field{Pos: p, Path: path}, p, code, format, args...)
}

// failField reports, at p, an error about the field f. An error about a
// mapping entry (unknown-field, a disallowed output_schema) is about the
// field of its key: the entry's value is then not searched for ${{.
func (d *decoder) failField(f Field, p Pos, code, format string, args ...any) {
	d.errs.Add(f, Error{Pos: p, Code: code, Path: f.Path, Message: fmt.Sprintf(format, args...)})
}

// failUnkeyed reports an error that is not about one field.
func (d *decoder) failUnkeyed(p Pos, code, path, format string, args ...any) {
	d.errs.AddUnkeyed(Error{Pos: p, Code: code, Path: path, Message: fmt.Sprintf(format, args...)})
}

// entry is the field of a mapping entry's key k.
func entry(k *yaml.Node, path string) Field { return Field{Pos: pos(k), Path: path} }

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
		if !slices.Contains(allowed, k.Value) {
			d.fail(pos(k), "unknown-field", join(path, k.Value), "unknown field %q", k.Value)
			continue
		}
		out[k.Value] = v
	}
	return out, true
}

func (d *decoder) required(m map[string]*yaml.Node, parent *yaml.Node, path, key string) (*yaml.Node, bool) {
	v, ok := m[key]
	if !ok || v.Tag == "!!null" || (v.Kind == yaml.ScalarNode && v.Value == "") {
		d.failUnkeyed(pos(parent), "missing-field", join(path, key), "%s is required", key)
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
	m, ok := d.fields(n, "", "the pipeline", "version", "name", "default_agent", "inputs", "agents", "stages",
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
	// Profiles are decoded before the stages that name them.
	d.agents = map[string]*AgentProfile{}
	if v, ok := m["agents"]; ok {
		d.profiles(v, "agents")
	}
	p.Agents = d.agents
	if v, ok := m["default_agent"]; ok {
		if name, ok := d.str(v, "default_agent", "default_agent"); ok {
			if d.agents[name] == nil {
				d.fail(pos(v), "unknown-agent", "default_agent", "default_agent %q names no profile", name)
			}
			p.DefaultAgent, d.defaultAgent = name, name
		}
	}
	d.ids = map[string]bool{}
	if v, ok := d.required(m, n, "", "stages"); ok {
		p.Stages = d.stages(v, "stages", PlaceTop)
	}
	p.OnError = d.hook(m, HookOnError, "", PlacePipelineOnError, false)
	p.OnNeedsHuman = d.hook(m, HookOnNeedsHuman, "", PlacePipelineOnNeedsHuman, false)
	p.Finally = d.hook(m, HookFinally, "", PlacePipelineFinally, false)
}

// hook decodes the hook named key of m, if present. withThen allows `then`.
// A hook's `stages` may be empty or absent (§3.2).
func (d *decoder) hook(m map[string]*yaml.Node, key, parent string, w Placement, withThen bool) *Hook {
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
		if v.Kind != yaml.ScalarNode || !slices.Contains(thens, v.Value) {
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
func (d *decoder) stages(n *yaml.Node, path string, w Placement) []Stage {
	if n.Kind != yaml.SequenceNode {
		d.fail(pos(n), "wrong-type", path, "stages must be a list")
		return nil
	}
	if len(n.Content) == 0 {
		d.failUnkeyed(pos(n), "missing-field", path, "stages must not be empty")
	}
	return d.stageList(n, path, w)
}

func (d *decoder) stageList(n *yaml.Node, path string, w Placement) []Stage {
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
	TypeAgent:         {"id", "type", "if", "cwd", "env", "timeout", "agent", "prompt", "resume_session", "output_schema"},
	TypeControl:       {"id", "type", "if", "action", "message"},
	TypeLoop:          {"id", "type", "if", "max_iterations", "stages", HookOnNeedsHuman, HookOnError, HookFinally},
}

// allStageFields is every key some stage type accepts, for stages whose
// type is unknown.
var allStageFields = func() []string {
	var all []string
	for _, t := range stageTypes {
		for _, f := range fieldsByType[t] {
			if !slices.Contains(all, f) {
				all = append(all, f)
			}
		}
	}
	return all
}()

var actions = []string{ActionBreak, ActionNextIteration, ActionAbort}

func (d *decoder) stage(n *yaml.Node, path string, w Placement) (Stage, bool) {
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
	s.Fields = map[string]Field{}
	for _, k := range []string{"id", "if", "run", "prompt", "cwd", "resume_session", "message", "output_schema"} {
		if v, ok := m[k]; ok {
			s.Fields[k] = d.field(v, join(path, k))
		}
	}
	for _, k := range TemplatedKeys {
		if v, ok := m[k]; ok {
			d.templated[v] = true
		}
	}
	if v, ok := m["env"]; ok && v.Kind == yaml.MappingNode {
		s.EnvFields = map[string]Field{}
		for i := 0; i+1 < len(v.Content); i += 2 {
			key, val := v.Content[i], v.Content[i+1]
			s.EnvFields[key.Value] = d.field(val, join(join(path, "env"), key.Value))
			d.templated[val] = true
		}
	}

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
			case !slices.Contains(stageTypes, t):
				d.fail(pos(v), "wrong-type", join(path, "type"), "type must be one of %s", strings.Join(stageTypes, ", "))
			case fieldsByType[t] == nil:
				d.fail(pos(v), "wrong-type", join(path, "type"), "stage type %q is not supported yet", t)
			default:
				s.Type = t
			}
		}
	}
	if v, ok := m["if"]; ok {
		// A YAML boolean is the expression of the same text (§4.5).
		if v.Kind != yaml.ScalarNode || (v.Tag != "!!str" && v.Tag != "!!bool") {
			// The field is in error: validate does not compile it.
			d.fail(pos(v), "wrong-type", join(path, "if"), "if must be a string or boolean")
		} else {
			s.If = v.Value
		}
	}
	switch s.Type {
	case TypeDeterministic:
		d.deterministic(n, m, path, &s)
	case TypeAgent:
		d.agentStage(n, m, path, &s)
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
	d.decodeProcessFields(m, path, s)
	if v, ok := m["parse_json"]; ok {
		modes := []string{ParseJSONAuto, ParseJSONAlways, ParseJSONNever}
		if v.Kind != yaml.ScalarNode || !slices.Contains(modes, v.Value) {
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
		d.failUnkeyed(pos(n), "envelope-parse-json", path, "envelope: true cannot be combined with parse_json")
	}
	if v, ok := m["output_schema"]; ok {
		s.OutputSchema = d.outputSchema(keyNode(n, "output_schema"), v, join(path, "output_schema"), s.Envelope)
	}
}

func (d *decoder) agentStage(n *yaml.Node, m map[string]*yaml.Node, path string, s *Stage) {
	if v, ok := d.required(m, n, path, "prompt"); ok {
		s.Prompt, _ = d.str(v, join(path, "prompt"), "prompt")
	}
	d.decodeProcessFields(m, path, s)
	s.Agent = d.defaultAgent
	if v, ok := m["agent"]; ok {
		if name, ok := d.str(v, join(path, "agent"), "agent"); ok {
			s.Agent = name
			if d.agents[name] == nil {
				d.fail(pos(v), "unknown-agent", join(path, "agent"), "agent %q names no profile", name)
			}
		}
	} else if s.Agent == "" {
		d.failUnkeyed(pos(n), "unknown-agent", join(path, "agent"), "an agent stage needs agent or default_agent")
	}
	if v, ok := m["resume_session"]; ok {
		if rs, ok := d.str(v, join(path, "resume_session"), "resume_session"); ok {
			s.ResumeSession = rs
			if prof := d.agents[s.Agent]; prof != nil && prof.ResumeCmd == nil {
				d.fail(pos(v), "missing-resume-cmd", join(path, "resume_session"), "resume_session needs a profile with resume_cmd")
			}
		}
	}
	if v, ok := m["output_schema"]; ok {
		s.OutputSchema = d.outputSchema(keyNode(n, "output_schema"), v, join(path, "output_schema"), true)
	}
}

// decodeProcessFields decodes the fields deterministic and agent stages share (§3.2).
func (d *decoder) decodeProcessFields(m map[string]*yaml.Node, path string, s *Stage) {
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
}

// outputSchema decodes an output_schema, the value v of the key k. Whether
// it is valid Draft 2020-12 is left to validation.
func (d *decoder) outputSchema(k, v *yaml.Node, path string, allowed bool) map[string]any {
	if !allowed {
		// An error about the entry: its value is not searched for ${{.
		d.failField(entry(k, path), pos(v), "invalid-output-schema", "output_schema is only allowed with envelope: true")
		return nil
	}
	// Its ${{ are reported first: its value checks would only see them.
	d.templates(v, path)
	if d.errs.InErrorWithin(Field{Pos: pos(v), Path: path}) {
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

func (d *decoder) control(n *yaml.Node, m map[string]*yaml.Node, path string, w Placement, s *Stage) {
	if v, ok := d.required(m, n, path, "action"); ok {
		apath := join(path, "action")
		if v.Kind != yaml.ScalarNode || !slices.Contains(actions, v.Value) {
			d.fail(pos(v), "wrong-type", apath, "action must be one of %s", strings.Join(actions, ", "))
		} else {
			s.Action = v.Value
			switch {
			case w == PlaceLoopFinally:
				d.fail(pos(v), "control-placement", apath, "control stages are not allowed in a loop's finally")
			case w.InPipelineHook():
				d.fail(pos(v), "control-placement", apath, "control stages are not allowed in pipeline hooks")
			case w == PlaceTop && s.Action != ActionAbort:
				d.fail(pos(v), "control-placement", apath, "action %q is not allowed at the top level", s.Action)
			}
		}
	}
	if v, ok := m["message"]; ok {
		s.Message, _ = d.str(v, join(path, "message"), "message")
	}
}

func (d *decoder) loop(n *yaml.Node, m map[string]*yaml.Node, path string, w Placement, s *Stage) {
	switch {
	case w != PlaceTop:
		d.failUnkeyed(pos(n), "loop-placement", path, "a loop is only allowed at the top level")
	case d.loops > 0:
		d.failUnkeyed(pos(n), "loop-placement", path, "only one loop is allowed per pipeline")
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
		s.Stages = d.stages(v, join(path, "stages"), PlaceLoopBody)
	}
	s.OnNeedsHuman = d.hook(m, HookOnNeedsHuman, path, PlaceLoopOnNeedsHuman, true)
	s.OnError = d.hook(m, HookOnError, path, PlaceLoopOnError, true)
	s.Finally = d.hook(m, HookFinally, path, PlaceLoopFinally, false)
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

// profiles decodes the `agents` mapping (§3.1).
func (d *decoder) profiles(n *yaml.Node, path string) {
	if n.Kind != yaml.MappingNode {
		d.fail(pos(n), "wrong-type", path, "agents must be a mapping")
		return
	}
	for i := 0; i+1 < len(n.Content); i += 2 {
		k, v := n.Content[i], n.Content[i+1]
		d.agents[k.Value] = d.profile(v, join(path, k.Value), k.Value)
	}
}

var promptVias = []string{PromptViaArg, PromptViaStdin}

func (d *decoder) profile(n *yaml.Node, path, name string) *AgentProfile {
	p := &AgentProfile{Pos: pos(n), Name: name, PromptVia: PromptViaArg, MaxRepairRetries: DefaultMaxRepairRetries}
	m, ok := d.fields(n, path, "an agent profile", "cmd", "resume_cmd", "prompt_via", "inject_schema_in_prompt",
		"env", "extract_path", "session_id_path", "error_if", "error_message_path", "exhausted_patterns", "fatal_patterns", "max_repair_retries")
	if !ok {
		return p
	}
	p.Fields = map[string]Field{}
	for _, k := range []string{"extract_path", "session_id_path", "error_if", "error_message_path"} {
		if v, ok := m[k]; ok {
			p.Fields[k] = d.field(v, join(path, k))
		}
	}
	if v, ok := m["prompt_via"]; ok {
		if v.Kind != yaml.ScalarNode || !slices.Contains(promptVias, v.Value) {
			d.fail(pos(v), "wrong-type", join(path, "prompt_via"), "prompt_via must be one of %s", strings.Join(promptVias, ", "))
		} else {
			p.PromptVia = v.Value
		}
	}
	if v, ok := d.required(m, n, path, "cmd"); ok {
		p.Cmd = d.command(v, join(path, "cmd"), "cmd", p.PromptVia)
	}
	if v, ok := m["resume_cmd"]; ok {
		p.ResumeCmd = d.command(v, join(path, "resume_cmd"), "resume_cmd", p.PromptVia)
	}
	if v, ok := m["inject_schema_in_prompt"]; ok {
		if v.Kind != yaml.ScalarNode || v.Tag != "!!bool" {
			d.fail(pos(v), "wrong-type", join(path, "inject_schema_in_prompt"), "inject_schema_in_prompt must be a boolean")
		} else {
			p.InjectSchema = v.Value == "true"
		}
	}
	if v, ok := m["env"]; ok {
		p.Env = d.env(v, join(path, "env"))
	}
	for key, dst := range map[string]*string{
		"extract_path": &p.ExtractPath, "session_id_path": &p.SessionIDPath,
		"error_if": &p.ErrorIf, "error_message_path": &p.ErrorMessagePath,
	} {
		if v, ok := m[key]; ok {
			*dst, _ = d.str(v, join(path, key), key)
		}
	}
	if v, ok := m["exhausted_patterns"]; ok {
		p.ExhaustedPatterns = patterns(d.stringFields(v, join(path, "exhausted_patterns"), "exhausted_patterns"))
	}
	if v, ok := m["fatal_patterns"]; ok {
		p.FatalPatterns = patterns(d.stringFields(v, join(path, "fatal_patterns"), "fatal_patterns"))
	}
	if v, ok := m["max_repair_retries"]; ok {
		i, err := strconv.Atoi(v.Value)
		if v.Kind != yaml.ScalarNode || v.Tag != "!!int" || err != nil || i < 0 {
			d.fail(pos(v), "wrong-type", join(path, "max_repair_retries"), "max_repair_retries must be a non-negative integer")
		} else {
			p.MaxRepairRetries = i
		}
	}
	return p
}

var placeholderRe = regexp.MustCompile(`\{\{([^{}]*)\}\}`)

// command decodes cmd or resume_cmd and checks its placeholders (§6.1).
func (d *decoder) command(n *yaml.Node, path, key, promptVia string) []string {
	args := d.strings(n, path, key)
	if n.Kind == yaml.SequenceNode && len(n.Content) == 0 {
		d.failUnkeyed(pos(n), "missing-field", path, "%s must not be empty", key)
	}
	allowed := []string{"prompt", "schema", "schema_file"}
	if key == "resume_cmd" {
		allowed = append(allowed, "session_id")
	}
	hasPrompt := false
	for i, a := range args {
		item, ipath := n.Content[i], fmt.Sprintf("%s[%d]", path, i)
		// Its ${{ is reported first: a placeholder check would only see
		// the raw template. An argument may hold several unknown
		// placeholders, each its own error, so they are unkeyed.
		d.templates(item, ipath)
		inError := d.errs.InError(Field{Pos: pos(item), Path: ipath})
		for _, sm := range placeholderRe.FindAllStringSubmatch(a, -1) {
			switch {
			case !slices.Contains(allowed, sm[1]):
				if !inError {
					d.failUnkeyed(pos(item), "unknown-placeholder", ipath, "placeholder %s is not allowed in %s", sm[0], key)
				}
			case sm[1] == "prompt":
				hasPrompt = true
			}
		}
	}
	if args == nil {
		return nil
	}
	switch {
	case promptVia == PromptViaArg && !hasPrompt:
		d.fail(pos(n), "prompt-placeholder", path, "{{prompt}} is required with prompt_via: arg")
	case promptVia == PromptViaStdin && hasPrompt:
		d.fail(pos(n), "prompt-placeholder", path, "{{prompt}} is not allowed with prompt_via: stdin")
	}
	return args
}

// strings decodes a list of strings; nil when n is not one.
func (d *decoder) strings(n *yaml.Node, path, key string) []string {
	fs := d.stringFields(n, path, key)
	if fs == nil {
		return nil
	}
	out := make([]string, len(fs))
	for i, f := range fs {
		out[i] = f.Value
	}
	return out
}

// stringFields decodes a list of strings, each located; nil when n is not
// one.
func (d *decoder) stringFields(n *yaml.Node, path, key string) []Field {
	if n.Kind != yaml.SequenceNode {
		d.fail(pos(n), "wrong-type", path, "%s must be a list of strings", key)
		return nil
	}
	out := []Field{}
	for i, item := range n.Content {
		ipath := fmt.Sprintf("%s[%d]", path, i)
		if item.Kind != yaml.ScalarNode || item.Tag != "!!str" {
			d.fail(pos(item), "wrong-type", ipath, "%s must be a list of strings", key)
			return nil
		}
		out = append(out, d.field(item, ipath))
	}
	return out
}

// patterns are fs as patterns not yet compiled; nil when fs is.
func patterns(fs []Field) []Pattern {
	if fs == nil {
		return nil
	}
	out := make([]Pattern, len(fs))
	for i, f := range fs {
		out[i] = Pattern{Field: f}
	}
	return out
}

// field locates the scalar n. Its columns are known when it is plain or
// quoted and written on one line: the raw text from the node's column is
// matched against the value, rune by rune.
func (d *decoder) field(n *yaml.Node, path string) Field {
	f := Field{Pos: pos(n), Path: path, Value: n.Value}
	if n.Kind != yaml.ScalarNode || n.Line < 1 || n.Line > len(d.lines) {
		return f
	}
	line := []rune(d.lines[n.Line-1])
	if n.Column < 1 || n.Column > len(line) {
		return f
	}
	raw := line[n.Column-1:]
	val := []rune(n.Value)
	cols := make([]int, 0, len(val))
	switch n.Style &^ yaml.TaggedStyle {
	case 0: // plain
		if len(raw) < len(val) || string(raw[:len(val)]) != n.Value {
			return f
		}
		for i := range val {
			cols = append(cols, n.Column+i)
		}
	case yaml.SingleQuotedStyle:
		j := 1
		for _, r := range val {
			switch {
			case j >= len(raw):
				return f
			case r == '\'' && j+1 < len(raw) && raw[j] == '\'' && raw[j+1] == '\'':
				cols = append(cols, n.Column+j)
				j += 2
			case raw[j] == r && r != '\'':
				cols = append(cols, n.Column+j)
				j++
			default:
				return f
			}
		}
		if j >= len(raw) || raw[j] != '\'' {
			return f
		}
	case yaml.DoubleQuotedStyle:
		j := 1
		for _, r := range val {
			switch {
			case j >= len(raw):
				return f
			case raw[j] == '\\':
				if j+1 >= len(raw) {
					return f
				}
				width := map[rune]int{'x': 4, 'u': 6, 'U': 10}[raw[j+1]]
				if width == 0 {
					width = 2
				}
				cols = append(cols, n.Column+j)
				j += width
			case raw[j] == r && r != '"':
				cols = append(cols, n.Column+j)
				j++
			default:
				return f
			}
		}
		if j >= len(raw) || raw[j] != '"' {
			return f
		}
	default:
		return f
	}
	f.cols = cols
	return f
}

// keyNode is the key node of key in the mapping n, or nil.
func keyNode(n *yaml.Node, key string) *yaml.Node {
	for i := 0; i+1 < len(n.Content); i += 2 {
		if n.Content[i].Value == key {
			return n.Content[i]
		}
	}
	return nil
}

// templates reports `${{` in every scalar of n that is not a templated
// field (§4.6). The value of an entry in error (an unknown field, a
// disallowed output_schema) is not searched: the entry should not be
// there at all. A template-not-allowed replaces any other error on its
// field, which only saw the raw ${{ (see ErrorSet).
func (d *decoder) templates(n *yaml.Node, path string) {
	switch n.Kind {
	case yaml.MappingNode:
		for i := 0; i+1 < len(n.Content); i += 2 {
			k, p := n.Content[i], join(path, n.Content[i].Value)
			if !d.errs.InError(entry(k, p)) {
				d.templates(n.Content[i+1], p)
			}
		}
	case yaml.SequenceNode:
		for i, c := range n.Content {
			d.templates(c, fmt.Sprintf("%s[%d]", path, i))
		}
	case yaml.ScalarNode:
		if !d.templated[n] && strings.Contains(n.Value, "${{") {
			d.fail(pos(n), codeTemplateNotAllowed, path, "${{ }} is not allowed in %s", path)
		}
	}
}
