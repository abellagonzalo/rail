package engine_test

import (
	"testing"

	"github.com/abellagonzalo/rail/internal/engine"
	"github.com/abellagonzalo/rail/internal/records"
)

// Every run status maps to its exit code (§2.1).
func TestExitCode(t *testing.T) {
	for status, want := range map[string]int{
		records.RunCompleted:   0,
		records.RunFailed:      1,
		records.RunNeedsHuman:  3,
		records.RunInterrupted: 130,
	} {
		if got := engine.ExitCode(status); got != want {
			t.Errorf("ExitCode(%q) = %d, want %d", status, got, want)
		}
	}
}
