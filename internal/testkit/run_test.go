package testkit_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/abellagonzalo/rail/internal/testkit"
)

// TestRunGoldens runs every black-box case under testdata/run.
func TestRunGoldens(t *testing.T) {
	root := filepath.Join(testkit.ModuleRoot(t), "testdata", "run")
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
