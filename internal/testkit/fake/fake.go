// Package fake holds what the issue-worker helper programs of spec §11.3
// share: recording side effects and failing.
package fake

import (
	"fmt"
	"os"
	"time"
)

// Record appends line to the file $FAKE_SIDE_EFFECTS.
func Record(line string) {
	path := os.Getenv("FAKE_SIDE_EFFECTS")
	if path == "" {
		Fail("FAKE_SIDE_EFFECTS is not set")
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		Fail("%v", err)
	}
	defer f.Close()
	if _, err := fmt.Fprintln(f, line); err != nil {
		Fail("%v", err)
	}
}

// Fail prints a message on stderr and exits 1.
func Fail(format string, args ...any) {
	fmt.Fprintf(os.Stderr, format+"\n", args...)
	os.Exit(1)
}

// Hang sleeps until the process is killed.
func Hang() {
	for {
		time.Sleep(time.Hour)
	}
}
