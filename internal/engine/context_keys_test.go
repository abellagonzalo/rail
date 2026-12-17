package engine_test

import (
	"encoding/json"
	"slices"
	"sort"
	"strings"
	"testing"

	"github.com/abellagonzalo/rail/internal/engine"
	"github.com/abellagonzalo/rail/internal/pipeline"
	"github.com/abellagonzalo/rail/internal/records"
)

// probe is a stage whose run renders the given roots of the context as one
// JSON object, so the request shows what the engine put there.
func probe(id string, roots ...string) pipeline.Stage {
	parts := make([]string, len(roots))
	for i, r := range roots {
		parts[i] = `"` + r + `": ` + r
	}
	return shellStage(id, "${{ {"+strings.Join(parts, ", ")+"} }}")
}

// TestContextKeysMatchDeclaration checks that every run, loop, trigger and
// stages.<id> value the engine builds has exactly the keys pipeline
// declares for its root: the declaration validate checks reads against.
func TestContextKeysMatchDeclaration(t *testing.T) {
	base := []string{pipeline.RootRun, pipeline.RootStages}
	inLoop := append(slices.Clone(base), pipeline.RootLoop)
	l := loopStage("q", 2,
		probe("body", inLoop...),
		withIf(probe("skipped", inLoop...), "false"),
		probe("flaky", inLoop...),
	)
	l.OnError = hook(pipeline.ActionNextIteration, probe("loop_err", append(slices.Clone(inLoop), pipeline.RootTrigger)...))
	l.Finally = hook("", probe("loop_fin", inLoop...))
	p := demo(probe("first", base...), l, probe("last", base...))
	p.OnError = hook("", probe("pipe_err", append(slices.Clone(base), pipeline.RootTrigger)...))
	p.Finally = hook("", probe("pipe_fin", base...))

	session := "s-1"
	withSession := completed(map[string]any{"k": 1})
	withSession.SessionID = &session
	out, h := runSeq(t, p, map[string][]engine.StageResult{
		"first": {withSession}, "body": {completed(nil)},
		"flaky":    {failed(1, "boom"), completed(nil)},
		"loop_err": {completed(nil)}, "loop_fin": {completed(nil)},
		"last": {failed(2, "late")}, "pipe_err": {completed(nil)}, "pipe_fin": {completed(nil)},
	})
	expectOutcome(t, out, records.RunFailed, 1)

	declared := map[string][]string{
		pipeline.RootRun:     pipeline.RunKeys,
		pipeline.RootLoop:    pipeline.LoopKeys,
		pipeline.RootTrigger: pipeline.TriggerKeys,
	}
	seen := map[string]bool{}
	for _, req := range h.runner.requests {
		var ctx map[string]map[string]any
		if err := json.Unmarshal([]byte(req.Run), &ctx); err != nil {
			t.Fatalf("%s: %v in %s", req.StageID, err, req.Run)
		}
		for root, v := range ctx {
			seen[root] = true
			if root == pipeline.RootStages {
				for id, res := range v {
					seen["stages."+id] = true
					res, _ := res.(map[string]any)
					assertKeys(t, req.StageID+": stages."+id, res, pipeline.ResultKeys)
				}
				continue
			}
			assertKeys(t, req.StageID+": "+root, v, declared[root])
		}
	}
	for _, want := range []string{"run", "loop", "trigger", "stages.first", "stages.body", "stages.skipped", "stages.flaky", "stages.q"} {
		if !seen[want] {
			t.Errorf("no stage saw %s", want)
		}
	}
}

func assertKeys(t *testing.T, name string, v map[string]any, want []string) {
	t.Helper()
	got := make([]string, 0, len(v))
	for k := range v {
		got = append(got, k)
	}
	sort.Strings(got)
	want = slices.Clone(want)
	sort.Strings(want)
	assertEqual(t, name+" keys", strings.Join(got, ","), strings.Join(want, ","))
}
