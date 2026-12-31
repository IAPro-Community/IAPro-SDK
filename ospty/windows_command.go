// SPDX-License-Identifier: MIT

package ospty

import (
	"fmt"
	"strings"
)

// isWindowsShellShim reports whether path points to a .cmd or .bat script
// (handling both Windows and POSIX separators) that CreateProcessW cannot
// execute directly without wrapping through cmd.exe.
func isWindowsShellShim(path string) bool {
	base := path
	if i := strings.LastIndexAny(base, `\/`); i >= 0 {
		base = base[i+1:]
	}
	lower := strings.ToLower(base)
	return strings.HasSuffix(lower, ".cmd") || strings.HasSuffix(lower, ".bat")
}

// isWindowsLocalDrivePath reports whether path is an absolute Windows path on
// a local drive letter, excluding UNC network shares such as \\host\share or
// //host/share.
func isWindowsLocalDrivePath(path string) bool {
	if strings.HasPrefix(path, `\\`) || strings.HasPrefix(path, "//") {
		return false
	}
	if len(path) >= 3 && path[1] == ':' && (path[2] == '\\' || path[2] == '/') {
		c := path[0]
		return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
	}
	return false
}

// isWindowsLauncherName reports whether path's base name (under either
// separator) equals name, case-insensitively.
func isWindowsLauncherName(path, name string) bool {
	base := path
	if i := strings.LastIndexAny(base, `\/`); i >= 0 {
		base = base[i+1:]
	}
	return strings.EqualFold(base, name)
}

// windowsCmdLauncher returns a validated cmd.exe path. COMSPEC / ComSpec is
// honored only when it is a local drive-letter Windows path whose base name is
// cmd.exe (never a UNC path). Otherwise SystemRoot\System32\cmd.exe is used;
// if neither is trustworthy, it fails closed with an error.
func windowsCmdLauncher(getenv func(string) string) (string, error) {
	for _, key := range []string{"COMSPEC", "ComSpec"} {
		if comspec := strings.TrimSpace(getenv(key)); comspec != "" &&
			isWindowsLocalDrivePath(comspec) && isWindowsLauncherName(comspec, "cmd.exe") {
			return comspec, nil
		}
	}
	if root := strings.TrimSpace(getenv("SystemRoot")); isWindowsLocalDrivePath(root) {
		sep := `\`
		if strings.Contains(root, "/") && !strings.Contains(root, `\`) {
			sep = "/"
		}
		return strings.TrimRight(root, `\/`) + sep + "System32" + sep + "cmd.exe", nil
	}
	return "", fmt.Errorf("ospty: cannot locate a trusted cmd.exe: COMSPEC and SystemRoot are unset or invalid")
}

// escapeWindowsArg quotes an argument following Windows CreateProcessW rules
// (matching syscall.EscapeArg, available on all OSes for cross-OS testing).
func escapeWindowsArg(s string) string {
	if len(s) == 0 {
		return `""`
	}
	needsQuote := false
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '"', '\\', ' ', '\t':
			needsQuote = true
		}
	}
	if !needsQuote {
		return s
	}
	var b strings.Builder
	b.WriteByte('"')
	for i := 0; i < len(s); {
		backslashes := 0
		for i < len(s) && s[i] == '\\' {
			backslashes++
			i++
		}
		if i == len(s) {
			b.WriteString(strings.Repeat(`\`, backslashes*2))
			break
		}
		if s[i] == '"' {
			b.WriteString(strings.Repeat(`\`, backslashes*2+1))
			b.WriteByte('"')
		} else {
			b.WriteString(strings.Repeat(`\`, backslashes))
			b.WriteByte(s[i])
		}
		i++
	}
	b.WriteByte('"')
	return b.String()
}

// buildWindowsCommandLine builds a CreateProcessW command line for path and
// args. Windows shell shims (.cmd/.bat) are wrapped through a validated
// cmd.exe using /d /s /c "...".
func buildWindowsCommandLine(path string, args []string, getenv func(string) string) (string, error) {
	parts := make([]string, 0, len(args)+1)
	parts = append(parts, escapeWindowsArg(path))
	for _, a := range args {
		parts = append(parts, escapeWindowsArg(a))
	}
	payload := strings.Join(parts, " ")
	if !isWindowsShellShim(path) {
		return payload, nil
	}
	comspec, err := windowsCmdLauncher(getenv)
	if err != nil {
		return "", err
	}
	return escapeWindowsArg(comspec) + ` /d /s /c "` + payload + `"`, nil
}
