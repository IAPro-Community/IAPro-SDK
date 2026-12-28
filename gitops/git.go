// Package gitops provides Git primitives for authorized local workspaces.
package gitops

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

const maxOutput = 8 << 20

// Checkout mutations can populate or remove an entire working tree. Use the
// same bounded budget as sync, while retaining the caller's earlier deadline.
const checkoutMutationTimeout = 60 * time.Second

var ErrUnavailable = errors.New("git operation unavailable")

// CommandFactory must construct a context-bound Git command, never a shell.
// The host authorizes the directory and owns process and environment policy.
type CommandFactory func(context.Context, string, ...string) *exec.Cmd

type Client struct {
	Command CommandFactory

	// TrustRepoConfig disables the default repository-config hardening
	// described on hardenedGitArgs. Leave it false unless the host has
	// authorized this exact repository's configuration (hooks, fsmonitor,
	// credential helpers, signing program) as trusted code. Hosts that
	// rely on a credential helper or hooks for admitted sync/commit
	// operations must opt in explicitly; reads never need it.
	TrustRepoConfig bool
}

// hardenedGitArgs neutralizes repository configuration that would otherwise
// execute code during nominally read-only Git operations in an untrusted
// repository (fsmonitor and index hooks on status, alternate-refs command
// on ref listing, external diff, ext:: transport, credential helpers and
// SSH command on fetch/push, signing program on commit). Command-line -c
// values win over repository config for these keys.
//
// Residual risk that -c cannot remove: filter/merge drivers named by
// .gitattributes (filter.<name>.clean/smudge/process, merge.<name>.driver)
// and include.path chains are resolved from repository config before -c
// applies. Observing a fully untrusted repository is therefore still not
// equivalent to parsing it in a sandbox; hosts should only point gitops at
// repositories whose worktree contents they accept, and keep the host
// environment (CommandFactory) free of GIT_* overrides they did not choose.
func hardenedGitArgs() []string {
	return []string{
		"-c", "core.fsmonitor=",
		"-c", "core.hooksPath=" + os.DevNull,
		"-c", "core.alternateRefsCommand=",
		"-c", "core.sshCommand=",
		"-c", "core.gitProxy=",
		"-c", "core.pager=cat",
		"-c", "diff.external=",
		"-c", "protocol.ext.allow=never",
		"-c", "credential.helper=",
		"-c", "commit.gpgsign=false",
		"-c", "tag.gpgSign=false",
	}
}

type Change struct {
	Index        string `json:"index"`
	Worktree     string `json:"worktree"`
	Path         string `json:"path"`
	OriginalPath string `json:"original_path,omitempty"`
}

type Worktree struct {
	Path     string `json:"path"`
	Head     string `json:"head"`
	Branch   string `json:"branch"`
	Detached bool   `json:"detached"`
	Bare     bool   `json:"bare"`
	Locked   bool   `json:"locked"`
	Prunable bool   `json:"prunable"`
}

type limitedBuffer struct {
	buf      bytes.Buffer
	exceeded bool
}

func (b *limitedBuffer) Write(p []byte) (int, error) {
	if len(p) > maxOutput-b.buf.Len() {
		b.exceeded = true
		return 0, ErrUnavailable
	}
	return b.buf.Write(p)
}

func (c Client) read(ctx context.Context, dir string, args ...string) ([]byte, error) {
	out, err := c.run(ctx, dir, args...)
	if err != nil {
		return nil, errors.Join(ErrUnavailable, ctx.Err())
	}
	return out, nil
}

// checkoutMutation is reserved for authorized operations that update the
// working tree. Preserve context errors without exposing Git stderr.
func (c Client) checkoutMutation(ctx context.Context, dir string, args ...string) error {
	_, err := c.runBounded(ctx, dir, checkoutMutationTimeout, args...)
	if err != nil {
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			return errors.Join(ErrUnavailable, err)
		}
		return ErrUnavailable
	}
	return nil
}

