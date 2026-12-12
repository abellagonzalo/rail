// Package runner holds the port the stage runners use to start subprocesses.
package runner

import (
	"context"
	"strings"
	"time"
)

// Process starts one subprocess and waits for it (spec §7). The real
// implementation is internal/proc.
type Process interface {
	// Spawn runs cmd in cwd with env and the given stdin. When ctx ends the
	// process is stopped. The error is set only when it could not be started.
	Spawn(ctx context.Context, cmd []string, cwd string, env []string, stdin []byte) (ProcResult, error)
}

// ProcResult is what a finished subprocess left behind.
type ProcResult struct {
	Stdout   []byte
	Stderr   []byte
	ExitCode *int // nil when the process was killed by a signal
}

// FormatDuration renders a duration the way pipelines write it: "45m",
// "1h30m", "30s", "20ms".
func FormatDuration(d time.Duration) string {
	s := d.String()
	if strings.HasSuffix(s, "m0s") {
		s = strings.TrimSuffix(s, "0s")
	}
	if strings.HasSuffix(s, "h0m") {
		s = strings.TrimSuffix(s, "0m")
	}
	return s
}

// FirstLine returns the first line of b without its line ending.
func FirstLine(b []byte) string {
	line, _, _ := strings.Cut(string(b), "\n")
	return strings.TrimSuffix(line, "\r")
}
