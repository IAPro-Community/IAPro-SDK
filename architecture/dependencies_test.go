// SPDX-License-Identifier: MIT

package architecture

import (
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// TestSDKDoesNotImportProductPackages scans all first-party Go source files,
// including build-tagged and test files, rejecting any import of consumer
// products so IAPro-SDK remains a standalone reusable library.
func TestSDKDoesNotImportProductPackages(t *testing.T) {
	root := ".."
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() {
			switch entry.Name() {
			case ".git", "node_modules", "vendor", "testdata", "dist", "launcher-dist":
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

// TestSDKContainsNoProductDeploymentIDs verifies that live product Cloudflare
// account/database IDs and production domains do not leak into SDK source or
// configuration files.
func TestSDKContainsNoProductDeploymentIDs(t *testing.T) {
	forbidden := []string{
		"7f26f1ff5dae030b2c2b9d382f13c54a",
		"a0c5ae9e-6391-4fbf-a069-37e72808d630",
		"connect.nexus.iapro.club",
		"connect.calango.iapro.club",
	}
	root := ".."
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() {
			switch entry.Name() {
			case ".git", "node_modules", "vendor", "dist", "launcher-dist", "architecture":
				return filepath.SkipDir
			}
			return nil
		}
		base := entry.Name()
		// Historical markdown records are excluded; source/config/workflows must stay neutral.
		if strings.HasSuffix(base, ".md") {
			return nil
		}
		ext := strings.ToLower(filepath.Ext(base))
		switch ext {
		case ".go", ".toml", ".json", ".js", ".mjs", ".ts", ".mts", ".yml", ".yaml", ".sql":
		default:
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		content := string(data)
		for _, needle := range forbidden {
			if strings.Contains(content, needle) {
				t.Errorf("%s contains forbidden product deployment identifier %q", path, needle)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
