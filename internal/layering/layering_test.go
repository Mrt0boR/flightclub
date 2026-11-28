// Package layering holds no code, only a test that keeps the core free of any
// front end. The terminal UI and the iOS binding both sit on top of the core;
// nothing in the core may reach back up into them.
package layering

import (
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// core lists the packages that must stay UI-free, relative to internal/.
var core = []string{
	"airports", "config", "eta", "history", "notify",
	"opensky", "session", "textfmt", "tracker", "version", "watch",
}

// forbidden import path prefixes for core packages.
var forbidden = []string{
	"github.com/charmbracelet/",
	"flighttrack/internal/tui",
	"flighttrack/internal/ui",
	"flighttrack/mobile",
}

func TestCoreImportsNoFrontEnd(t *testing.T) {
	for _, pkg := range core {
		dir := filepath.Join("..", pkg)
		files, err := filepath.Glob(filepath.Join(dir, "*.go"))
		if err != nil || len(files) == 0 {
			if _, statErr := os.Stat(dir); statErr != nil {
				t.Errorf("core package %s not found; update the list in layering_test.go", pkg)
			}
			continue
		}
		for _, f := range files {
			parsed, err := parser.ParseFile(token.NewFileSet(), f, nil, parser.ImportsOnly)
			if err != nil {
				t.Fatalf("%s: %v", f, err)
			}
			for _, imp := range parsed.Imports {
				path, _ := strconv.Unquote(imp.Path.Value)
				for _, bad := range forbidden {
					if strings.HasPrefix(path, bad) {
						t.Errorf("%s imports %s: core packages must not depend on a front end", f, path)
					}
				}
			}
		}
	}
}
