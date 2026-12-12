// Command notify is a test helper (spec §11.3): it records
// `notify <text…>` in $FAKE_SIDE_EFFECTS.
package main

import (
	"os"
	"strings"

	"github.com/abellagonzalo/rail/internal/testkit/fake"
)

func main() {
	fake.Record(strings.Join(append([]string{"notify"}, os.Args[1:]...), " "))
}
