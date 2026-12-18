// SPDX-License-Identifier: MIT

// Package opencode decodes root-session CLI JSONL observations.
package opencode

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"strings"

	"github.com/IAPro-Community/IAPro-SDK/model"
	"github.com/IAPro-Community/IAPro-SDK/providers"
	"github.com/IAPro-Community/IAPro-SDK/providers/jsonl"
)

var ErrInvalidEvent = errors.New("invalid OpenCode JSONL event")
var ErrIncompleteTurn = errors.New("OpenCode turn lacks terminal evidence")

// ExecDecoder understands the v1.18.30 root-session JSONL protocol. A
// successful Finish is only stream evidence, not proof of session completion.
// Counters remain unknown because the CLI excludes child-session events.
type ExecDecoder struct {
	framer *jsonl.Framer
	emit   func(providers.Event) error
	result providers.RunResult
	parts  map[string][32]byte
	stop   bool
	text   bool
}

func NewExecDecoder(emit func(providers.Event) error) *ExecDecoder {
	d := &ExecDecoder{emit: emit, parts: make(map[string][32]byte)}
	d.framer = jsonl.New(d.consume)
	return d
}

func (d *ExecDecoder) Write(p []byte) (int, error) { return d.framer.Write(p) }

type event struct {
	Type      string          `json:"type"`
	SessionID string          `json:"sessionID"`
	Part      json.RawMessage `json:"part"`
}

type part struct {
	ID        string `json:"id"`
	Type      string `json:"type"`
	SessionID string `json:"sessionID"`
	Text      string `json:"text"`
	Reason    string `json:"reason"`
}

func validID(s string) bool {
	return s != "" && len(s) <= 256 && strings.TrimSpace(s) == s && !strings.ContainsAny(s, "\x00\r\n\t")
}

func (d *ExecDecoder) consume(line []byte) error {
	var e event
	if json.Unmarshal(line, &e) != nil || !validID(e.SessionID) {
		return ErrInvalidEvent
	}
	if d.result.SessionID == "" {
		d.result.SessionID = e.SessionID
	} else if d.result.SessionID != e.SessionID {
		return ErrInvalidEvent
	}
	if e.Type == "error" {
		d.result.Failure = model.Failure{Kind: model.FailureUnknown, Message: "OpenCode reported a session error"}
		return ErrIncompleteTurn
	}
	var p part
	if json.Unmarshal(e.Part, &p) != nil || !validID(p.ID) || p.SessionID != e.SessionID {
		return ErrInvalidEvent
	}
	var expected string
	switch e.Type {
	case "step_start":
		expected = "step-start"
	case "step_finish":
		expected = "step-finish"
	case "text", "reasoning":
		expected = e.Type
	case "tool_use":
		expected = "tool"
	}
	if expected == "" || expected != p.Type {
		return ErrInvalidEvent
	}
	// Duplicate terminal parts are common in event streams. Compare only the
	// part, not the envelope timestamp; conflicting updates are not replay.
	hash := sha256.Sum256(e.Part)
	if previous, ok := d.parts[p.ID]; ok {
		if previous != hash {
			return ErrInvalidEvent
		}
		return nil
	}
	d.parts[p.ID] = hash
	switch e.Type {
	case "step_start", "tool_use":
		d.stop = false
	case "step_finish":
		d.stop = p.Reason == "stop"
	case "text":
		if strings.TrimSpace(p.Text) != "" {
			d.text = true
			if d.emit != nil {
				return d.emit(providers.Event{Kind: providers.EventText, Text: p.Text})
			}
		}
	}
	return nil
}

func (d *ExecDecoder) Finish() (providers.RunResult, error) {
	if err := d.framer.Finish(); err != nil {
		return d.result, err
	}
	if d.result.SessionID == "" || !d.stop || !d.text {
		return d.result, ErrIncompleteTurn
	}
	return d.result, nil
}
