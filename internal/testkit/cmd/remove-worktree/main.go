// Command remove-worktree is a test helper (spec §11.3): it removes the
// directory and records `remove <path>` in $FAKE_SIDE_EFFECTS; with
// FAKE_HANG_REMOVE=1 it sleeps until killed instead.
package main

import (
	"os"

	"github.com/abellagonzalo/rail/internal/testkit/fake"
)

func main() {
	if len(os.Args) != 2 {
		fake.Fail("usage: remove-worktree <path>")
	}
	if os.Getenv("FAKE_HANG_REMOVE") == "1" {
		fake.Hang()
	}
	if err := os.RemoveAll(os.Args[1]); err != nil {
		fake.Fail("remove-worktree: %v", err)
	}
	fake.Record("remove " + os.Args[1])
}
