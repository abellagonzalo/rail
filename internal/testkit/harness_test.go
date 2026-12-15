package testkit

import (
	"fmt"
	"path/filepath"
	"runtime"
	"testing"
)

// fatalTB records the first Fatal or Fatalf and stops the calling
// goroutine, as testing.T does, without failing the real test.
type fatalTB struct {
	testing.TB
	fatal string
}

func (f *fatalTB) Helper() {}
func (f *fatalTB) Fatal(args ...any) {
	f.fatal = fmt.Sprint(args...)
	runtime.Goexit()
}
func (f *fatalTB) Fatalf(format string, args ...any) {
	f.fatal = fmt.Sprintf(format, args...)
	runtime.Goexit()
}

// Rail in a package whose TestMain does not call Main fails the test,
// saying what to do, and builds nothing.
func TestRailWithoutMain(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("TMPDIR", tmp)

	// A build here would set binDir (unless an earlier test in this
	// process already built) and leave a rail-bin-* directory in tmp.
	built := binDir != ""
	rec := &fatalTB{TB: t}
	done := make(chan struct{})
	go func() {
		defer close(done)
		rail(rec, false)
	}()
	<-done

	want := "testkit.Rail: call testkit.Main(m) from this package's TestMain, or the build directory leaks"
	if rec.fatal != want {
		t.Errorf("fatal = %q, want %q", rec.fatal, want)
	}
	if !built && binDir != "" {
		t.Errorf("rail built into %s without Main", binDir)
	}
	leaked, err := filepath.Glob(filepath.Join(tmp, "rail-bin-*"))
	if err != nil {
		t.Fatal(err)
	}
	if len(leaked) != 0 {
		t.Errorf("build directories created: %v", leaked)
	}
}
