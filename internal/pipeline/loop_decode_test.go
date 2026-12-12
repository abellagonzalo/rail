package pipeline_test

import (
	"testing"

	"github.com/abellagonzalo/rail/internal/pipeline"
)

func TestDecodeLoopControlAndHooks(t *testing.T) {
	p, errs := pipeline.Decode([]byte(`version: 1
name: demo
stages:
  - id: q
    type: loop
    max_iterations: 5
    stages:
      - id: pick
        type: deterministic
        run: echo
        envelope: true
        output_schema: { type: object, required: [n] }
      - id: stop
        type: control
        if: "true"
        action: break
        message: "done ${{ loop.iteration }}"
    on_needs_human:
      then: next_iteration
      stages:
        - id: nh
          type: deterministic
          run: echo
    on_error:
      stages: []
    finally:
      stages:
        - id: fin
          type: deterministic
          run: echo
  - id: cap
    type: control
    action: abort
on_error:
  stages:
    - id: notify
      type: deterministic
      run: echo
on_needs_human: {}
finally:
  stages:
    - id: summary
      type: deterministic
      run: echo
`))
	if len(errs) != 0 {
		t.Fatalf("errors:\n%s", render(errs))
	}
	loop := p.Stages[0]
	if loop.Type != "loop" || loop.MaxIterations != 5 || len(loop.Stages) != 2 {
		t.Fatalf("loop = %+v", loop)
	}
	pick, stop := loop.Stages[0], loop.Stages[1]
	if !pick.Envelope || pick.OutputSchema["type"] != "object" || pick.ParseJSON != "auto" {
		t.Errorf("pick = %+v", pick)
	}
	if stop.Type != "control" || stop.Action != "break" || stop.Message != "done ${{ loop.iteration }}" || stop.If != "true" {
		t.Errorf("stop = %+v", stop)
	}
	if loop.OnNeedsHuman.Then != "next_iteration" || loop.OnNeedsHuman.Stages[0].ID != "nh" {
		t.Errorf("on_needs_human = %+v", loop.OnNeedsHuman)
	}
	if loop.OnError.Then != "abort" || len(loop.OnError.Stages) != 0 {
		t.Errorf("on_error = %+v", loop.OnError)
	}
	if loop.Finally.Stages[0].ID != "fin" {
		t.Errorf("finally = %+v", loop.Finally)
	}
	if p.Stages[1].Action != "abort" {
		t.Errorf("cap = %+v", p.Stages[1])
	}
	if p.OnError.Stages[0].ID != "notify" || p.Finally.Stages[0].ID != "summary" ||
		p.OnNeedsHuman == nil || len(p.OnNeedsHuman.Stages) != 0 {
		t.Errorf("pipeline hooks = %+v %+v %+v", p.OnError, p.OnNeedsHuman, p.Finally)
	}
}

func TestDecodeLoopAndControlErrors(t *testing.T) {
	_, errs := pipeline.Decode([]byte(`version: 1
name: demo
stages:
  - id: top_break
    type: control
    action: break
  - id: q
    type: loop
    max_iterations: 0
    stages:
      - id: inner
        type: loop
        max_iterations: 1
        stages:
          - id: x
            type: deterministic
            run: echo
      - id: c
        type: control
        cwd: here
        action: explode
      - id: d
        type: control
    on_error:
      then: retry
      stages: []
    finally:
      then: abort
      stages:
        - id: fin_abort
          type: control
          action: abort
  - id: q2
    type: loop
    max_iterations: 2
    stages: []
  - id: env
    type: deterministic
    run: echo
    envelope: true
    parse_json: always
  - id: schema_no_env
    type: deterministic
    run: echo
    output_schema: { type: object }
  - id: schema_not_object
    type: deterministic
    run: echo
    envelope: true
    output_schema: { type: array }
on_error:
  then: abort
  stages:
    - id: hook_abort
      type: control
      action: abort
`))
	want := `6:13 control-placement stages[0].action: action "break" is not allowed at the top level
9:21 invalid-max-iterations stages[1].max_iterations: max_iterations must be a positive integer
11:9 loop-placement stages[1].stages[0]: a loop is only allowed at the top level
20:9 unknown-field stages[1].stages[1].cwd: unknown field "cwd"
21:17 wrong-type stages[1].stages[1].action: action must be one of break, next_iteration, abort
22:9 missing-field stages[1].stages[2].action: action is required
25:13 wrong-type stages[1].on_error.then: then must be one of abort, next_iteration
28:7 unknown-field stages[1].finally.then: unknown field "then"
32:19 control-placement stages[1].finally.stages[0].action: control stages are not allowed in a loop's finally
33:5 loop-placement stages[2]: only one loop is allowed per pipeline
36:13 missing-field stages[2].stages: stages must not be empty
37:5 envelope-parse-json stages[3]: envelope: true cannot be combined with parse_json
45:20 invalid-output-schema stages[4].output_schema: output_schema is only allowed with envelope: true
50:20 invalid-output-schema stages[5].output_schema: output_schema must have type: object
52:3 unknown-field on_error.then: unknown field "then"
56:15 control-placement on_error.stages[0].action: control stages are not allowed in pipeline hooks`
	if got := render(errs); got != want {
		t.Errorf("errors:\n--- got ---\n%s\n--- want ---\n%s", got, want)
	}
}
