package gitops

import (
	"context"
	"strconv"
	"strings"
	"time"
)

const (
	MaxHistoryPage   = 100
	MaxHistoryOffset = 10000
	MaxBranchList    = 500
)

type CommitInfo struct {
	OID         string    `json:"oid"`
	Parents     []string  `json:"parents"`
	CommittedAt time.Time `json:"committed_at"`
	Subject     string    `json:"subject"`
}

type HistoryPage struct {
	Anchor     string       `json:"anchor"`
	Commits    []CommitInfo `json:"commits"`
	HasMore    bool         `json:"has_more"`
	NextOffset *int         `json:"next_offset,omitempty"`
}

// History uses an exact commit as its anchor. Reuse the anchor for subsequent
// pages rather than resolving a moving branch. The host authorizes the object
// and directory. Shallow history changes may invalidate paging.
func (c Client) History(ctx context.Context, dir, anchor string, offset, limit int) (HistoryPage, error) {
	if offset < 0 || offset > MaxHistoryOffset || limit < 1 || limit > MaxHistoryPage {
		return HistoryPage{}, ErrInvalidPlan
	}
	if err := c.requireCommit(ctx, dir, anchor); err != nil {
		return HistoryPage{}, err
	}
	out, err := c.read(ctx, dir, "--no-replace-objects", "log", "-z",
		"--format=%H%x00%P%x00%ct%x00%s", "--no-show-signature", "--no-notes",
		"--no-decorate", "--no-color", "--topo-order",
		"--max-count="+strconv.Itoa(limit+1), "--skip="+strconv.Itoa(offset),
		"--end-of-options", anchor, "--")
	if err != nil {
		return HistoryPage{}, err
	}
	commits, err := parseHistory(out)
	if err != nil || len(commits) > limit+1 {
		return HistoryPage{}, ErrUnavailable
	}
	page := HistoryPage{Anchor: anchor, Commits: commits, HasMore: len(commits) > limit}
	if page.HasMore {
		page.Commits = commits[:limit]
		if offset+limit <= MaxHistoryOffset {
			next := offset + limit
			page.NextOffset = &next
		}
	}
	return page, nil
}

func (c Client) requireCommit(ctx context.Context, dir, oid string) error {
	if !validOID(oid) {
		return ErrInvalidPlan
	}
	format, err := c.read(ctx, dir, "rev-parse", "--show-object-format")
	if err != nil {
		return err
	}
	switch strings.TrimSpace(string(format)) {
	case "sha1":
		if len(oid) != 40 {
			return ErrInvalidPlan
		}
	case "sha256":
		if len(oid) != 64 {
			return ErrInvalidPlan
		}
	default:
		return ErrUnavailable
	}
	// A hex-shaped ref or a tag that peels to another object is not an
	// immutable commit identifier. Reject it before accepting the anchor.
	resolved, err := c.read(ctx, dir, "--no-replace-objects", "rev-parse", "--verify", "--end-of-options", oid+"^{commit}")
	if err != nil {
		return err
	}
	if strings.TrimSpace(string(resolved)) != oid {
		return ErrInvalidPlan
	}
	kind, err := c.read(ctx, dir, "--no-replace-objects", "cat-file", "-t", oid)
	if err != nil {
		return err
	}
	if strings.TrimSpace(string(kind)) != "commit" {
		return ErrInvalidPlan
	}
	return nil
}

func nulFields(out []byte) ([]string, error) {
	if len(out) == 0 {
		return []string{}, nil
	}
	if out[len(out)-1] != 0 {
		return nil, ErrUnavailable
	}
	return strings.Split(string(out[:len(out)-1]), "\x00"), nil
}

func parseHistory(out []byte) ([]CommitInfo, error) {
	fields, err := nulFields(out)
	if err != nil || len(fields)%4 != 0 {
		return nil, ErrUnavailable
	}
	commits := make([]CommitInfo, 0, len(fields)/4)
	for i := 0; i < len(fields); i += 4 {
		if !validOID(fields[i]) {
			return nil, ErrUnavailable
		}
		parents := strings.Fields(fields[i+1])
		for _, parent := range parents {
			if !validOID(parent) || len(parent) != len(fields[i]) {
				return nil, ErrUnavailable
			}
		}
		seconds, err := strconv.ParseInt(fields[i+2], 10, 64)
		// Keep timestamps JSON-serializable (years 0001–9999).
		if err != nil || seconds < -62135596800 || seconds > 253402300799 {
			return nil, ErrUnavailable
		}
		commits = append(commits, CommitInfo{OID: fields[i], Parents: parents,
			CommittedAt: time.Unix(seconds, 0).UTC(), Subject: fields[i+3]})
	}
	return commits, nil
}

