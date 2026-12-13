package testkit_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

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
	for i, line := range strings.Split(string(fixture), "\n") {
		if strings.HasPrefix(strings.TrimSpace(line), "run:") && strings.Contains(line, "${{") {
			t.Errorf("pipeline.yaml:%d: run pastes a template into the shell: %s", i+1, strings.TrimSpace(line))
		}
	}
}
