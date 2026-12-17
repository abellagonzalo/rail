// Package store is the on-disk run directory (spec §8): run ids, state.json,
// events.jsonl, the pipeline copy and logs. It implements engine.Store.
package store

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/abellagonzalo/rail/internal/engine"
	"github.com/abellagonzalo/rail/internal/records"
)

// RunID builds a run id from the run's start time and a 6-hex suffix (§8.1).
func RunID(start time.Time, suffix string) string {
	return start.UTC().Format("20060102T150405Z") + "-" + suffix
}

// RandomSuffix returns 6 random lowercase hex characters.
func RandomSuffix() (string, error) {
	var b [3]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(b[:]), nil
}

// RunDir is the directory of a run, <state-dir>/runs/<run_id>/ (§8.1).
func RunDir(stateDir, runID string) string {
	return filepath.Join(stateDir, "runs", runID)
}

// StateFile is the path of a run's state.json.
func StateFile(stateDir, runID string) string {
	return filepath.Join(RunDir(stateDir, runID), stateFileName)
}

const stateFileName = "state.json"

// ErrUnknownRun is returned by ReadState when the run id names no run: it
// is not a single path element, or the run has no state.json (§2.4).
var ErrUnknownRun = errors.New("unknown run id")

// ReadState reads a run's state.json as stored. A run id that is not a
// single path element, or a missing file, is ErrUnknownRun; any other
// failure is an *fs.PathError carrying the file and the cause.
func ReadState(stateDir, runID string) ([]byte, error) {
	if runID == "" || runID == "." || runID == ".." || strings.ContainsRune(runID, filepath.Separator) {
		return nil, ErrUnknownRun
	}
	b, err := os.ReadFile(StateFile(stateDir, runID))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, ErrUnknownRun
	}
	return b, err
}

// Store is one run's directory, <state-dir>/runs/<run_id>/.
type Store struct {
	dir    string
	events *os.File
	closed bool
}

var _ engine.Store = (*Store)(nil)

// Create makes the run directory (and the state dir if missing), copies the
// pipeline file into it and opens the event log. It fails if the run
// directory already exists.
func Create(stateDir, runID string, pipelineFile []byte) (*Store, error) {
	dir := RunDir(stateDir, runID)
	if err := os.MkdirAll(filepath.Dir(dir), 0o755); err != nil {
		return nil, err
	}
	if err := os.Mkdir(dir, 0o755); err != nil {
		return nil, err
	}
	if err := os.Mkdir(filepath.Join(dir, "logs"), 0o755); err != nil {
		return nil, err
	}
	if err := os.WriteFile(filepath.Join(dir, "pipeline.yaml"), pipelineFile, 0o644); err != nil {
		return nil, err
	}
	events, err := os.OpenFile(filepath.Join(dir, "events.jsonl"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return nil, err
	}
	return &Store{dir: dir, events: events}, nil
}

// Dir is the run directory.
func (s *Store) Dir() string { return s.dir }

// Close closes the event log. Only the first call closes it; later calls,
// also after Remove, do nothing and return nil.
func (s *Store) Close() error {
	if s.closed {
		return nil
	}
	s.closed = true
	return s.events.Close()
}

// Remove closes the event log and deletes the run directory, for a run
// that did not start (§5.7). The state dir and runs/ are kept. It fails
// only if the directory could not be removed.
func (s *Store) Remove() error {
	_ = s.Close() // the log is deleted with the directory
	return os.RemoveAll(s.dir)
}

// SaveState writes state.json atomically: a temp file, then a rename. An
// error is its bare cause, without a path (§5.8).
func (s *Store) SaveState(st records.State) error {
	return bareCause(s.saveState(st))
}

func (s *Store) saveState(st records.State) error {
	b, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return err
	}
	b = append(b, '\n')
	tmp, err := os.CreateTemp(s.dir, ".state-*.json")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name()) // no-op once renamed
	if _, err := tmp.Write(b); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Chmod(tmp.Name(), 0o644); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), filepath.Join(s.dir, stateFileName))
}

// AppendEvent appends one line to events.jsonl. An error is its bare cause.
func (s *Store) AppendEvent(e records.Entry) error {
	b, err := json.Marshal(e)
	if err != nil {
		return err
	}
	_, err = s.events.Write(append(b, '\n'))
	return bareCause(err)
}

// bareCause drops the path from a file error: the engine reports a store
// error as "store error: <cause>", and the path is rail's own detail.
func bareCause(err error) error {
	var pe *os.PathError
	if errors.As(err, &pe) {
		return pe.Err
	}
	var le *os.LinkError
	if errors.As(err, &le) {
		return le.Err
	}
	return err
}

// StageFiles returns the sink for logs/<iteration>_<stage_id>.<attempt>.<stream>
// and schemas/<stage_id>.json.
func (s *Store) StageFiles(iteration int, stageID string) engine.StageFiles {
	return stageFiles{logDir: filepath.Join(s.dir, "logs"), prefix: fmt.Sprintf("%d_%s", iteration, stageID),
		schema: filepath.Join(s.dir, "schemas", stageID+".json")}
}

type stageFiles struct {
	logDir, prefix string
	schema         string // schemas/<stage_id>.json
}

func (f stageFiles) WriteSchema(data []byte) (string, error) {
	if err := os.MkdirAll(filepath.Dir(f.schema), 0o755); err != nil {
		return "", err
	}
	return f.schema, os.WriteFile(f.schema, data, 0o644)
}

func (f stageFiles) WriteLog(attempt int, stream string, data []byte) error {
	name := fmt.Sprintf("%s.%d.%s", f.prefix, attempt, stream)
	return os.WriteFile(filepath.Join(f.logDir, name), data, 0o644)
}
