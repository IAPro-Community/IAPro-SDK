// SPDX-License-Identifier: MIT
// Derived from IAPro Nexus; see NOTICE.

package runtime

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

// ResolvedCommand describes the artifact selected for a provider and the
// launcher required to execute it on the current operating system.
type ResolvedCommand struct {
	ArtifactPath  string   `json:"artifact_path"`
	LauncherPath  string   `json:"launcher_path"`
	PrefixArgs    []string `json:"prefix_args,omitempty"`
	Kind          string   `json:"kind"`
	SearchedPaths []string `json:"searched_paths,omitempty"`
}

const (
	CommandExecutable = "executable"
	CommandCmd        = "cmd"
	CommandBatch      = "batch"
	CommandPowerShell = "powershell"
)

// ResolveCommand finds a provider artifact and describes how it must be
// launched. On Windows PATHEXT and common npm/user bins are considered in a
// deterministic order; on Unix it preserves the existing PATH behavior.
//
// Security contract: kinds CommandCmd and CommandBatch launch through
// cmd.exe /C, which reparses the whole command line. Arguments appended
// after PrefixArgs are therefore NOT inert argv data on that path: shell
// metacharacters (&, |, %VAR%, quotes) in prompts or flags can change the
// command. Hosts must prefer executable or npm-shim artifacts and must not
// pass untrusted arguments through a cmd/batch launcher. CommandPowerShell
// runs with -NoProfile -NonInteractive so profile scripts cannot inject
// code into the launch.
func ResolveCommand(name string) (ResolvedCommand, error) {
	return resolveCommand(name, runtime.GOOS, os.Getenv, os.Stat, exec.LookPath)
}

func resolveCommand(name, goos string, getenv func(string) string, stat func(string) (os.FileInfo, error), lookPath func(string) (string, error)) (ResolvedCommand, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return ResolvedCommand{}, fmt.Errorf("executable name is empty")
	}

	searched := make([]string, 0, 12)
	if goos != "windows" {
		path, err := lookPath(name)
		if err != nil {
			return ResolvedCommand{SearchedPaths: searched}, err
		}
		return ResolvedCommand{ArtifactPath: path, LauncherPath: path, Kind: CommandExecutable, SearchedPaths: []string{path}}, nil
	}

	pathext := splitPathList(getenv("PATHEXT"), windowsListSeparator)
	if len(pathext) == 0 {
		pathext = []string{".COM", ".EXE", ".BAT", ".CMD", ".PS1"}
	}
	candidates := windowsCandidates(name, getenv, pathext, goos)
	for _, candidate := range candidates {
		searched = append(searched, candidate)
		info, err := stat(candidate)
		if err != nil || info.IsDir() {
			continue
		}
		resolved, err := windowsResolved(candidate, getenv, lookPath, pathext)
		if err != nil {
			return ResolvedCommand{SearchedPaths: searched}, err
		}
		return resolved, nil
	}
	return ResolvedCommand{SearchedPaths: searched}, exec.ErrNotFound
}

func windowsCandidates(name string, getenv func(string) string, pathext []string, goos string) []string {
	if filepath.IsAbs(name) || strings.ContainsAny(name, `\/`) {
		return withExtensions(name, pathext)
	}
	paths := splitPathList(getenv("PATH"), pathListSeparatorForGOOS(goos))
	for _, candidate := range []struct {
		key  string
		tail []string
	}{
		{"APPDATA", []string{"npm"}},
		{"LOCALAPPDATA", []string{"Programs"}},
		{"USERPROFILE", []string{"AppData", "Roaming", "npm"}},
	} {
		if root := getenv(candidate.key); filepath.IsAbs(root) {
			paths = append(paths, filepath.Join(append([]string{root}, candidate.tail...)...))
		}
	}
	var candidates []string
	for _, dir := range paths {
		if !filepath.IsAbs(dir) {
			continue
		}
		candidates = append(candidates, withExtensions(filepath.Join(dir, name), pathext)...)
	}
	return dedupeStrings(candidates)
}

