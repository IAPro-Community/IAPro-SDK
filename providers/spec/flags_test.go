// SPDX-License-Identifier: MIT

package spec

import (
	"reflect"
	"testing"
)

func TestNormalizeAliasesAndRepeatedNativeArgs(t *testing.T) {
	aliases := map[string]map[string][]string{
		"--fast": {"agy": {"--effort", "low"}},
	}
	if got, want := Normalize("agy", []string{"--fast", "--fast"}, aliases), []string{"--effort", "low"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("Normalize() = %v, want %v", got, want)
	}

	got := NormalizePreservingRepeatedArgs("codex", []string{
		"--yolo", "--add-dir", "one", "--add-dir", "two",
		"--dangerously-bypass-approvals-and-sandbox",
	}, nil)
	want := []string{
		"--dangerously-bypass-approvals-and-sandbox",
		"--add-dir", "one", "--add-dir", "two",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("NormalizePreservingRepeatedArgs() = %v, want %v", got, want)
	}
}

func TestNormalizePreservingRepeatedArgsStillDeduplicatesAliases(t *testing.T) {
	aliases := map[string]map[string][]string{
		"--fast": {"agy": {"--effort", "low"}},
	}
	got := NormalizePreservingRepeatedArgs("agy", []string{"--fast", "--fast", "prompt"}, aliases)
	want := []string{"--effort", "low", "prompt"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("aliases must not repeat: got %v, want %v", got, want)
	}
}
