// Package cli is rail's command line (spec §2): argument parsing, the test
// seams of §11.2 and wiring the engine to its real ports.
package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/abellagonzalo/rail/internal/engine"
	"github.com/abellagonzalo/rail/internal/proc"
	"github.com/abellagonzalo/rail/internal/runner/agent"
	"github.com/abellagonzalo/rail/internal/runner/shell"
	"github.com/abellagonzalo/rail/internal/store"
	"github.com/abellagonzalo/rail/internal/validate"
)

// Stdio is the process's standard streams.
type Stdio struct {
	In  io.Reader
	Out io.Writer
	Err io.Writer
}

// exitUsage is the only exit code the CLI defines itself (§2.1); every
// other code comes from engine.ExitCode, so the two cannot drift.
const exitUsage = 2

var signalNames = map[os.Signal]string{
	syscall.SIGINT: "SIGINT", syscall.SIGTERM: "SIGTERM", syscall.SIGHUP: "SIGHUP",
}

// notifyInterrupts delivers the name of every SIGINT, SIGTERM and SIGHUP
// rail receives until stop is called (§5.7).
func notifyInterrupts() (names <-chan string, stop func()) {
	sigs := make(chan os.Signal, 8)
	out := make(chan string, 8)
	signal.Notify(sigs, syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP)
	go func() {
		for s := range sigs {
			select {
			case out <- signalNames[s]:
			default: // nobody is listening any more; drop it
			}
		}
	}()
	return out, func() {
		signal.Stop(sigs)
		close(sigs)
	}
}

const usage = `usage:
  rail run <pipeline.yaml> [--input key=value | --input key:=<json>]... [--input-file <file.json>] [--state-dir <dir>]
  rail validate <pipeline.yaml> [--json]
  rail status <run_id> [--state-dir <dir>] [--json]
`

// errUsage marks errors that print the usage text.
type errUsage struct{ msg string }

func (e errUsage) Error() string { return e.msg }

// Main runs rail with args (without the program name) and env (KEY=VALUE),
// and returns the process exit code.
func Main(args []string, env []string, stdio Stdio) int {
	if len(args) == 0 {
		return usageError(stdio, "missing command")
	}
	switch args[0] {
	case "run":
		return runCommand(args[1:], env, stdio)
	case "validate":
		return validateCommand(args[1:], stdio)
	case "status":
		return statusCommand(args[1:], stdio)
	default:
		return usageError(stdio, fmt.Sprintf("unknown command %q", args[0]))
	}
}

func usageError(stdio Stdio, msg string) int {
	fmt.Fprintf(stdio.Err, "rail: %s\n%s", msg, usage)
	return exitUsage
}

type runArgs struct {
	pipelineFile string
	stateDir     string
	inputs       []string // --input arguments, in order
	inputFile    string
}

// parseRunArgs accepts flags before or after the positional argument.
func parseRunArgs(args []string) (runArgs, error) {
	ra := runArgs{stateDir: ".rail"}
	var positional []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		if !strings.HasPrefix(a, "-") || a == "-" {
			positional = append(positional, a)
			continue
		}
		name, value, hasValue := strings.Cut(a, "=")
		switch name {
		case "--state-dir", "--input", "--input-file":
		default:
			return ra, errUsage{fmt.Sprintf("unknown flag %s", name)}
		}
		if !hasValue {
			if i+1 >= len(args) {
				return ra, errUsage{fmt.Sprintf("flag %s needs a value", name)}
			}
			i++
			value = args[i]
		}
		if value == "" {
			return ra, errUsage{fmt.Sprintf("flag %s needs a value", name)}
		}
		switch name {
		case "--state-dir":
			ra.stateDir = value
		case "--input":
			if _, _, _, ok := splitInput(value); !ok {
				return ra, errUsage{fmt.Sprintf("flag --input needs key=value or key:=<json>, got %q", value)}
			}
			ra.inputs = append(ra.inputs, value)
		case "--input-file":
			if ra.inputFile != "" {
				return ra, errUsage{"flag --input-file may be given only once"}
			}
			ra.inputFile = value
		}
	}
	switch len(positional) {
	case 0:
		return ra, errUsage{"run: missing pipeline file"}
	case 1:
		ra.pipelineFile = positional[0]
		return ra, nil
	default:
		return ra, errUsage{fmt.Sprintf("run: unexpected argument %q", positional[1])}
	}
}

