// SPDX-License-Identifier: MIT

package ospty

import (
	"strings"
	"testing"
)

func TestBuildWindowsCommandLineDirectExecutable(t *testing.T) {
	got, err := buildWindowsCommandLine(`C:\Program Files\App\tool.exe`, []string{"--flag", "hello world", "", `a"b\c\`}, func(string) string {
		t.Fatal("getenv must not be called for direct executables")
		return ""
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if strings.Contains(got, " /d /s /c ") {
		t.Fatalf("direct executable must not be wrapped in ComSpec: %q", got)
	}
	want := `"C:\Program Files\App\tool.exe" --flag "hello world" "" "a\"b\c\\"`
	if got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func TestBuildWindowsCommandLineWrapsCmdAndBatShims(t *testing.T) {
	env := map[string]string{
		"COMSPEC": `C:\Windows\System32\cmd.exe`,
	}
	getenv := func(k string) string { return env[k] }

	for _, shim := range []string{
		`C:\Users\dev\AppData\Roaming\npm\codex.cmd`,
		`C:\Users\dev\scripts\run tool.BAT`,
	} {
		got, err := buildWindowsCommandLine(shim, []string{"--help", "two words"}, getenv)
		if err != nil {
			t.Fatalf("shim %q failed: %v", shim, err)
		}
		if !strings.HasPrefix(got, `"C:\Windows\System32\cmd.exe" /d /s /c "`) {
			t.Fatalf("shim %q missing hardened cmd.exe wrapper: %q", shim, got)
		}
		if !strings.HasSuffix(got, `"`) {
			t.Fatalf("shim %q missing closing quote: %q", shim, got)
		}
		if !strings.Contains(got, shim) || !strings.Contains(got, "--help") || !strings.Contains(got, `"two words"`) {
			t.Fatalf("shim %q missing expected args in %q", shim, got)
		}
	}
}

func TestBuildWindowsCommandLineRejectsUntrustedComspec(t *testing.T) {
	for _, bad := range []string{
		`\\attacker\share\cmd.exe`,
		`//attacker/share/cmd.exe`,
		`C:\evil\fake.exe`,
		`cmd.exe`,
	} {
		env := map[string]string{
			"COMSPEC":    bad,
			"SystemRoot": `C:\Windows`,
		}
		got, err := buildWindowsCommandLine(`C:\tools\cli.cmd`, []string{"ok"}, func(k string) string { return env[k] })
		if err != nil {
			t.Fatalf("COMSPEC=%q should fall back to SystemRoot, got error: %v", bad, err)
		}
		if !strings.HasPrefix(got, `"C:\Windows\System32\cmd.exe" /d /s /c "`) {
			t.Fatalf("COMSPEC=%q did not fall back to SystemRoot: %q", bad, got)
		}
	}
}

func TestBuildWindowsCommandLineFailsClosedWithoutTrustedCmd(t *testing.T) {
	env := map[string]string{
		"COMSPEC":    `\\evil\share\cmd.exe`,
		"SystemRoot": `\\evil\windows`,
	}
	if _, err := buildWindowsCommandLine(`C:\tools\cli.cmd`, nil, func(k string) string { return env[k] }); err == nil {
		t.Fatal("expected error when both COMSPEC and SystemRoot are untrusted")
	}
}
