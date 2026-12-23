// SPDX-License-Identifier: MIT
// Package maestro implements the host-side contract for Maestro workspace-turn
// preparation. Preparation is advisory, not execution or permission authority.
package maestro

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

const (
	SchemaVersion    = 1
	MaxPromptBytes   = 64 * 1024
	maxResponseBytes = 64 * 1024
	prepareTimeout   = 15 * time.Second
)

var (
	ErrPreparation     = errors.New("Maestro workspace turn preparation failed")
	ErrInvalidRequest  = errors.New("invalid Maestro workspace turn request")
	ErrInvalidResponse = errors.New("invalid Maestro workspace turn response")
	idPattern          = regexp.MustCompile("^[A-Za-z0-9_.:-]{1,128}$")
	skillPattern       = regexp.MustCompile("^[a-z0-9][a-z0-9-]{0,79}$")
)

// Launch is supplied by the trusted host using its verified Maestro binary
// and fixed arguments "harness", "--prepare-turn". No prompts in argv.
type Launch func(context.Context) (*exec.Cmd, error)

type TurnRequest struct {
	SchemaVersion int    `json:"schemaVersion"`
	TurnID        string `json:"turnId"`
	SessionID     string `json:"sessionId"`
	Provider      string `json:"provider"`
	CWD           string `json:"cwd"`
	Prompt        string `json:"prompt"`
}

type PreparedTurn struct {
	SchemaVersion              int      `json:"schemaVersion"`
	TurnID                     string   `json:"turnId"`
	SessionID                  string   `json:"sessionId"`
	Provider                   string   `json:"provider"`
	PromptDigest               string   `json:"promptDigest"`
	RoutingVersion             int      `json:"routingVersion"`
	Complexity                 string   `json:"complexity"`
	ContextBudget              int      `json:"contextBudget"`
	EstimatedSkillTokens       int      `json:"estimatedSkillTokens"`
	EstimatedContextOverBudget bool     `json:"estimatedContextOverBudget"`
	Skills                     []string `json:"skills"`
	SubagentsEligible          bool     `json:"subagentsEligible"`
	ContinuationOwner          string   `json:"continuationOwner"`
	DispatchAllowed            bool     `json:"dispatchAllowed"`
}

// CanonicalProvider maps the SDK's Antigravity adapter ID to Maestro's
// existing harness ID. Unknown providers are rejected, not guessed.
func CanonicalProvider(provider string) string {
	switch provider {
	case "agy":
		return "antigravity"
	case "codex", "claude", "opencode", "gemini", "antigravity", "cursor", "windsurf", "grok", "freebuff", "mimo", "kimi":
		return provider
	default:
		return ""
	}
}

// Validate rejects invalid input before crossing the Maestro boundary.
func (r TurnRequest) Validate() error {
	if r.SchemaVersion != SchemaVersion || !idPattern.MatchString(r.TurnID) ||
		!idPattern.MatchString(r.SessionID) || CanonicalProvider(r.Provider) != r.Provider ||
		r.Provider == "" || !filepath.IsAbs(r.CWD) || strings.ContainsRune(r.CWD, 0) ||
		strings.TrimSpace(r.Prompt) == "" || len(r.Prompt) > MaxPromptBytes {
		return ErrInvalidRequest
	}
	return nil
}

func (p PreparedTurn) ValidateFor(r TurnRequest) error {
	if err := r.Validate(); err != nil {
		return err
	}
	digest := sha256.Sum256([]byte(r.Prompt))
	if p.SchemaVersion != SchemaVersion || p.TurnID != r.TurnID ||
		p.SessionID != r.SessionID || p.Provider != r.Provider ||
		p.PromptDigest != hex.EncodeToString(digest[:]) || p.RoutingVersion != 3 ||
		p.ContextBudget < 0 || p.EstimatedSkillTokens < 0 ||
		p.ContinuationOwner != "native-provider" || p.DispatchAllowed ||
		p.Skills == nil || len(p.Skills) > 128 {
		return ErrInvalidResponse
	}
	switch p.Complexity {
	case "MICRO", "SIMPLE", "STANDARD", "COMPLEX", "DEEP":
	default:
		return ErrInvalidResponse
	}
	seen := make(map[string]bool, len(p.Skills))
	for _, id := range p.Skills {
		if !skillPattern.MatchString(id) || seen[id] {
			return ErrInvalidResponse
		}
		seen[id] = true
	}
	return nil
}

type boundedResponse struct {
	buf bytes.Buffer
}

func (b *boundedResponse) Write(p []byte) (int, error) {
	if len(p) > maxResponseBytes-b.buf.Len() {
		return 0, ErrInvalidResponse
	}
	return b.buf.Write(p)
}

// DecodePrepared validates a result from the negotiated Maestro Bridge or CLI.
func DecodePrepared(data []byte, request TurnRequest) (PreparedTurn, error) {
	var result PreparedTurn
	if len(data) == 0 || len(data) > maxResponseBytes {
		return result, ErrInvalidResponse
	}
	// Require every v1 field, including false-valued authority flags. A
	// truncated or incompatible response must never silently admit a turn.
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err != nil {
		return result, ErrInvalidResponse
	}
	required := []string{"schemaVersion", "turnId", "sessionId", "provider", "promptDigest",
		"routingVersion", "complexity", "contextBudget", "estimatedSkillTokens",
		"estimatedContextOverBudget", "skills", "subagentsEligible", "continuationOwner", "dispatchAllowed"}
	if len(fields) != len(required) {
		return result, ErrInvalidResponse
	}
	for _, name := range required {
		raw, ok := fields[name]
		if !ok || bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
			return result, ErrInvalidResponse
		}
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&result); err != nil {
		return PreparedTurn{}, ErrInvalidResponse
	}
	if err := result.ValidateFor(request); err != nil {
		return PreparedTurn{}, err
	}
	return result, nil
}

// Prepare sends the exact prompt through stdin and verifies correlation.
// The host must still authorize provider execution and verify its native
// Maestro harness; success is not permission to launch or start subagents.
// No retries, raw subprocess errors or output are returned to the caller.
func Prepare(ctx context.Context, launch Launch, request TurnRequest) (PreparedTurn, error) {
	if err := request.Validate(); err != nil {
		return PreparedTurn{}, err
	}
	if launch == nil {
		return PreparedTurn{}, ErrPreparation
	}
	ctx, cancel := context.WithTimeout(ctx, prepareTimeout)
	defer cancel()
	if err := ctx.Err(); err != nil {
		return PreparedTurn{}, err
	}
	payload, err := json.Marshal(request)
	if err != nil {
		return PreparedTurn{}, ErrInvalidRequest
	}
	cmd, err := launch(ctx)
	if err != nil || cmd == nil || cmd.Process != nil {
		return PreparedTurn{}, ErrPreparation
	}
	var response boundedResponse
	cmd.Stdin = bytes.NewReader(payload)
	cmd.Stdout = &response
	cmd.Stderr = io.Discard
	cmd.WaitDelay = 2 * time.Second
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return PreparedTurn{}, ctx.Err()
		}
		return PreparedTurn{}, ErrPreparation
	}
	return DecodePrepared(response.buf.Bytes(), request)
}
