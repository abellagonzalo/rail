package cli

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"sort"
	"strings"

	"github.com/abellagonzalo/rail/internal/pipeline"
)

// inputError is one problem with the run's inputs (§2.2).
type inputError struct {
	code string
	msg  string
}

// splitInput splits an --input argument on its first `:=` or `=`,
// whichever comes first. isJSON reports a `:=`.
func splitInput(arg string) (key, value string, isJSON, ok bool) {
	i := strings.IndexByte(arg, '=')
	if i <= 0 {
		return "", "", false, false
	}
	if arg[i-1] == ':' {
		if i == 1 {
			return "", "", false, false
		}
		return arg[:i-1], arg[i+1:], true, true
	}
	return arg[:i], arg[i+1:], false, true
}

// resolveInputs applies §2.2: YAML default < --input-file < --input. It
// returns every declared input (null when it has no value) or every error.
// file is the --input-file path as given ("" for none); wd resolves it.
func resolveInputs(decl []pipeline.Input, args []string, file, wd string) (map[string]any, []inputError) {
	declared := map[string]bool{}
	for _, in := range decl {
		declared[in.Name] = true
	}
	var errs []inputError
	fail := func(code, format string, a ...any) {
		errs = append(errs, inputError{code, fmt.Sprintf(format, a...)})
	}

	cli := map[string]any{}
	for _, arg := range args {
		key, raw, isJSON, _ := splitInput(arg) // already checked by parseRunArgs
		_, dup := cli[key]
		if dup {
			fail("duplicate-input", "input %q is given more than once", key)
		}
		var v any = raw
		if isJSON {
			parsed, err := parseJSON([]byte(raw))
			if err != nil {
				fail("invalid-input-json", "input %q: invalid JSON: %v", key, err)
			}
			v = parsed
		}
		if dup {
			continue
		}
		cli[key] = v
		if !declared[key] {
			fail("undeclared-input", "input %q is not declared by the pipeline", key)
		}
	}

	fromFile := map[string]any{}
	if file != "" {
		src, err := os.ReadFile(abs(wd, file))
		var obj any
		switch {
		case err != nil:
			fail("invalid-input-file", "cannot read input file %s: %v", file, pathCause(err))
		default:
			if obj, err = parseJSON(src); err != nil {
				fail("invalid-input-file", "input file %s: invalid JSON: %v", file, err)
			} else if m, ok := obj.(map[string]any); !ok {
				fail("invalid-input-file", "input file %s must hold a JSON object", file)
			} else {
				fromFile = m
			}
		}
		keys := make([]string, 0, len(fromFile))
		for k := range fromFile {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			if !declared[k] {
				fail("undeclared-input", "input %q in %s is not declared by the pipeline", k, file)
			}
		}
	}

	values := map[string]any{}
	for _, in := range decl {
		v, ok := cli[in.Name]
		if !ok {
			v, ok = fromFile[in.Name]
		}
		if !ok {
			v, ok = in.Default, in.HasDefault
		}
		if !ok && in.Required {
			fail("missing-input", "input %q is required", in.Name)
		}
		values[in.Name] = v
	}
	if len(errs) > 0 {
		return nil, errs
	}
	return values, nil
}

// parseJSON parses b as exactly one JSON document.
func parseJSON(b []byte) (any, error) {
	dec := json.NewDecoder(bytes.NewReader(b))
	var v any
	if err := dec.Decode(&v); err != nil {
		if err == io.EOF {
			return nil, errors.New("empty")
		}
		return nil, err
	}
	if _, err := dec.Token(); err != io.EOF {
		return nil, errors.New("more than one JSON document")
	}
	return v, nil
}
