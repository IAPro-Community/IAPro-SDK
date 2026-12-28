// SPDX-License-Identifier: MIT

// Package skillscan provides pure, symlink-safe bounded directory discovery
// and YAML-subset frontmatter parsing for SKILL.md packages. Product hosts own
// import, installation, synchronization, and prompt-matching policies.
package skillscan

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

const skillFileName = "SKILL.md"

var (
	ErrInvalidRoot   = errors.New("skill scan root must be an existing directory")
	ErrSymlinkEscape = errors.New("symlink escapes skill scan root")
	ErrFrontmatter   = errors.New("invalid skill frontmatter")
	ErrLimitExceeded = errors.New("skill scan limit exceeded")
)

// Limits caps filesystem traversal and read sizes.
type Limits struct {
	MaxSkills     int
	MaxDepth      int
	MaxMDBytes    int64
	MaxSkillBytes int64
}

// DefaultLimits returns conservative defaults matching host safety policies.
func DefaultLimits() Limits {
	return Limits{
		MaxSkills:     256,
		MaxDepth:      6,
		MaxMDBytes:    256 << 10,
		MaxSkillBytes: 8 << 20,
	}
}

func (l Limits) normalized() Limits {
	def := DefaultLimits()
	if l.MaxSkills <= 0 {
		l.MaxSkills = def.MaxSkills
	}
	if l.MaxDepth <= 0 {
		l.MaxDepth = def.MaxDepth
	}
	if l.MaxMDBytes <= 0 {
		l.MaxMDBytes = def.MaxMDBytes
	}
	if l.MaxSkillBytes <= 0 {
		l.MaxSkillBytes = def.MaxSkillBytes
	}
	return l
}

// Candidate is a read-only description of a discovered SKILL.md directory.
type Candidate struct {
	Name        string            `json:"name"`
	Description string            `json:"description,omitempty"`
	RootDir     string            `json:"root_dir"`
	Files       []string          `json:"files"`
	Warnings    []string          `json:"warnings,omitempty"`
	Meta        map[string]string `json:"meta,omitempty"`
}

// ParseFrontmatter extracts a flat YAML-subset frontmatter block bounded by
// leading "---" lines and returns (metadata, body, error).
func ParseFrontmatter(data []byte) (map[string]string, string, error) {
	text := strings.ReplaceAll(string(data), "\r\n", "\n")
	if !strings.HasPrefix(text, "---\n") {
		return map[string]string{}, text, nil
	}
	rest := text[4:]
	idx := strings.Index(rest, "\n---\n")
	endLen := 5
	if idx < 0 {
		if strings.HasSuffix(rest, "\n---") {
			idx = len(rest) - 4
			endLen = 4
		} else {
			return nil, "", ErrFrontmatter
		}
	}
	header := rest[:idx]
	body := rest[idx+endLen:]
	meta := make(map[string]string)
	for _, rawLine := range strings.Split(header, "\n") {
		line := strings.TrimSpace(rawLine)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		key, val, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		key = strings.TrimSpace(key)
		val = strings.TrimSpace(val)
		if key == "" {
			continue
		}
		val = strings.Trim(val, `"'`)
		meta[key] = val
	}
	return meta, body, nil
}

// ScanDir walks root safely and returns sorted SKILL.md candidates.
// Symlinks pointing outside the canonical root directory are skipped and
// recorded as warnings (never followed).
func ScanDir(ctx context.Context, root string, limits Limits) ([]Candidate, error) {
	limits = limits.normalized()
	if strings.TrimSpace(root) == "" {
		return nil, ErrInvalidRoot
	}
	absRoot, err := filepath.Abs(root)
	if err != nil {
		return nil, ErrInvalidRoot
	}
	realRoot, err := filepath.EvalSymlinks(absRoot)
	if err != nil {
		return nil, ErrInvalidRoot
	}
	info, err := os.Stat(realRoot)
	if err != nil || !info.IsDir() {
		return nil, ErrInvalidRoot
	}

	var candidates []Candidate
	err = filepath.WalkDir(realRoot, func(path string, d fs.DirEntry, walkErr error) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if walkErr != nil {
			return nil
		}
		rel, err := filepath.Rel(realRoot, path)
		if err != nil {
			return nil
		}
		depth := 0
		if rel != "." {
			depth = strings.Count(rel, string(filepath.Separator)) + 1
		}
		if d.IsDir() && depth > limits.MaxDepth {
			return filepath.SkipDir
		}
		if d.Type()&os.ModeSymlink != 0 {
			if _, ok := resolveWithin(realRoot, path); !ok {
				return nil
			}
			return nil
		}
		if d.IsDir() || d.Name() != skillFileName {
			return nil
		}
		if len(candidates) >= limits.MaxSkills {
			return ErrLimitExceeded
		}
		cand, ok := inspectSkillFile(realRoot, filepath.Dir(path), path, limits)
		if ok {
			candidates = append(candidates, cand)
		}
		return nil
	})
	if err != nil && !errors.Is(err, ErrLimitExceeded) {
		return nil, err
	}
	sort.Slice(candidates, func(i, j int) bool {
		if candidates[i].Name != candidates[j].Name {
			return candidates[i].Name < candidates[j].Name
		}
		return candidates[i].RootDir < candidates[j].RootDir
	})
	return candidates, nil
}

func inspectSkillFile(realRoot, skillDir, mdPath string, limits Limits) (Candidate, bool) {
	info, err := os.Lstat(mdPath)
	if err != nil || info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
		return Candidate{}, false
	}
	if info.Size() > limits.MaxMDBytes {
		return Candidate{}, false
	}
	data, err := os.ReadFile(mdPath)
	if err != nil {
		return Candidate{}, false
	}
	var warnings []string
	meta, _, err := ParseFrontmatter(data)
	if err != nil {
		warnings = append(warnings, "invalid_frontmatter")
		meta = map[string]string{}
	}
	name := strings.TrimSpace(meta["name"])
	if name == "" {
		name = filepath.Base(skillDir)
	}
	var files []string
	var totalBytes int64
	_ = filepath.WalkDir(skillDir, func(p string, d fs.DirEntry, e error) error {
		if e != nil || d.IsDir() {
			return nil
		}
		if d.Type()&os.ModeSymlink != 0 {
			if _, ok := resolveWithin(realRoot, p); !ok {
				warnings = append(warnings, "symlink_escape_skipped")
			}
			return nil
		}
		fi, err := d.Info()
		if err != nil {
			return nil
		}
		totalBytes += fi.Size()
		if totalBytes > limits.MaxSkillBytes {
			warnings = append(warnings, "skill_size_limit_exceeded")
			return ErrLimitExceeded
		}
		if rel, err := filepath.Rel(skillDir, p); err == nil {
			files = append(files, filepath.ToSlash(rel))
		}
		return nil
	})
	sort.Strings(files)
	return Candidate{
		Name:        name,
		Description: strings.TrimSpace(meta["description"]),
		RootDir:     skillDir,
		Files:       files,
		Warnings:    warnings,
		Meta:        meta,
	}, true
}

func resolveWithin(realRoot, target string) (string, bool) {
	resolved, err := filepath.EvalSymlinks(target)
	if err != nil {
		return "", false
	}
	rel, err := filepath.Rel(realRoot, resolved)
	if err != nil {
		return "", false
	}
	if rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", false
	}
	return resolved, true
}
