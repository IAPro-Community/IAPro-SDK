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

func TestNormalizePreservingRepeatedArgsKeepsAliasVectorsTogether(t *testing.T) {
	aliases := map[string]map[string][]string{
		"--local":      {"codex": {"--add-dir", "one"}},
		"--two-locals": {"codex": {"--add-dir", "one", "--add-dir", "two"}},
		"--mirror":     {"codex": {"--add-dir", "one"}},
	}
	tests := []struct {
		name       string
		args, want []string
	}{
		{"mixed alias then native", []string{"--local", "--add-dir", "two"}, []string{"--add-dir", "one", "--add-dir", "two"}},
		{"mixed native then alias", []string{"--add-dir", "two", "--local"}, []string{"--add-dir", "two", "--add-dir", "one"}},
		{"repeat pair inside alias", []string{"--two-locals"}, []string{"--add-dir", "one", "--add-dir", "two"}},
		{"identical alias expansions", []string{"--local", "--mirror", "--local"}, []string{"--add-dir", "one"}},
		{"repeated native value", []string{"--add-dir", "one", "--add-dir", "one"}, []string{"--add-dir", "one", "--add-dir", "one"}},
		{"positional equal to alias value", []string{"--local", "one"}, []string{"--add-dir", "one", "one"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := NormalizePreservingRepeatedArgs("codex", tc.args, aliases)
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("NormalizePreservingRepeatedArgs() = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestNormalizePreservingRepeatedArgsKeepsTerminatedArgumentsLiteral(t *testing.T) {
	aliases := map[string]map[string][]string{
		"--my-plan": {"agy": {"--mode", "plan"}},
	}
	args := []string{"--my-plan", "--", "--my-plan", "--effort=high", "--plan", "--plan", "--"}
	want := []string{"--mode", "plan", "--", "--my-plan", "--effort=high", "--plan", "--plan", "--"}
	if got := NormalizePreservingRepeatedArgs("agy", args, aliases); !reflect.DeepEqual(got, want) {
		t.Fatalf("NormalizePreservingRepeatedArgs() = %q, want %q", got, want)
	}
}
