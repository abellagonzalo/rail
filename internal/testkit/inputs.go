package testkit

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// The packages Rail builds: rail and every helper of spec §11.3.
const (
	railPackage    = "./cmd/rail"
	helperPackages = "./internal/testkit/cmd/..."
)

// buildInputs returns, as absolute paths, what building railPackage and
// helperPackages reads from the module at root: go.mod, go.sum, the
// helpers' parent directory, and the directory, source files and embedded
// files of every package of this module they depend on. Packages from
// other modules are left out; go.sum pins them.
func buildInputs(root string) ([]string, error) {
	args := append([]string{"list", "-deps", "-json=Dir,Module,GoFiles,CgoFiles,EmbedFiles"}, railPackage, helperPackages)
	cmd := exec.Command("go", args...)
	cmd.Dir = root
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("go list: %v", errText(err))
	}
	inputs := []string{
		filepath.Join(root, "go.mod"),
		filepath.Join(root, "go.sum"),
		// The helpers' parent holds no package, so go list never names it,
		// but a helper added or removed there changes what is built.
		filepath.Join(root, filepath.FromSlash(strings.TrimSuffix(helperPackages, "/..."))),
	}
	seen := map[string]bool{}
	add := func(p string) {
		if !seen[p] {
			seen[p] = true
			inputs = append(inputs, p)
		}
	}
	dec := json.NewDecoder(bytes.NewReader(out))
	for {
		var pkg struct {
			Dir                           string
			Module                        *struct{ Main bool }
			GoFiles, CgoFiles, EmbedFiles []string
		}
		if err := dec.Decode(&pkg); errors.Is(err, io.EOF) {
			break
		} else if err != nil {
			return nil, fmt.Errorf("go list: %v", err)
		}
		if pkg.Module == nil || !pkg.Module.Main {
			continue
		}
		add(pkg.Dir)
		for _, files := range [][]string{pkg.GoFiles, pkg.CgoFiles, pkg.EmbedFiles} {
			for _, f := range files {
				p := filepath.Join(pkg.Dir, f)
				// An embedded file's directory too, so new files a
				// pattern would pick up count.
				add(filepath.Dir(p))
				add(p)
			}
		}
	}
	return inputs, nil
}

// trackBuildInputs opens every build input of the module at root, so that
// go test's cache, which records the files a test opens but not those its
// go build subprocess reads, reruns the tests once rail's source changes.
func trackBuildInputs(root string) error {
	inputs, err := buildInputs(root)
	if err != nil {
		return err
	}
	for _, p := range inputs {
		f, err := os.Open(p)
		if err != nil {
			return fmt.Errorf("tracking build inputs: %v", err)
		}
		f.Close()
	}
	return nil
}
