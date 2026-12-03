package gitops

import (
	"context"
	"errors"
	"os/exec"
	"strings"
)

// MergePreview reports whether Git can merge two exact local commits.
// The result tree is not a commit, and clean does not prove semantic safety.
type MergePreview struct {
	Left     string `json:"left"`
	Right    string `json:"right"`
	Tree     string `json:"tree"`
	Conflict bool   `json:"conflict"`
}

// PreviewMerge uses Git >= 2.38 merge-tree. It does not touch the index,
// refs or working tree, but can write objects and invoke configured merge
// drivers. Call only in a host-authorized trusted repository under its lease.
// Unrelated histories and unsupported Git versions fail closed.
func (c Client) PreviewMerge(ctx context.Context, dir, left, right string) (MergePreview, error) {
	for _, oid := range []string{left, right} {
		if err := c.requireCommit(ctx, dir, oid); err != nil {
			return MergePreview{}, err
		}
	}
	out, err := c.run(ctx, dir, "--no-replace-objects", "merge-tree", "--write-tree", "--no-messages", left, right)
	conflict := false
	if err != nil {
		var exit *exec.ExitError
		if !errors.As(err, &exit) || exit.ExitCode() != 1 {
			return MergePreview{}, ErrUnavailable
		}
		conflict = true
	}
	fields := strings.Fields(string(out))
	if len(fields) == 0 || !validOID(fields[0]) {
		return MergePreview{}, ErrUnavailable
	}
	return MergePreview{Left: left, Right: right, Tree: fields[0], Conflict: conflict}, nil
}
