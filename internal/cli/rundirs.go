package cli

import (
	"errors"
	"fmt"
	"io"

	"github.com/abellagonzalo/rail/internal/engine"
	"github.com/abellagonzalo/rail/internal/store"
)

// runDirs is the engine's RunDirs port backed by the store: run
// directories under stateDir, each holding a copy of the pipeline file
// (§8.1). It prints its own failures on stderr; the engine decides the
// exit code (§5.7).
type runDirs struct {
	stateDir     string
	pipelineFile []byte
	stderr       io.Writer
	// failRemove is the RAIL_TEST_FAIL_REMOVE seam (§11.2): Remove keeps
	// the directory and fails.
	failRemove bool
}

// newRunDirs makes run directories under stateDir, with the test seams s.
func newRunDirs(stateDir string, pipelineFile []byte, stderr io.Writer, s seams) *runDirs {
	return &runDirs{stateDir: stateDir, pipelineFile: pipelineFile, stderr: stderr, failRemove: s.failRemove}
}

func (d *runDirs) Create(runID string) (engine.RunDir, error) {
	st, err := store.Create(d.stateDir, runID, d.pipelineFile)
	if err != nil {
		fmt.Fprintf(d.stderr, "rail: cannot create run directory: %v\n", err)
		return nil, err
	}
	return &runDir{reporter: &reporter{Store: st, w: d.stderr}, st: st, dirs: d}, nil
}

// runDir is one run directory. Its Store is the store wrapped by the
// stderr reporter (§2.3).
type runDir struct {
	*reporter
	st   *store.Store
	dirs *runDirs
}

func (r *runDir) Remove() error {
	var err error
	if r.dirs.failRemove { // keep the directory; Close still closes the log
		err = errors.New("simulated failure (RAIL_TEST_FAIL_REMOVE)")
	} else {
		err = r.st.Remove()
	}
	if err != nil {
		fmt.Fprintf(r.dirs.stderr, "rail: cannot remove run directory: %v\n", err)
	}
	return err
}

func (r *runDir) Close() error { return r.st.Close() }
