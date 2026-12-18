// SPDX-License-Identifier: MIT

package architecture

import (
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// Scan all first-party Go source, including platform-specific and test files.
// Build-selected imports alone would miss dependencies in other build tags.
func TestSDKDoesNotImportProductPackages(t *testing.T) {
	root := ".."
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() {
			switch entry.Name() {
			case ".git", "node_modules", "vendor", "testdata":
				// Third-party trees and fixture inputs are not first-party packages.
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") {
			return nil
		}
		file, err := parser.ParseFile(token.NewFileSet(), path, nil, parser.ImportsOnly)
		if err != nil {
			return err
		}
		for _, spec := range file.Imports {
			importPath, err := strconv.Unquote(spec.Path.Value)
			if err != nil {
				return err
			}
			lower := strings.ToLower(importPath)
			for _, product := range []string{"github.com/iapro-community/nexus", "github.com/iapro-community/calango"} {
				if lower == product || strings.HasPrefix(lower, product+"/") {
					t.Errorf("%s imports product package %q", path, importPath)
				}
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