func withExtensions(path string, pathext []string) []string {
	if strings.Contains(filepath.Base(path), ".") {
		return []string{path}
	}
	// On Windows, extensionless files in npm's global bin directory are often
	// POSIX shell shims. Prefer PATHEXT candidates such as .cmd/.exe so the
	// launcher never passes those text scripts directly to CreateProcessW.
	result := make([]string, 0, len(pathext)+1)
	for _, ext := range pathext {
		result = append(result, path+strings.ToLower(ext))
	}
	return append(result, path)
}

func windowsResolved(artifact string, getenv func(string) string, lookPath func(string) (string, error), _ []string) (ResolvedCommand, error) {
	ext := strings.ToLower(filepath.Ext(artifact))
	switch ext {
	case ".cmd":
		if launcher, prefix, ok := resolveWindowsNPMShellShim(artifact, lookPath); ok {
			return ResolvedCommand{ArtifactPath: artifact, LauncherPath: launcher, PrefixArgs: prefix, Kind: CommandCmd}, nil
		}
		launcher, err := windowsCmdLauncher(getenv)
		if err != nil {
			return ResolvedCommand{}, err
		}
		return ResolvedCommand{ArtifactPath: artifact, LauncherPath: launcher, PrefixArgs: []string{"/D", "/S", "/C", artifact}, Kind: CommandCmd}, nil
	case ".bat":
		launcher, err := windowsCmdLauncher(getenv)
		if err != nil {
			return ResolvedCommand{}, err
		}
		return ResolvedCommand{ArtifactPath: artifact, LauncherPath: launcher, PrefixArgs: []string{"/D", "/S", "/C", artifact}, Kind: CommandBatch}, nil
	case ".ps1":
		launcher := "pwsh.exe"
		if path, err := lookPath(launcher); err == nil && isWindowsLauncherName(path, "pwsh.exe") {
			launcher = path
		} else if path, err := lookPath("powershell.exe"); err == nil && isWindowsLauncherName(path, "powershell.exe") {
			launcher = path
		}
		// -NoProfile prevents profile scripts from running code before the
		// artifact; -NonInteractive prevents prompt-based hangs/injection.
		return ResolvedCommand{ArtifactPath: artifact, LauncherPath: launcher, PrefixArgs: []string{"-NoProfile", "-NonInteractive", "-File", artifact}, Kind: CommandPowerShell}, nil
	default:
		return ResolvedCommand{ArtifactPath: artifact, LauncherPath: artifact, Kind: CommandExecutable}, nil
	}
}

