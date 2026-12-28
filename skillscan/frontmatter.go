// SPDX-License-Identifier: MIT
// Strict YAML-subset frontmatter parser adapted from IAPro Calango internal/skills/frontmatter.go; see NOTICE.

package skillscan

import (
	"bytes"
	"errors"
	"regexp"
	"strconv"
	"strings"
)

// ErrNoFrontmatter marks a SKILL.md that does not start with a frontmatter block.
var ErrNoFrontmatter = errors.New("missing skill frontmatter")

var frontmatterKey = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.-]*$`)

// ParseFrontmatterStrict extracts a flat YAML-subset frontmatter block bounded
// by leading "---" lines and closed by "---" or "...". Unlike ParseFrontmatter,
// a file without a leading frontmatter block returns ErrNoFrontmatter.
// It never evaluates YAML tags, anchors, or aliases.
func ParseFrontmatterStrict(data []byte) (map[string]string, string, error) {
	trimmed := bytes.TrimPrefix(data, []byte("\xef\xbb\xbf"))
	text := strings.ReplaceAll(string(trimmed), "\r\n", "\n")
	lines := strings.Split(text, "\n")
	if len(lines) == 0 || strings.TrimRight(lines[0], " ") != "---" {
		return nil, text, ErrNoFrontmatter
	}
	end := -1
	for i := 1; i < len(lines); i++ {
		if l := strings.TrimRight(lines[i], " "); l == "---" || l == "..." {
			end = i
			break
		}
	}
	if end < 0 {
		return nil, "", ErrFrontmatter
	}
	meta, err := parseFrontmatterBlock(lines[1:end])
	if err != nil {
		return nil, "", err
	}
	body := strings.Join(lines[end+1:], "\n")
	return meta, body, nil
}

func parseFrontmatterBlock(lines []string) (map[string]string, error) {
	fields := map[string]string{}
	for i := 0; i < len(lines); i++ {
		line := lines[i]
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		if strings.HasPrefix(line, "\t") || strings.HasPrefix(line, " ") {
			return nil, ErrFrontmatter
		}
		key, rest, ok := strings.Cut(line, ":")
		key = strings.TrimSpace(key)
		if !ok || !frontmatterKey.MatchString(key) {
			return nil, ErrFrontmatter
		}
		if _, dup := fields[key]; dup {
			return nil, ErrFrontmatter
		}
		if rest != "" && rest[0] != ' ' {
			return nil, ErrFrontmatter
		}
		value := strings.TrimSpace(rest)
		var nested []string
		for i+1 < len(lines) {
			next := lines[i+1]
			if strings.TrimSpace(next) == "" {
				nested = append(nested, "")
				i++
				continue
			}
			if strings.HasPrefix(next, "\t") {
				return nil, ErrFrontmatter
			}
			if !strings.HasPrefix(next, " ") && !strings.HasPrefix(next, "- ") && next != "-" {
				break
			}
			nested = append(nested, next)
			i++
		}
		for len(nested) > 0 && nested[len(nested)-1] == "" {
			nested = nested[:len(nested)-1]
		}
		parsed, err := parseFrontmatterScalar(value, nested)
		if err != nil {
			return nil, err
		}
		fields[key] = parsed
	}
	return fields, nil
}

func parseFrontmatterScalar(value string, nested []string) (string, error) {
	switch {
	case value == "":
		return "", nil
	case value[0] == '|' || value[0] == '>':
		header := value[1:]
		if i := strings.Index(header, "#"); i >= 0 {
			header = header[:i]
		}
		header = strings.TrimSpace(header)
		if strings.Trim(header, "+-0123456789") != "" {
			return "", ErrFrontmatter
		}
		return parseFrontmatterBlockScalar(value[0] == '>', strings.Contains(header, "-"), nested)
	case len(nested) > 0:
		parts := []string{value}
		for _, n := range nested {
			parts = append(parts, strings.TrimSpace(n))
		}
		value = strings.Join(parts, " ")
	}
	switch value[0] {
	case '"':
		out, err := strconv.Unquote(value)
		if err != nil {
			return "", ErrFrontmatter
		}
		return out, nil
	case '\'':
		if len(value) < 2 || value[len(value)-1] != '\'' {
			return "", ErrFrontmatter
		}
		return strings.ReplaceAll(value[1:len(value)-1], "''", "'"), nil
	case '&', '*', '!':
		return "", ErrFrontmatter
	case '[', '{':
		return value, nil
	}
	if i := strings.Index(value, " #"); i >= 0 {
		value = strings.TrimSpace(value[:i])
	}
	return value, nil
}

func parseFrontmatterBlockScalar(folded, strip bool, nested []string) (string, error) {
	indent := -1
	for _, n := range nested {
		if n == "" {
			continue
		}
		w := len(n) - len(strings.TrimLeft(n, " "))
		if indent < 0 || w < indent {
			indent = w
		}
	}
	if indent <= 0 {
		if len(nested) == 0 {
			return "", nil
		}
		return "", ErrFrontmatter
	}
	out := make([]string, 0, len(nested))
	for _, n := range nested {
		if n == "" {
			out = append(out, "")
			continue
		}
		out = append(out, n[indent:])
	}
	var text string
	if folded {
		var b strings.Builder
		for i, l := range out {
			switch {
			case i == 0:
			case l == "" || out[i-1] == "":
				b.WriteString("\n")
			default:
				b.WriteString(" ")
			}
			b.WriteString(l)
		}
		text = b.String()
	} else {
		text = strings.Join(out, "\n")
	}
	text = strings.TrimRight(text, "\n")
	if strip {
		return text, nil
	}
	return text + "\n", nil
}
