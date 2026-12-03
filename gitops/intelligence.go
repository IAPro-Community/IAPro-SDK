package gitops

import (
	"bytes"
	"encoding/json"
	"io"
	"regexp"
	"strings"
	"unicode/utf8"
)

var conventionalSubject = regexp.MustCompile(`^(feat|fix|docs|style|refactor|perf|test|build|ci|chore|revert)(\([a-zA-Z0-9._/-]+\))?!?: [^\r\n]+$`)

// CommitProposal is advisory data from a model or human. Groups select entire
// staged paths, not hunks. A rename is represented by its destination path.
// Nothing in this API can execute Git or dispatch a model.
type CommitProposal struct {
	Fingerprint string        `json:"fingerprint"`
	Groups      []CommitGroup `json:"groups"`
}

type CommitGroup struct {
	Message string   `json:"message"`
	Paths   []string `json:"paths"`
}

// ParseCommitProposal validates an untrusted JSON response against the exact
// staged observation and complete set of eligible paths supplied by the host.
// The host must bind those paths to the preview under its workspace lease,
// apply project conventions and approve each resulting staged state separately.
func ParseCommitProposal(raw []byte, preview StagedPreview, changes []Change) (CommitProposal, error) {
	if len(raw) == 0 || len(raw) > 64<<10 || !utf8.Valid(raw) ||
		!validOID(preview.Head) || !validFingerprint(preview.Fingerprint) || preview.Patch == "" {
		return CommitProposal{}, ErrInvalidPlan
	}
	if _, ok := SuggestStagedCommit(changes); !ok {
		return CommitProposal{}, ErrInvalidPlan
	}
	eligible := make(map[string]bool)
	for _, change := range changes {
		if change.Index == "" || change.Index == " " || change.Index == "?" || change.Index == "!" {
			continue
		}
		if !validPath(change.Path) || eligible[change.Path] {
			return CommitProposal{}, ErrInvalidPlan
		}
		eligible[change.Path] = true
	}
	var p CommitProposal
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&p); err != nil || decoder.Decode(new(any)) != io.EOF {
		return CommitProposal{}, ErrInvalidPlan
	}
	if p.Fingerprint != preview.Fingerprint {
		return CommitProposal{}, ErrStalePlan
	}
	if len(p.Groups) == 0 || len(p.Groups) > 32 {
		return CommitProposal{}, ErrInvalidPlan
	}
	for _, group := range p.Groups {
		if len(group.Paths) == 0 || len(group.Message) > 120 || strings.TrimSpace(group.Message) != group.Message ||
			!conventionalSubject.MatchString(group.Message) {
			return CommitProposal{}, ErrInvalidPlan
		}
		for _, r := range group.Message {
			if r < 32 || r == 127 {
				return CommitProposal{}, ErrInvalidPlan
			}
		}
		for _, p := range group.Paths {
			if !eligible[p] {
				return CommitProposal{}, ErrInvalidPlan
			}
			delete(eligible, p)
		}
	}
	if len(eligible) != 0 {
		return CommitProposal{}, ErrInvalidPlan
	}
	return p, nil
}

// SuggestBranch generates a conservative ASCII branch candidate from task
// metadata. The host verifies project policy and existing refs before use.
func SuggestBranch(kind, issue, title string) (string, error) {
	switch kind {
	case "feature", "fix", "docs", "refactor", "test", "chore":
	default:
		return "", ErrInvalidPlan
	}
	slug := func(s string) string {
		var b strings.Builder
		separator := false
		for _, r := range strings.ToLower(s) {
			if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
				if separator && b.Len() > 0 {
					b.WriteByte('-')
				}
				b.WriteRune(r)
				separator = false
			} else {
				separator = true
			}
			if b.Len() >= 64 {
				break
			}
		}
		return strings.Trim(b.String(), "-")
	}
	t := slug(title)
	i := slug(issue)
	if t == "" {
		return "", ErrInvalidPlan
	}
	if i != "" {
		t = i + "-" + t
	}
	return kind + "/" + t, nil
}
