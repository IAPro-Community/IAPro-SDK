package gitops

import (
	"context"
	"path/filepath"
	"strconv"
	"strings"
)

// Repository identifies a checkout and its shared repository directory.
// Paths are observations, not authorization or a cross-process lock.
type Repository struct {
	Root      string `json:"root"`
	GitDir    string `json:"git_dir"`
	CommonDir string `json:"common_dir"`
}

func (c Client) Repository(ctx context.Context, dir string) (Repository, error) {
	var result Repository
	for _, query := range []struct {
		flag string
		dest *string
	}{
		{"--show-toplevel", &result.Root},
		{"--absolute-git-dir", &result.GitDir},
		{"--git-common-dir", &result.CommonDir},
	} {
		out, err := c.read(ctx, dir, "rev-parse", "--path-format=absolute", query.flag)
		if err != nil {
			return Repository{}, err
		}
		p := strings.TrimSuffix(strings.TrimSuffix(string(out), "\n"), "\r")
		if !filepath.IsAbs(p) {
			return Repository{}, ErrUnavailable
		}
		p, err = filepath.EvalSymlinks(p)
		if err != nil {
			return Repository{}, ErrUnavailable
		}
		*query.dest = filepath.Clean(p)
	}
	return result, nil
}

type DiffScope string

const (
	DiffAll      DiffScope = "all"
	DiffStaged   DiffScope = "staged"
	DiffUnstaged DiffScope = "unstaged"
)

// Diff returns bounded tracked-file changes. Untracked files are represented
// by Status, not opened or included in the patch. No external diff/textconv.
func (c Client) Diff(ctx context.Context, dir string, scope DiffScope) (string, error) {
	args := []string{"--no-optional-locks", "diff", "--no-color", "--no-ext-diff", "--no-textconv", "--ignore-submodules=none"}
	switch scope {
	case DiffAll:
		head, err := c.Head(ctx, dir)
		if err != nil {
			return "", err
		}
		args = append(args, head)
	case DiffStaged:
		args = append(args, "--cached")
	case DiffUnstaged:
	default:
		return "", ErrInvalidPlan
	}
	out, err := c.read(ctx, dir, append(args, "--")...)
	if err != nil {
		return "", err
	}
	return string(out), nil
}

type Ref struct {
	Name     string `json:"name"`
	OID      string `json:"oid"`
	Upstream string `json:"upstream,omitempty"`
}

// Refs reports local and cached remote refs without fetching. It excludes
// symbolic refs such as origin/HEAD.
func (c Client) Refs(ctx context.Context, dir string) ([]Ref, error) {
	out, err := c.read(ctx, dir, "for-each-ref", "--format=%(refname)%09%(objectname)%09%(upstream)%09%(symref)", "refs/heads/", "refs/remotes/")
	if err != nil {
		return nil, err
	}
	refs := make([]Ref, 0)
	for _, line := range strings.Split(strings.TrimSuffix(string(out), "\n"), "\n") {
		if line == "" {
			continue
		}
		fields := strings.Split(strings.TrimSuffix(line, "\r"), "\t")
		if len(fields) != 4 || !validOID(fields[1]) {
			return nil, ErrUnavailable
		}
		if fields[3] == "" {
			refs = append(refs, Ref{Name: fields[0], OID: fields[1], Upstream: fields[2]})
		}
	}
	return refs, nil
}

type HistoryEntry struct {
	OID       string   `json:"oid"`
	Parents   []string `json:"parents"`
	Timestamp int64    `json:"timestamp"`
	Subject   string   `json:"subject"`
}

// History is limited and tied to an exact commit. Subjects are untrusted data.
func (c Client) History(ctx context.Context, dir, oid string, limit int) ([]HistoryEntry, error) {
	if !validOID(oid) || limit < 1 || limit > 500 {
		return nil, ErrInvalidPlan
	}
	out, err := c.read(ctx, dir, "log", "--no-show-signature", "-z", "--format=%H%x00%P%x00%ct%x00%s", "--max-count="+strconv.Itoa(limit), oid, "--")
	if err != nil {
		return nil, err
	}
	entries := make([]HistoryEntry, 0)
	if len(out) == 0 {
		return entries, nil
	}
	if out[len(out)-1] != 0 {
		return nil, ErrUnavailable
	}
	fields := strings.Split(string(out[:len(out)-1]), "\x00")
	if len(fields)%4 != 0 {
		return nil, ErrUnavailable
	}
	for i := 0; i < len(fields); i += 4 {
		ts, err := strconv.ParseInt(fields[i+2], 10, 64)
		if err != nil || !validOID(fields[i]) {
			return nil, ErrUnavailable
		}
		parents := strings.Fields(fields[i+1])
		for _, parent := range parents {
			if !validOID(parent) {
				return nil, ErrUnavailable
			}
		}
		entries = append(entries, HistoryEntry{OID: fields[i], Parents: parents, Timestamp: ts, Subject: fields[i+3]})
	}
	return entries, nil
}

type Divergence struct {
	Ahead  int `json:"ahead"`
	Behind int `json:"behind"`
}

// Compare computes counts between exact commits, using local objects only.
// The host must establish upstream freshness before recommending sync.
func (c Client) Compare(ctx context.Context, dir, local, upstream string) (Divergence, error) {
	if !validOID(local) || !validOID(upstream) {
		return Divergence{}, ErrInvalidPlan
	}
	out, err := c.read(ctx, dir, "rev-list", "--left-right", "--count", local+"..."+upstream, "--")
	if err != nil {
		return Divergence{}, err
	}
	fields := strings.Fields(string(out))
	if len(fields) != 2 {
		return Divergence{}, ErrUnavailable
	}
	a, aerr := strconv.Atoi(fields[0])
	b, berr := strconv.Atoi(fields[1])
	if aerr != nil || berr != nil || a < 0 || b < 0 {
		return Divergence{}, ErrUnavailable
	}
	return Divergence{Ahead: a, Behind: b}, nil
}

type SyncAdvice string

const (
	SyncUnknown     SyncAdvice = "unknown"
	SyncCurrent     SyncAdvice = "current"
	SyncPush        SyncAdvice = "review_push"
	SyncFastForward SyncAdvice = "review_fast_forward"
	SyncDiverged    SyncAdvice = "review_divergence"
)

// AdviseSync is pure. Freshness and cleanliness must come from the host;
// no fetch, merge, pull or push is performed.
func AdviseSync(d Divergence, fresh, clean bool) SyncAdvice {
	if !fresh || !clean || d.Ahead < 0 || d.Behind < 0 {
		return SyncUnknown
	}
	switch {
	case d.Ahead == 0 && d.Behind == 0:
		return SyncCurrent
	case d.Behind == 0:
		return SyncPush
	case d.Ahead == 0:
		return SyncFastForward
	default:
		return SyncDiverged
	}
}
