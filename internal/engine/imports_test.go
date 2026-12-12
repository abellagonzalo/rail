package engine_test

import (
	"os/exec"
	"strings"
	"testing"
)

// TestImportRule enforces spec §10.1: engine talks to the outside only
// through its ports, so it never depends, even transitively, on these.
func TestImportRule(t *testing.T) {
	out, err := exec.Command("go", "list", "-deps", "github.com/abellagonzalo/rail/internal/engine").Output()
	if err != nil {
		t.Fatalf("go list: %v", err)
	}
	deps := map[string]bool{}
	for _, d := range strings.Fields(string(out)) {
		deps[d] = true
	}
	if !deps["github.com/abellagonzalo/rail/internal/pipeline"] {
		t.Fatal("go list output does not look right: engine should depend on pipeline")
	}
	for _, banned := range []string{
		"github.com/abellagonzalo/rail/internal/proc",
		"github.com/abellagonzalo/rail/internal/store",
		"os/exec",
		"os/signal",
	} {
		if deps[banned] {
			t.Errorf("engine depends on %s", banned)
		}
	}
}
