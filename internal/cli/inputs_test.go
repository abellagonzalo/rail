package cli

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/abellagonzalo/rail/internal/pipeline"
)

func TestResolveInputsWordsEmptyJSON(t *testing.T) {
	wd := t.TempDir()
	if err := os.WriteFile(filepath.Join(wd, "in.json"), []byte(" \n"), 0o644); err != nil {
		t.Fatal(err)
	}
	decl := []pipeline.Input{{Name: "x"}}
	_, errs := resolveInputs(decl, []string{"x:="}, "in.json", wd)
	want := []inputError{
		{"invalid-input-json", `input "x": invalid JSON: empty`},
		{"invalid-input-file", "input file in.json: invalid JSON: empty"},
	}
	if len(errs) != len(want) {
		t.Fatalf("errs = %+v, want %+v", errs, want)
	}
	for i := range want {
		if errs[i] != want[i] {
			t.Errorf("errs[%d] = %+v, want %+v", i, errs[i], want[i])
		}
	}
}
