package testkit

import (
	"fmt"
	"os"
	"testing"
)

func TestMain(m *testing.M) {
	code := m.Run()
	// Rail shares its build directory across tests, so clean it up only
	// after all subtests (including parallel ones) have returned.
	if binDir != "" {
		if err := os.RemoveAll(binDir); err != nil {
			fmt.Fprintf(os.Stderr, "remove rail test binaries: %v\n", err)
			code = 1
		}
	}
	os.Exit(code)
}
