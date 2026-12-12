package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/abellagonzalo/rail/internal/engine"
)

// statusCommand is `rail status <run_id> [--state-dir <dir>] [--json]` (§2.4).
// It only reads state.json; it never rewrites it.
func statusCommand(args []string, stdio Stdio) int {
	var runID string
	stateDir := ".rail"
	asJSON := false
	for i := 0; i < len(args); i++ {
		a := args[i]
		if !strings.HasPrefix(a, "-") || a == "-" {
			if runID != "" {
				return usageError(stdio, fmt.Sprintf("status: unexpected argument %q", a))
			}
			runID = a
			continue
		}
		name, value, hasValue := strings.Cut(a, "=")
		switch name {
		case "--json":
			if hasValue {
				return usageError(stdio, "flag --json takes no value")
			}
			asJSON = true
		case "--state-dir":
			if !hasValue {
				if i+1 >= len(args) {
					return usageError(stdio, "flag --state-dir needs a value")
				}
				i++
				value = args[i]
			}
			if value == "" {
				return usageError(stdio, "flag --state-dir needs a value")
			}
			stateDir = value
		default:
			return usageError(stdio, fmt.Sprintf("unknown flag %s", name))
		}
	}
	if runID == "" {
		return usageError(stdio, "status: missing run id")
	}
	unknown := func() int {
		fmt.Fprintf(stdio.Err, "rail: unknown run id %s\n", runID)
		return exitUsage
	}
	// A run id is a single path element; anything else names no run.
	if runID == "." || runID == ".." || strings.ContainsRune(runID, filepath.Separator) {
		return unknown()
	}

	wd, err := os.Getwd()
	if err != nil {
		fmt.Fprintf(stdio.Err, "rail: %v\n", err)
		return exitFailed
	}
	file := filepath.Join(abs(wd, stateDir), "runs", runID, "state.json")
	raw, err := os.ReadFile(file)
	if errors.Is(err, os.ErrNotExist) {
		return unknown()
	}
	if err != nil {
		fmt.Fprintf(stdio.Err, "rail: cannot read %s: %v\n", file, pathCause(err))
		return exitFailed
	}
	if asJSON {
		_, _ = stdio.Out.Write(raw)
		return 0
	}
	var st engine.State
	if err := json.Unmarshal(raw, &st); err != nil {
		fmt.Fprintf(stdio.Err, "rail: cannot parse %s: %v\n", file, err)
		return exitFailed
	}
	writeStatus(stdio.Out, st, processAlive)
	return 0
}

// processAlive reports whether a process with this pid exists.
func processAlive(pid int) bool {
	if pid <= 0 {
		return false
	}
	err := syscall.Kill(pid, 0)
	return err == nil || errors.Is(err, syscall.EPERM)
}

// writeStatus prints the human summary of §2.4.
func writeStatus(w io.Writer, st engine.State, alive func(pid int) bool) {
	fmt.Fprintf(w, "run %s %s\n", st.RunID, st.Pipeline.Name)
	switch {
	case st.Status == engine.RunRunning && alive(st.PID):
		fmt.Fprintln(w, "status running")
	case st.Status == engine.RunRunning:
		fmt.Fprintln(w, "status running (process gone)")
	case st.ExitCode != nil:
		fmt.Fprintf(w, "status %s (exit %d)\n", st.Status, *st.ExitCode)
	default:
		fmt.Fprintf(w, "status %s\n", st.Status)
	}
	fmt.Fprintf(w, "started %s\n", st.StartedAt)
	if st.Status != engine.RunRunning && st.FinishedAt != nil {
		if ms, ok := elapsedMS(st.StartedAt, *st.FinishedAt); ok {
			fmt.Fprintf(w, "duration %dms\n", ms)
		}
	}
	for _, s := range st.Stages {
		fmt.Fprintln(w, stageLine(s))
		for _, it := range s.Iterations {
			line := fmt.Sprintf("  iteration %d %s", it.Iteration, deref(it.Exit, "running"))
			if it.Trigger != nil {
				line += fmt.Sprintf(" trigger=%s %s", it.Trigger.StageID, it.Trigger.Status)
			}
			fmt.Fprintln(w, line)
		}
	}
}

// stageLine is `stage <id>[ [<hook>]] <status>[ (<reason>)][ exit=<exit>]`;
// a stage with no result yet is `running`.
func stageLine(s engine.StageRecord) string {
	line := "stage " + s.ID
	if s.Hook != nil {
		line += " [" + *s.Hook + "]"
	}
	if s.Result == nil {
		return line + " running"
	}
	line += " " + s.Result.Status
	if s.Result.Reason != nil {
		line += " (" + *s.Result.Reason + ")"
	}
	if s.Iterations != nil {
		if out, ok := s.Result.Output.(map[string]any); ok {
			if exit, ok := out["exit"].(string); ok {
				line += " exit=" + exit
			}
		}
	}
	return line
}

// elapsedMS is the whole milliseconds between two §8.5 timestamps.
func elapsedMS(from, to string) (int64, bool) {
	a, err1 := time.Parse(time.RFC3339Nano, from)
	b, err2 := time.Parse(time.RFC3339Nano, to)
	if err1 != nil || err2 != nil {
		return 0, false
	}
	return b.Sub(a).Milliseconds(), true
}

func deref(s *string, fallback string) string {
	if s == nil {
		return fallback
	}
	return *s
}
