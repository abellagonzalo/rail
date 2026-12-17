package pipeline_test

import (
	"slices"
	"testing"

	"github.com/abellagonzalo/rail/internal/pipeline"
)

// listShape is a stage list reduced to its placement and stage ids.
type listShape struct {
	placement pipeline.Placement
	ids       []string
}

func shapes(p *pipeline.Pipeline) []listShape {
	var out []listShape
	for _, l := range p.StageLists() {
		ids := []string{}
		for _, s := range l.Stages {
			ids = append(ids, s.ID)
		}
		out = append(out, listShape{l.Placement, ids})
	}
	return out
}

func TestStageLists(t *testing.T) {
	for _, tc := range []struct {
		name    string
		wantErr bool // the case is meant to fail decoding
		src     string
		want    []listShape
	}{
		{"no loop", false, `version: 1
name: demo
stages:
  - id: a
    type: deterministic
    run: echo
  - id: b
    type: deterministic
    run: echo
`, []listShape{{pipeline.PlaceTop, []string{"a", "b"}}}},

		{"loop with all three hooks", false, `version: 1
name: demo
stages:
  - id: a
    type: deterministic
    run: echo
  - id: q
    type: loop
    max_iterations: 2
    stages:
      - id: body
        type: deterministic
        run: echo
    on_error:
      stages:
        - id: err
          type: deterministic
          run: echo
    finally:
      stages:
        - id: fin
          type: deterministic
          run: echo
    on_needs_human:
      stages:
        - id: nh
          type: deterministic
          run: echo
`, []listShape{
			{pipeline.PlaceTop, []string{"a", "q"}},
			{pipeline.PlaceLoopBody, []string{"body"}},
			{pipeline.PlaceLoopOnNeedsHuman, []string{"nh"}},
			{pipeline.PlaceLoopOnError, []string{"err"}},
			{pipeline.PlaceLoopFinally, []string{"fin"}},
		}},

		{"loop with no hooks", false, `version: 1
name: demo
stages:
  - id: q
    type: loop
    max_iterations: 2
    stages:
      - id: body
        type: deterministic
        run: echo
`, []listShape{
			{pipeline.PlaceTop, []string{"q"}},
			{pipeline.PlaceLoopBody, []string{"body"}},
		}},

		{"pipeline hooks", false, `version: 1
name: demo
stages:
  - id: a
    type: deterministic
    run: echo
finally:
  stages:
    - id: fin
      type: deterministic
      run: echo
on_needs_human:
  stages: []
on_error:
  stages:
    - id: err
      type: deterministic
      run: echo
`, []listShape{
			{pipeline.PlaceTop, []string{"a"}},
			{pipeline.PlacePipelineOnError, []string{"err"}},
			{pipeline.PlacePipelineOnNeedsHuman, []string{}},
			{pipeline.PlacePipelineFinally, []string{"fin"}},
		}},

		{"misplaced loop left out", true, `version: 1
name: demo
stages:
  - id: q1
    type: loop
    max_iterations: 2
    stages:
      - id: inner
        type: loop
        max_iterations: 2
        stages:
          - id: deep
            type: deterministic
            run: echo
  - id: q2
    type: loop
    max_iterations: 2
    stages:
      - id: second
        type: deterministic
        run: echo
    finally:
      stages:
        - id: fin2
          type: deterministic
          run: echo
`, []listShape{
			{pipeline.PlaceTop, []string{"q1", "q2"}},
			{pipeline.PlaceLoopBody, []string{"inner"}},
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p, errs := pipeline.Decode([]byte(tc.src))
			if (len(errs) > 0) != tc.wantErr {
				t.Fatalf("decode errors = %v, want errors: %v", errs, tc.wantErr)
			}
			got := shapes(p)
			eq := slices.EqualFunc(got, tc.want, func(a, b listShape) bool {
				return a.placement == b.placement && slices.Equal(a.ids, b.ids)
			})
			if !eq {
				t.Errorf("StageLists() = %v, want %v", got, tc.want)
			}
		})
	}
}
