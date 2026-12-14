package engine_test

import (
	"testing"

	"github.com/abellagonzalo/rail/internal/engine"
)

// Every run status maps to its exit code (§2.1).
func TestExitCode(t *testing.T) {
	for status, want := range map[string]int{
		engine.RunCompleted:   0,
		engine.RunFailed:      1,
		engine.RunNeedsHuman:  3,
		engine.RunInterrupted: 130,
	} {
		if got := engine.ExitCode(status); got != want {
			t.Errorf("ExitCode(%q) = %d, want %d", status, got, want)
		}
	}
}
