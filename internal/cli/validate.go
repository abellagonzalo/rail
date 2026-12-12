package cli

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/abellagonzalo/rail/internal/pipeline"
	"github.com/abellagonzalo/rail/internal/validate"
)

// validateCommand is `rail validate <pipeline.yaml> [--json]` (§9.5).
func validateCommand(args []string, stdio Stdio) int {
	var file string
	asJSON := false
	for _, a := range args {
		switch {
		case a == "--json":
			asJSON = true
		case strings.HasPrefix(a, "-") && a != "-":
			name, _, _ := strings.Cut(a, "=")
			return usageError(stdio, fmt.Sprintf("unknown flag %s", name))
		case file != "":
			return usageError(stdio, fmt.Sprintf("validate: unexpected argument %q", a))
		default:
			file = a
		}
	}
	if file == "" {
		return usageError(stdio, "validate: missing pipeline file")
	}
	src, err := os.ReadFile(file)
	if err != nil {
		fmt.Fprintf(stdio.Err, "rail: cannot read pipeline file %s: %v\n", file, pathCause(err))
		return exitUsage
	}
	_, errs := validate.Validate(src)
	if asJSON {
		writeJSONErrors(stdio.Out, file, errs)
	} else {
		writeErrors(stdio.Err, file, errs)
	}
	if len(errs) > 0 {
		return exitUsage
	}
	return 0
}

// writeErrors prints validation errors in human form (§9.5).
func writeErrors(w io.Writer, file string, errs pipeline.Errors) {
	for _, e := range errs {
		fmt.Fprintf(w, "%s:%d:%d: %s [%s]\n", file, e.Line, e.Column, e.Message, e.Code)
	}
}

type jsonError struct {
	File    string `json:"file"`
	Line    int    `json:"line"`
	Column  int    `json:"column"`
	Code    string `json:"code"`
	Path    string `json:"path"`
	Message string `json:"message"`
}

// writeJSONErrors prints the `--json` form (§9.5).
func writeJSONErrors(w io.Writer, file string, errs pipeline.Errors) {
	out := struct {
		Valid  bool        `json:"valid"`
		Errors []jsonError `json:"errors"`
	}{Valid: len(errs) == 0, Errors: []jsonError{}}
	for _, e := range errs {
		out.Errors = append(out.Errors, jsonError{file, e.Line, e.Column, e.Code, e.Path, e.Message})
	}
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	_ = enc.Encode(out)
}