func runCommand(args []string, env []string, stdio Stdio) int {
	interrupts, stopSignals := notifyInterrupts()
	defer stopSignals()
	return runWithInterrupts(args, env, stdio, interrupts)
}

// runWithInterrupts is `rail run` receiving interrupts from interrupts.
// Tests feed it directly.
func runWithInterrupts(args []string, env []string, stdio Stdio, interrupts <-chan string) int {
	ra, err := parseRunArgs(args)
	if err != nil {
		return usageError(stdio, err.Error())
	}
	fail := func(code int, format string, a ...any) int {
		fmt.Fprintf(stdio.Err, "rail: "+format+"\n", a...)
		return code
	}

	wd, err := os.Getwd()
	if err != nil {
		return fail(engine.ExitCode(engine.RunFailed), "%v", err)
	}
	pipelineFile := abs(wd, ra.pipelineFile)
	src, err := os.ReadFile(pipelineFile)
	if err != nil {
		return fail(exitUsage, "cannot read pipeline file %s: %v", ra.pipelineFile, pathCause(err))
	}
	p, errs := validate.Validate(src)
	if len(errs) > 0 {
		writeErrors(stdio.Err, ra.pipelineFile, errs)
		return exitUsage
	}
	inputs, inErrs := resolveInputs(p.Inputs, ra.inputs, ra.inputFile, wd)
	if len(inErrs) > 0 {
		for _, e := range inErrs {
			fmt.Fprintf(stdio.Err, "rail: %s [%s]\n", e.msg, e.code)
		}
		return exitUsage
	}

	seams, err := readSeams(env)
	if err != nil {
		return fail(exitUsage, "%v", err)
	}
	startedAt := seams.clock.Now()
	runID := store.RunID(startedAt, seams.random)
	st, err := store.Create(abs(wd, ra.stateDir), runID, src)
	if err != nil {
		code := engine.ExitCode(engine.RunFailed)
		select { // an interrupt before run_started still exits 130 (§5.7)
		case <-interrupts:
			code = engine.ExitCode(engine.RunInterrupted)
		default:
		}
		return fail(code, "cannot create run directory: %v", err)
	}
	defer st.Close() // also on an engine panic; Close is idempotent

	procs := proc.New(seams.grace)
	out := engine.Run(context.Background(), engine.Config{
		Pipeline:     p,
		PipelineFile: pipelineFile,
		RunID:        runID,
		PID:          os.Getpid(),
		StartedAt:    startedAt,
		WorkDir:      wd,
		Env:          env,
		Inputs:       inputs,
	}, engine.Ports{
		Runner:     stageRunners{shell: shell.New(procs), agent: agent.New(procs)},
		Store:      &reporter{Store: st, w: stdio.Err},
		Clock:      seams.clock,
		Interrupts: interrupts,
	})
	if out.NotStarted { // interrupted before run_started: no run directory (§5.7)
		if err := removeRunDir(st, seams.failRemove); err != nil {
			fmt.Fprintf(stdio.Err, "rail: cannot remove run directory: %v\n", err)
		}
	}
	return out.ExitCode
}

// removeRunDir deletes a not-started run's directory. With fail set
// (RAIL_TEST_FAIL_REMOVE, §11.2) it closes the event log, as Remove does,
// but keeps the directory and reports a failure.
func removeRunDir(st *store.Store, fail bool) error {
	if fail {
		_ = st.Close()
		return errors.New("simulated failure (RAIL_TEST_FAIL_REMOVE)")
	}
	return st.Remove()
}

func abs(wd, p string) string {
	if filepath.IsAbs(p) {
		return filepath.Clean(p)
	}
	return filepath.Join(wd, p)
}

// pathCause drops the absolute path from a file error, so that messages
// name the file as the user gave it.
func pathCause(err error) error {
	var pe *os.PathError
	if errors.As(err, &pe) {
		return pe.Err
	}
	return err
}
