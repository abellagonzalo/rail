package testkit

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
)

// untrackedFiles returns, sorted and slash-separated relative to dir, every
// file under dir (symlinks included, as readTree compares them) that is not
// in git's index: untracked or ignored.
// inGit is false, with no error, when git is not on PATH or dir is not in a
// git work tree; the caller then has nothing to check.
func untrackedFiles(dir string) (untracked []string, inGit bool, err error) {
	if _, err := exec.LookPath("git"); err != nil {
		return nil, false, nil
	}
	probe := exec.Command("git", "rev-parse", "--is-inside-work-tree")
	probe.Dir = dir
	probe.Env = append(os.Environ(), "LC_ALL=C") // stderr matched below
	out, err := probe.Output()
	if err != nil {
		// Only "not a git repository" means there is nothing to check; any
		// other failure (e.g. a safe.directory refusal) must not pass as it.
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) && strings.Contains(string(exitErr.Stderr), "not a git repository") {
			return nil, false, nil
		}
		return nil, false, fmt.Errorf("git rev-parse: %v", errText(err))
	}
	if strings.TrimSpace(string(out)) != "true" {
		return nil, false, nil
	}

	// ls-files lists the index entries under its working directory,
	// relative to it.
	ls := exec.Command("git", "ls-files", "-z")
	ls.Dir = dir
	out, err = ls.Output()
	if err != nil {
		return nil, true, fmt.Errorf("git ls-files: %v", errText(err))
	}
	tracked := map[string]bool{}
	for _, p := range strings.Split(string(out), "\x00") {
		if p != "" {
			tracked[p] = true
		}
	}

	err = filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel, err := filepath.Rel(dir, p)
		if err != nil {
			return err
		}
		if rel = filepath.ToSlash(rel); !tracked[rel] {
			untracked = append(untracked, rel)
		}
		return nil
	})
	if err != nil {
		return nil, true, err
	}
	sort.Strings(untracked)
	return untracked, true, nil
}

// errText adds git's stderr to an exit error.
func errText(err error) string {
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		return fmt.Sprintf("%v: %s", err, strings.TrimSpace(string(exitErr.Stderr)))
	}
	return err.Error()
}
