package cli

import (
	"fmt"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/abellagonzalo/rail/internal/engine"
	"github.com/abellagonzalo/rail/internal/proc"
	"github.com/abellagonzalo/rail/internal/store"
)

// seams are the hidden test seams of §11.2, or their real counterparts.
type seams struct {
	clock  engine.Clock
	random string        // run-id suffix
	grace  time.Duration // both waits of the stop sequence (§7.2)
	// failRemove makes removing a not-started run's directory (§5.7) keep
	// the directory and fail (RAIL_TEST_FAIL_REMOVE).
	failRemove bool
}

var hex6 = regexp.MustCompile(`^[0-9a-f]{6}$`)

func readSeams(env []string) (seams, error) {
	s := seams{clock: realClock{}, grace: proc.DefaultGrace}
	vars := map[string]string{}
	for _, kv := range env {
		if k, v, ok := strings.Cut(kv, "="); ok {
			vars[k] = v
		}
	}
	if v, ok := vars["RAIL_TEST_CLOCK"]; ok {
		c, err := parseTestClock(v)
		if err != nil {
			return s, fmt.Errorf("invalid RAIL_TEST_CLOCK %q: %v", v, err)
		}
		s.clock = c
	}
	if v, ok := vars["RAIL_TEST_STOP_GRACE"]; ok {
		d, err := time.ParseDuration(v)
		if err != nil || d <= 0 {
			return s, fmt.Errorf("invalid RAIL_TEST_STOP_GRACE %q: want a positive duration", v)
		}
		s.grace = d
	}
	if v, ok := vars["RAIL_TEST_FAIL_REMOVE"]; ok {
		if v != "1" {
			return s, fmt.Errorf("invalid RAIL_TEST_FAIL_REMOVE %q: want 1", v)
		}
		s.failRemove = true
	}
	if v, ok := vars["RAIL_TEST_RANDOM"]; ok {
		if !hex6.MatchString(v) {
			return s, fmt.Errorf("invalid RAIL_TEST_RANDOM %q: want 6 lowercase hex characters", v)
		}
		s.random = v
	} else {
		r, err := store.RandomSuffix()
		if err != nil {
			return s, err
		}
		s.random = r
	}
	return s, nil
}

type realClock struct{}

func (realClock) Now() time.Time { return time.Now() }

// testClock returns its start time, then advances by step on every read.
type testClock struct {
	mu   sync.Mutex
	next time.Time
	step time.Duration
}

func parseTestClock(v string) (*testClock, error) {
	startStr, stepStr, ok := strings.Cut(v, ",")
	if !ok {
		return nil, fmt.Errorf("want <RFC3339 start>,<step>")
	}
	start, err := time.Parse(time.RFC3339Nano, startStr)
	if err != nil {
		return nil, err
	}
	step, err := time.ParseDuration(stepStr)
	if err != nil {
		return nil, err
	}
	return &testClock{next: start, step: step}, nil
}

func (c *testClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	t := c.next
	c.next = c.next.Add(c.step)
	return t
}
