package proc_test

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/abellagonzalo/rail/internal/proc"
)

func TestSpawnCapturesStreamsExitCodeCwdAndEnv(t *testing.T) {
	dir := t.TempDir()
	res, err := proc.New().Spawn(context.Background(),
		[]string{"sh", "-c", `pwd; echo "$GREETING" >&2; read x || echo "stdin empty"; exit 4`},
		dir, []string{"PATH=" + os.Getenv("PATH"), "GREETING=hello"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := string(res.Stdout), dir+"\nstdin empty\n"; got != want {
		t.Errorf("stdout = %q, want %q", got, want)
	}
	if string(res.Stderr) != "hello\n" {
		t.Errorf("stderr = %q", res.Stderr)
	}
	if res.ExitCode == nil || *res.ExitCode != 4 {
		t.Errorf("exit code = %v", res.ExitCode)
	}
}

func TestSpawnStopsOnContextEnd(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	begin := time.Now()
	res, err := proc.New().Spawn(ctx, []string{"sh", "-c", "sleep 30"}, t.TempDir(),
		[]string{"PATH=" + os.Getenv("PATH")}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if res.ExitCode != nil {
		t.Errorf("exit code = %d, want nil (killed)", *res.ExitCode)
	}
	if time.Since(begin) > 10*time.Second {
		t.Errorf("took %s", time.Since(begin))
	}
}

func TestSpawnFailsToStartInMissingDir(t *testing.T) {
	_, err := proc.New().Spawn(context.Background(), []string{"sh", "-c", "true"}, "/does/not/exist",
		[]string{"PATH=" + os.Getenv("PATH")}, nil)
	if err == nil {
		t.Error("expected a start error")
	}
}
