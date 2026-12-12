// Command pick-next-issue is a test helper (spec §11.3). Given a queue file
// holding a JSON array, it prints {"found":false} if the array is empty,
// else the first element merged with {"found":true}, and rewrites the file
// without that element. It fails when the file is missing.
package main

import (
	"encoding/json"
	"os"

	"github.com/abellagonzalo/rail/internal/testkit/fake"
)

func main() {
	if len(os.Args) != 2 {
		fake.Fail("usage: pick-next-issue <queue_file>")
	}
	path := os.Args[1]
	b, err := os.ReadFile(path)
	if err != nil {
		fake.Fail("pick-next-issue: %v", err)
	}
	var queue []map[string]any
	if err := json.Unmarshal(b, &queue); err != nil {
		fake.Fail("pick-next-issue: %s: %v", path, err)
	}
	if len(queue) == 0 {
		writeJSON(map[string]any{"found": false})
		return
	}
	issue := queue[0]
	issue["found"] = true
	rest, err := json.Marshal(queue[1:])
	if err != nil {
		fake.Fail("pick-next-issue: %v", err)
	}
	if err := os.WriteFile(path, append(rest, '\n'), 0o644); err != nil {
		fake.Fail("pick-next-issue: %v", err)
	}
	writeJSON(issue)
}

// writeJSON prints v as one JSON line.
func writeJSON(v any) {
	if err := json.NewEncoder(os.Stdout).Encode(v); err != nil {
		fake.Fail("pick-next-issue: %v", err)
	}
}
