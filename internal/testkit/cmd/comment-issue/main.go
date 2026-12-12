// Command comment-issue is a test helper (spec §11.3): it records
// `comment <repo>#<n>: <text>` in $FAKE_SIDE_EFFECTS; with
// FAKE_FAIL_COMMENT=1 it prints `gh: HTTP 502` on stderr and exits 1.
package main

import (
	"os"

	"github.com/abellagonzalo/rail/internal/testkit/fake"
)

func main() {
	if len(os.Args) != 4 {
		fake.Fail("usage: comment-issue <repo> <n> <text>")
	}
	if os.Getenv("FAKE_FAIL_COMMENT") == "1" {
		fake.Fail("gh: HTTP 502")
	}
	fake.Record("comment " + os.Args[1] + "#" + os.Args[2] + ": " + os.Args[3])
}