type BranchRef struct {
	Ref string `json:"ref"`
	OID string `json:"oid"`
}

type BranchList struct {
	Branches  []BranchRef `json:"branches"`
	Truncated bool        `json:"truncated"`
}

// LocalBranches returns a bounded, name-sorted list of local heads only.
// It performs no fetch, reads no remote configuration and excludes tags.
func (c Client) LocalBranches(ctx context.Context, dir string, limit int) (BranchList, error) {
	if limit < 1 || limit > MaxBranchList {
		return BranchList{}, ErrInvalidPlan
	}
	out, err := c.read(ctx, dir, "--no-replace-objects", "for-each-ref",
		"--sort=refname", "--count="+strconv.Itoa(limit+1),
		"--format=%(refname)%00%(objectname)", "refs/heads/")
	if err != nil {
		return BranchList{}, err
	}
	refs, err := parseBranches(out)
	if err != nil || len(refs) > limit+1 {
		return BranchList{}, ErrUnavailable
	}
	result := BranchList{Branches: refs, Truncated: len(refs) > limit}
	if result.Truncated {
		result.Branches = refs[:limit]
	}
	return result, nil
}

func parseBranches(out []byte) ([]BranchRef, error) {
	refs := make([]BranchRef, 0)
	if len(out) == 0 {
		return refs, nil
	}
	if out[len(out)-1] != '\n' {
		return nil, ErrUnavailable
	}
	for _, row := range strings.Split(string(out[:len(out)-1]), "\n") {
		ref, oid, ok := strings.Cut(row, "\x00")
		if !ok || !strings.HasPrefix(ref, "refs/heads/") || ref == "refs/heads/" ||
			strings.ContainsAny(ref, "\x00\r\t ") || !validOID(oid) {
			return nil, ErrUnavailable
		}
		refs = append(refs, BranchRef{Ref: ref, OID: oid})
	}
	return refs, nil
}

type CommitChange struct {
	Status       string `json:"status"`
	Path         string `json:"path"`
	OriginalPath string `json:"original_path,omitempty"`
	Similarity   *int   `json:"similarity,omitempty"`
}

// CompareCommits returns file-level changes between two exact commits, not
// their merge base. It does not read the working tree or return file contents.
func (c Client) CompareCommits(ctx context.Context, dir, base, target string) ([]CommitChange, error) {
	for _, oid := range []string{base, target} {
		if err := c.requireCommit(ctx, dir, oid); err != nil {
			return nil, err
		}
	}
	out, err := c.read(ctx, dir, "--no-replace-objects", "diff",
		"--name-status", "-z", "--no-color", "--no-ext-diff", "--no-textconv",
		"--find-renames=50%", base, target, "--")
	if err != nil {
		return nil, err
	}
	return parseCommitChanges(out)
}

func parseCommitChanges(out []byte) ([]CommitChange, error) {
	fields, err := nulFields(out)
	if err != nil {
		return nil, err
	}
	result := make([]CommitChange, 0)
	for i := 0; i < len(fields); {
		status := fields[i]
		i++
		if status == "" || i >= len(fields) || fields[i] == "" {
			return nil, ErrUnavailable
		}
		change := CommitChange{Status: status[:1], Path: fields[i]}
		i++
		switch change.Status {
		case "A", "D", "M", "T":
			if len(status) != 1 {
				return nil, ErrUnavailable
			}
		case "R", "C":
			score, err := strconv.Atoi(status[1:])
			if err != nil || len(status) > 4 || len(status) < 2 || score < 0 || score > 100 ||
				i >= len(fields) || fields[i] == "" {
				return nil, ErrUnavailable
			}
			for _, digit := range status[1:] {
				if digit < '0' || digit > '9' {
					return nil, ErrUnavailable
				}
			}
			change.OriginalPath, change.Path = change.Path, fields[i]
			change.Similarity = &score
			i++
		default:
			return nil, ErrUnavailable
		}
		result = append(result, change)
	}
	return result, nil
}
