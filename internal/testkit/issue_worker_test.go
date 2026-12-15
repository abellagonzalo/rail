package testkit_test

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/abellagonzalo/rail/internal/expr"
	"github.com/abellagonzalo/rail/internal/pipeline"
	"github.com/abellagonzalo/rail/internal/testkit"
)

// TestIssueWorkerMatrix runs the issue-worker acceptance matrix (spec
// §11.6): every case directory under testdata/issue-worker runs the
// reference pipeline (or, for K, its 2s-timeout variant) as a black box.
func TestIssueWorkerMatrix(t *testing.T) {
	root := filepath.Join(testkit.ModuleRoot(t), "testdata", "issue-worker")
	entries, err := os.ReadDir(root)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		t.Run(e.Name(), func(t *testing.T) {
			t.Parallel()
			testkit.RunCase(t, filepath.Join(root, e.Name()))
		})
	}
}

// TestTimeoutVariantMatchesReference keeps scenario K's fixture the
// reference pipeline with only implement's timeout changed to 2s.
func TestTimeoutVariantMatchesReference(t *testing.T) {
	dir := filepath.Join(testkit.ModuleRoot(t), "testdata", "issue-worker")
	ref, err := os.ReadFile(filepath.Join(dir, "pipeline.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	variant, err := os.ReadFile(filepath.Join(dir, "K-timeout", "pipeline.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	const from, to = "        timeout: 45m\n", "        timeout: 2s\n"
	if strings.Count(string(ref), from) != 1 {
		t.Fatalf("reference pipeline: want exactly one %q", from)
	}
	if want := strings.Replace(string(ref), from, to, 1); string(variant) != want {
		t.Errorf("K-timeout/pipeline.yaml is not the reference pipeline with implement's timeout 2s")
	}
}

// TestReferencePipelineIsAppendixA keeps the fixture identical to the
// pipeline printed in spec Appendix A.
func TestReferencePipelineIsAppendixA(t *testing.T) {
	root := testkit.ModuleRoot(t)
	spec, err := os.ReadFile(filepath.Join(root, "docs", "spec", "v1.md"))
	if err != nil {
		t.Fatal(err)
	}
	_, appendix, ok := strings.Cut(string(spec), "\n## Appendix A")
	_, appendix, ok2 := strings.Cut(appendix, "```yaml\n")
	appendix, _, ok3 := strings.Cut(appendix, "\n```\n")
	if !ok || !ok2 || !ok3 {
		t.Fatal("spec: no yaml block under Appendix A")
	}
	fixture, err := os.ReadFile(filepath.Join(root, "testdata", "issue-worker", "pipeline.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if appendix+"\n" != string(fixture) {
		t.Error("testdata/issue-worker/pipeline.yaml differs from spec Appendix A")
	}
}

// TestReferencePipelineRunHasNoTemplates keeps the reference pipeline
// showing the safe pattern (spec §4.6): every templated value reaches the
// shell through env and "$NAME", never pasted into run.
func TestReferencePipelineRunHasNoTemplates(t *testing.T) {
	fixture, err := os.ReadFile(filepath.Join(testkit.ModuleRoot(t), "testdata", "issue-worker", "pipeline.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	ids, err := stagesWithTemplatedRun(fixture)
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range ids {
		t.Errorf("pipeline.yaml: stage %s pastes a template into run", id)
	}
}

// header opens every pipeline in the stagesWithTemplatedRun tests.
const header = "version: 1\nname: p\n"

// TestStagesWithTemplatedRun checks stagesWithTemplatedRun finds a
// templated run wherever a stage can sit, written on one line or as a
// block scalar, and does not count the escape $${{ as a template.
func TestStagesWithTemplatedRun(t *testing.T) {
	for _, tc := range []struct {
		name, src string
		want      []string
	}{
		{"none", header + `
stages:
  - id: a
    type: deterministic
    env: { X: "${{ run.id }}" }
    run: |
      echo "$X"
`, nil},
		{"escape only", header + `
stages:
  - id: a
    type: deterministic
    run: echo '$${{ not a template }}'
`, nil},
		{"escape and template", header + `
stages:
  - id: a
    type: deterministic
    run: |
      echo '$${{ not a template }}'
      echo "${{ run.id }}"
`, []string{"a"}},
		{"top-level one line", header + `
stages:
  - id: a
    type: deterministic
    run: echo "${{ run.id }}"
`, []string{"a"}},
		{"top-level block", header + `
stages:
  - id: a
    type: deterministic
    run: |
      echo hi
      echo "${{ run.id }}"
`, []string{"a"}},
		{"loop body", header + `
stages:
  - id: l
    type: loop
    max_iterations: 2
    stages:
      - id: b
        type: deterministic
        run: |
          echo "${{ run.id }}"
`, []string{"b"}},
		{"loop hooks", header + `
stages:
  - id: l
    type: loop
    max_iterations: 2
    stages:
      - id: b
        type: deterministic
        run: "true"
    on_needs_human:
      stages:
        - id: h1
          type: deterministic
          run: >
            echo "${{ trigger.message }}"
    on_error:
      stages:
        - id: h2
          type: deterministic
          run: |
            echo "${{ trigger.message }}"
    finally:
      stages:
        - id: h3
          type: deterministic
          run: |
            echo "${{ run.id }}"
`, []string{"h1", "h2", "h3"}},
		{"pipeline hooks", header + `
stages:
  - id: a
    type: deterministic
    run: "true"
on_needs_human:
  stages:
    - id: h1
      type: deterministic
      run: |
        echo "${{ trigger.message }}"
on_error:
  stages:
    - id: h2
      type: deterministic
      run: |
        echo "${{ trigger.message }}"
finally:
  stages:
    - id: h3
      type: deterministic
      run: |
        echo "${{ run.id }}"
`, []string{"h1", "h2", "h3"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := stagesWithTemplatedRun([]byte(tc.src))
			if err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(got, tc.want) {
				t.Errorf("got %q, want %q", got, tc.want)
			}
		})
	}
}

// TestStagesWithTemplatedRunRejectsBadTemplate checks a run the template
// scanner cannot read is an error, not a silent pass.
func TestStagesWithTemplatedRunRejectsBadTemplate(t *testing.T) {
	src := header + `
stages:
  - id: a
    type: deterministic
    run: echo "${{ run.id"
`
	ids, err := stagesWithTemplatedRun([]byte(src))
	if err == nil {
		t.Fatalf("got %q and no error, want an error", ids)
	}
	if !strings.Contains(err.Error(), "stage a") {
		t.Errorf("error %q does not name stage a", err)
	}
}

// stagesWithTemplatedRun decodes a pipeline and returns the id of every stage
// (top-level, in a loop body, or in a hook at either level) whose run holds
// a ${{ }} template. It asks expr.Templates, so the escape $${{ (a literal
// ${{, spec §4.6) does not count, and a run the template scanner rejects is
// an error rather than a pass.
func stagesWithTemplatedRun(src []byte) ([]string, error) {
	p, errs := pipeline.Decode(src)
	if errs != nil {
		return nil, errs
	}
	var ids []string
	var scanErr error
	var walk func([]pipeline.Stage)
	hooks := func(hs ...*pipeline.Hook) {
		for _, h := range hs {
			if h != nil {
				walk(h.Stages)
			}
		}
	}
	walk = func(stages []pipeline.Stage) {
		for _, s := range stages {
			ts, err := expr.Templates(s.Run)
			if err != nil && scanErr == nil {
				scanErr = fmt.Errorf("stage %s: run: %w", s.ID, err)
			}
			if len(ts) > 0 {
				ids = append(ids, s.ID)
			}
			walk(s.Stages)
			hooks(s.OnNeedsHuman, s.OnError, s.Finally)
		}
	}
	walk(p.Stages)
	hooks(p.OnNeedsHuman, p.OnError, p.Finally)
	if scanErr != nil {
		return nil, scanErr
	}
	return ids, nil
}
