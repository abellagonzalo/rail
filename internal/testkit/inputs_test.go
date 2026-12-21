package testkit

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// buildInputs lists what the go build of rail and the helpers reads from
// this module: each package's directory and source files, go.mod and go.sum.
func TestBuildInputs(t *testing.T) {
	root := ModuleRoot(t)
	inputs, err := buildInputs(root)
	if err != nil {
		t.Fatal(err)
	}
	for _, rel := range []string{
		"go.mod",
		"go.sum",
		"cmd/rail",
		"internal/testkit/cmd",
		"cmd/rail/main.go",
		"internal/runner/agent",
		"internal/runner/agent/agent.go",
		"internal/testkit/cmd/claude",
		"internal/testkit/cmd/claude/main.go",
	} {
		if p := filepath.Join(root, filepath.FromSlash(rel)); !slices.Contains(inputs, p) {
			t.Errorf("buildInputs lacks %s", p)
		}
	}
	for _, p := range inputs {
		if !filepath.IsAbs(p) {
			t.Errorf("input %s is not absolute", p)
		}
		if strings.HasSuffix(p, "_test.go") {
			t.Errorf("input %s is a test file", p)
		}
		if !strings.HasPrefix(p, root+string(filepath.Separator)) {
			t.Errorf("input %s is outside the module", p)
		}
	}
}
