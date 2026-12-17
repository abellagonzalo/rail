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
	"github.com/abellagonzalo/rail/internal/records"
	"github.com/abellagonzalo/rail/internal/store"
)

type statusArgs struct {
	runID    string
	stateDir string
	asJSON   bool
}

// parseStatusArgs accepts flags before or after the run id.
func parseStatusArgs(args []string) (statusArgs, error) {
	sa := statusArgs{stateDir: ".rail"}
	for i := 0; i < len(args); i++ {
		a := args[i]
		if !strings.HasPrefix(a, "-") || a == "-" {
			if sa.runID != "" {
				return sa, errUsage{fmt.Sprintf("status: unexpected argument %q", a)}
			}
			sa.runID = a
			continue
		}
		name, value, hasValue := strings.Cut(a, "=")
		switch name {
		case "--json":
			if hasValue {
				return sa, errUsage{"flag --json takes no value"}
			}
			sa.asJSON = true
		case "--state-dir":
			if !hasValue {
				if i+1 >= len(args) {
					return sa, errUsage{"flag --state-dir needs a value"}
				}
				i++
				value = args[i]
			}
			if value == "" {
				return sa, errUsage{"flag --state-dir needs a value"}
			}
			sa.stateDir = value
		default:
			return sa, errUsage{fmt.Sprintf("unknown flag %s", name)}
		}
	}
	if sa.runID == "" {
		return sa, errUsage{"status: missing run id"}
	}
	return sa, nil
}

// statusCommand is `rail status <run_id> [--state-dir <dir>] [--json]` (§2.4).
// It only reads state.json; it never rewrites it.
func statusCommand(args []string, stdio Stdio) int {
	sa, err := parseStatusArgs(args)
	if err != nil {
		return usageError(stdio, err.Error())
	}
	fail := func(code int, format string, a ...any) int {
		fmt.Fprintf(stdio.Err, "rail: "+format+"\n", a...)
		return code
	}
	// A run id is a single path element; anything else names no run.
	if sa.runID == "." || sa.runID == ".." || strings.ContainsRune(sa.runID, filepath.Separator) {
		return fail(exitUsage, "unknown run id %s", sa.runID)
	}

	wd, err := os.Getwd()
	if err != nil {
		return fail(engine.ExitCode(records.RunFailed), "%v", err)
	}
	file := store.StateFile(abs(wd, sa.stateDir), sa.runID)
	raw, err := os.ReadFile(file)
	if errors.Is(err, os.ErrNotExist) {
		return fail(exitUsage, "unknown run id %s", sa.runID)
	}
	if err != nil {
		return fail(exitUsage, "cannot read %s: %v", file, pathCause(err))
	}
	if sa.asJSON {
		_, _ = stdio.Out.Write(raw)
		return 0
	}
	var st records.State
	if err := json.Unmarshal(raw, &st); err != nil {
		return fail(exitUsage, "cannot parse %s: %v", file, err)
	}
	writeStatus(stdio.Out, st)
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
func writeStatus(w io.Writer, st records.State) {
	fmt.Fprintf(w, "run %s %s\n", st.RunID, st.Pipeline.Name)
	switch {
	case st.Status == records.RunRunning && processAlive(st.PID):
		fmt.Fprintln(w, "status running")
	case st.Status == records.RunRunning:
		fmt.Fprintln(w, "status running (process gone)")
	case st.ExitCode != nil:
		fmt.Fprintf(w, "status %s (exit %d)\n", st.Status, *st.ExitCode)
	default:
		fmt.Fprintf(w, "status %s\n", st.Status)
	}
	fmt.Fprintf(w, "started %s\n", st.StartedAt)
	if st.Status != records.RunRunning && st.FinishedAt != nil {
		if ms, ok := elapsedMS(st.StartedAt, *st.FinishedAt); ok {
			fmt.Fprintf(w, "duration %dms\n", ms)
		}
	}
	for _, s := range st.Stages {
		fmt.Fprintln(w, stageLine(s))
		for _, it := range s.Iterations {
			exit := "running" // not finished yet
			if it.Exit != nil {
				exit = *it.Exit
			}
			line := fmt.Sprintf("  iteration %d %s", it.Iteration, exit)
			if it.Trigger != nil {
				line += fmt.Sprintf(" trigger=%s %s", it.Trigger.StageID, it.Trigger.Status)
			}
			fmt.Fprintln(w, line)
		}
	}
}

// stageLine is `stage <id>[ [<hook>]] <status>[ exit=<exit>][ (<reason>)]`,
// so the reason is always last; a stage with no result yet is `running`.
func stageLine(s records.StageRecord) string {
	line := "stage " + s.ID
	if s.Hook != nil {
		line += " [" + *s.Hook + "]"
	}
	if s.Result == nil {
		return line + " running"
	}
	line += " " + s.Result.Status
	if s.Iterations != nil {
		if out, ok := s.Result.Output.(map[string]any); ok {
			if exit, ok := out["exit"].(string); ok {
				line += " exit=" + exit
			}
		}
	}
	if s.Result.Reason != nil {
		line += " (" + *s.Result.Reason + ")"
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
