// SPDX-License-Identifier: MIT

package runtime

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestEnhancedPATHForHomesPrioritizesEveryHome(t *testing.T) {
	first := t.TempDir()
	second := t.TempDir()
	firstBin := filepath.Join(first, ".local", "bin")
	secondBin := filepath.Join(second, ".bun", "bin")
	for _, dir := range []string{firstBin, secondBin} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}

	got := EnhancedPATHForHomes([]string{first, "", second})
	parts := strings.Split(got, string(os.PathListSeparator))
	firstIndex, secondIndex := -1, -1
	for i, part := range parts {
		switch part {
		case firstBin:
			firstIndex = i
		case secondBin:
			secondIndex = i
		}
	}
	if firstIndex < 0 || secondIndex < 0 {
		t.Fatalf("expected both home toolchain dirs in PATH, got %q", got)
	}
	if firstIndex > secondIndex {
		t.Fatalf("real home must be prioritized over profile home: %q", got)
	}
}

func TestEnhancedPATHDropsRelativeEntries(t *testing.T) {
	home := t.TempDir()
	bin := filepath.Join(home, ".local", "bin")
	if err := os.MkdirAll(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	// Relative extra dir and a relative inherited PATH entry (".") must not
	// survive into the child PATH, even though "." exists.
	t.Setenv("PATH", "."+string(os.PathListSeparator)+"relative/bin"+string(os.PathListSeparator)+bin)
	got := EnhancedPATHForHomes([]string{home}, "relative/extra", ".")
	for _, part := range strings.Split(got, string(os.PathListSeparator)) {
		if !filepath.IsAbs(part) {
			t.Fatalf("relative PATH entry %q survived in %q", part, got)
		}
	}
	if !strings.Contains(got, bin) {
		t.Fatalf("absolute home bin missing from %q", got)
	}
}