// run preserves the exit status for commands whose documented nonzero result
// is a domain outcome. Other callers should use read.
func (c Client) run(ctx context.Context, dir string, args ...string) ([]byte, error) {
	return c.runBounded(ctx, dir, 5*time.Second, args...)
}

func (c Client) runBounded(ctx context.Context, dir string, timeout time.Duration, args ...string) ([]byte, error) {
	return c.runInput(ctx, dir, timeout, nil, args...)
}

func (c Client) runInput(ctx context.Context, dir string, timeout time.Duration, input []byte, args ...string) ([]byte, error) {
	if !filepath.IsAbs(dir) || c.Command == nil {
		return nil, ErrUnavailable
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	if !c.TrustRepoConfig {
		args = append(hardenedGitArgs(), args...)
	}
	cmd := c.Command(ctx, "git", args...)
	if cmd == nil {
		return nil, ErrUnavailable
	}
	cmd.Dir = dir
	if input != nil {
		cmd.Stdin = bytes.NewReader(input)
	}
	cmd.WaitDelay = time.Second
	var out limitedBuffer
	cmd.Stdout = &out
	err := cmd.Run()
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if out.exceeded {
		return nil, ErrUnavailable
	}
	return out.buf.Bytes(), err
}

// Status returns nil on failure; only an empty successful result is clean.
func (c Client) Status(ctx context.Context, dir string) ([]Change, error) {
	out, err := c.read(ctx, dir, "--no-optional-locks", "status", "--porcelain=v1", "-z", "--untracked-files=all")
	if err != nil {
		return nil, err
	}
	return ParseStatus(out)
}

func ParseStatus(out []byte) ([]Change, error) {
	result := make([]Change, 0)
	if len(out) == 0 {
		return result, nil
	}
	if out[len(out)-1] != 0 {
		return nil, ErrUnavailable
	}
	fields := strings.Split(string(out[:len(out)-1]), "\x00")
	for i := 0; i < len(fields); i++ {
		f := fields[i]
		if len(f) < 4 || f[2] != ' ' || !strings.ContainsRune(" MADRCU?!T", rune(f[0])) || !strings.ContainsRune(" MADRCU?!T", rune(f[1])) {
			return nil, ErrUnavailable
		}
		v := Change{Index: f[:1], Worktree: f[1:2], Path: f[3:]}
		if strings.ContainsAny(f[:2], "RC") {
			i++
			if i >= len(fields) || fields[i] == "" {
				return nil, ErrUnavailable
			}
			v.OriginalPath = fields[i]
		}
		result = append(result, v)
	}
	return result, nil
}

func (c Client) Worktrees(ctx context.Context, dir string) ([]Worktree, error) {
	out, err := c.read(ctx, dir, "worktree", "list", "--porcelain", "-z")
	if err != nil {
		return nil, err
	}
	return ParseWorktrees(out)
}

func ParseWorktrees(out []byte) ([]Worktree, error) {
	if len(out) < 2 || out[len(out)-1] != 0 || out[len(out)-2] != 0 {
		return nil, ErrUnavailable
	}
	result := make([]Worktree, 0)
	for _, record := range strings.Split(string(out[:len(out)-2]), "\x00\x00") {
		var v Worktree
		for _, field := range strings.Split(record, "\x00") {
			key, value, _ := strings.Cut(field, " ")
			switch key {
			case "worktree":
				v.Path = value
			case "HEAD":
				v.Head = value
			case "branch":
				v.Branch = strings.TrimPrefix(value, "refs/heads/")
			case "detached":
				v.Detached = true
			case "bare":
				v.Bare = true
			case "locked":
				v.Locked = true
			case "prunable":
				v.Prunable = true
			}
		}
		if v.Path == "" || (!v.Bare && v.Head == "") {
			return nil, ErrUnavailable
		}
		result = append(result, v)
	}
	return result, nil
}
