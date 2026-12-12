// Command create-worktree is a test helper (spec §11.3): it creates
// <root>/issue-<n> and prints {"path":"<absolute path>"}.
package main

import (
	"encoding/json"
	"os"
	"path/filepath"

	"github.com/abellagonzalo/rail/internal/testkit/fake"
)

func main() {
	if len(os.Args) != 3 {
		fake.Fail("usage: create-worktree <root> <n>")
	}
	path, err := filepath.Abs(filepath.Join(os.Args[1], "issue-"+os.Args[2]))
	if err != nil {
		fake.Fail("create-worktree: %v", err)
	}
	if err := os.MkdirAll(path, 0o755); err != nil {
		fake.Fail("create-worktree: %v", err)
	}
	if err := json.NewEncoder(os.Stdout).Encode(map[string]string{"path": path}); err != nil {
		fake.Fail("create-worktree: %v", err)
	}
}
