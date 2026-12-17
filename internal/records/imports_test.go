package records_test

import (
	"os/exec"
	"slices"
	"strings"
	"testing"
)

// TestLeaf checks that records is a leaf: it imports no other rail
// package, so every package can name the run records without depending
// on the engine or the store.
func TestLeaf(t *testing.T) {
	out, err := exec.Command("go", "list", "-deps", "github.com/abellagonzalo/rail/internal/records").Output()
	if err != nil {
		t.Fatalf("go list: %v", err)
	}
	deps := strings.Fields(string(out))
	if !slices.Contains(deps, "github.com/abellagonzalo/rail/internal/records") {
		t.Fatal("go list output does not look right: it should list records itself")
	}
	for _, d := range deps {
		if strings.HasPrefix(d, "github.com/abellagonzalo/rail/") && d != "github.com/abellagonzalo/rail/internal/records" {
			t.Errorf("records depends on %s", d)
		}
	}
}