// windowsCmdLauncher returns a validated cmd.exe path. COMSPEC comes from
// the environment and is attacker-influencable in some host setups, so it is
// only honored when it is a local drive-letter Windows-absolute path whose
// base name is exactly cmd.exe (never a UNC network share). Otherwise
// SystemRoot\System32\cmd.exe is used; if neither is trustworthy the
// resolution fails closed instead of searching PATH for a bare "cmd.exe"
// that a workspace directory could shadow.
func windowsCmdLauncher(getenv func(string) string) (string, error) {
	if comspec := strings.TrimSpace(getenv("COMSPEC")); comspec != "" &&
		isWindowsLocalDrivePath(comspec) && isWindowsLauncherName(comspec, "cmd.exe") {
		return comspec, nil
	}
	// An invalid COMSPEC is ignored (never executed) and the System32
	// fallback below is tried instead.
	if root := strings.TrimSpace(getenv("SystemRoot")); isWindowsLocalDrivePath(root) {
		sep := `\`
		if strings.Contains(root, "/") && !strings.Contains(root, `\`) {
			sep = "/"
		}
		return strings.TrimRight(root, `\/`) + sep + "System32" + sep + "cmd.exe", nil
	}
	return "", fmt.Errorf("cannot locate a trusted cmd.exe: COMSPEC and SystemRoot are unset or invalid")
}

// isWindowsLocalDrivePath reports whether path is an absolute Windows path on
// a local drive letter (excluding UNC network shares such as \\host\share or
// //host/share), independent of the host OS running this code.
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

// windowsListSeparator is the PATH/PATHEXT list separator on Windows.
// It is a constant (not os.PathListSeparator) because resolveCommand can
// target Windows while the host runs another OS (e.g. in tests).
const windowsListSeparator = ";"

// pathListSeparatorForGOOS returns the PATH list separator for the target
// OS, so cross-compiled/simulated resolution never inherits the host value.
func pathListSeparatorForGOOS(goos string) string {
	if goos == "windows" {
		return windowsListSeparator
	}
	return ":"
}

func splitPathList(value, separator string) []string {
	if strings.TrimSpace(value) == "" {
		return nil
	}
	parts := strings.Split(value, separator)
	result := make([]string, 0, len(parts))
	for _, part := range parts {
		if value := strings.TrimSpace(part); value != "" {
			result = append(result, value)
		}
	}
	return result
}

func dedupeStrings(values []string) []string {
	seen := make(map[string]struct{}, len(values))
	result := make([]string, 0, len(values))
	for _, value := range values {
		if _, ok := seen[value]; ok {
			continue
		}
		seen[value] = struct{}{}
		result = append(result, value)
	}
	return result
}

// resolveWindowsNPMShellShim extracts the real target from an npm-generated
// .cmd shim. Provider prompts then stay argv data instead of being reparsed by
// cmd.exe, which is critical for prompts containing shell metacharacters.
func resolveWindowsNPMShellShim(path string, lookPath func(string) (string, error)) (string, []string, bool) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return "", nil, false
	}
	dir := filepath.Dir(path)
	var script string
	var executable string
	for _, sourceLine := range strings.Split(string(raw), "\n") {
		line := sourceLine
		for {
			start := strings.IndexByte(line, '"')
			if start < 0 {
				break
			}
			line = line[start+1:]
			end := strings.IndexByte(line, '"')
			if end < 0 {
				break
			}
			candidate := strings.TrimSpace(line[:end])
			line = line[end+1:]
			candidate = expandWindowsShimDir(candidate, dir)
			lower := strings.ToLower(candidate)
			switch {
			case strings.HasSuffix(lower, ".js"):
				script = candidate
			case strings.HasSuffix(lower, ".exe") && !strings.EqualFold(filepath.Base(candidate), "node.exe"):
				executable = candidate
			}
		}
	}
	if script != "" {
		for _, candidate := range []string{filepath.Join(dir, "node.exe"), "node.exe", "node"} {
			if candidate == filepath.Join(dir, "node.exe") {
				if info, statErr := os.Stat(candidate); statErr == nil && !info.IsDir() {
					return candidate, []string{script}, true
				}
				continue
			}
			if resolved, lookErr := lookPath(candidate); lookErr == nil && strings.TrimSpace(resolved) != "" {
				return resolved, []string{script}, true
			}
		}
		return "", nil, false
	}
	if executable != "" {
		if info, statErr := os.Stat(executable); statErr == nil && !info.IsDir() {
			return executable, nil, true
		}
	}
	return "", nil, false
}

func expandWindowsShimDir(value, dir string) string {
	for _, token := range []string{"%~dp0", "%~dP0", "%dp0%", "%DP0%"} {
		value = strings.ReplaceAll(value, token, dir+string(filepath.Separator))
	}
	// Tests may simulate a Windows shim on a non-Windows host. Normalize the
	// shim's backslash separators to the host filesystem only after %~dp0 is
	// expanded; production Windows keeps native separators unchanged.
	if runtime.GOOS != "windows" {
		value = strings.ReplaceAll(value, "\\", string(filepath.Separator))
	}
	return filepath.Clean(value)
}
