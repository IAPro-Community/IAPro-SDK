// SPDX-License-Identifier: MIT

package skillscan

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestParseFrontmatterAndScanDir(t *testing.T) {
	raw := []byte("---\nname: my-skill\ndescription: \"Helper skill\"\n---\n# Body\n")
	meta, body, err := ParseFrontmatter(raw)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if meta["name"] != "my-skill" || meta["description"] != "Helper skill" {
		t.Fatalf("unexpected meta: %+v", meta)
	}
	if body != "# Body\n" {
		t.Fatalf("unexpected body: %q", body)
	}

	if _, _, err := ParseFrontmatter([]byte("---\nname: broken\n")); err == nil {
		t.Fatal("expected error for unterminated frontmatter")
	}

	root := t.TempDir()
	outside := t.TempDir()
	secret := filepath.Join(outside, "secret.txt")
	if err := os.WriteFile(secret, []byte("top-secret"), 0600); err != nil {
		t.Fatal(err)
	}
	skillDir := filepath.Join(root, "alpha")
	if err := os.MkdirAll(skillDir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(skillDir, "SKILL.md"), raw, 0600); err != nil {
		t.Fatal(err)
	}
	_ = os.Symlink(secret, filepath.Join(skillDir, "escape.txt"))

	cands, err := ScanDir(context.Background(), root, DefaultLimits())
	if err != nil {
		t.Fatalf("ScanDir error: %v", err)
	}
	if len(cands) != 1 || cands[0].Name != "my-skill" {
		t.Fatalf("unexpected candidates: %+v", cands)
	}
	for _, f := range cands[0].Files {
		if f == "escape.txt" {
			t.Fatal("symlink escaping root was included in candidate files")
		}
	}
}
