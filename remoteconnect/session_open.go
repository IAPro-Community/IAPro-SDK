// SPDX-License-Identifier: MIT

package remoteconnect

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"strings"
)

// SessionOpenOperationName is the canonical typed Remote Connect operation
// invoked by the mobile launcher after admission to open the host web UI.
const SessionOpenOperationName = "session.open"

// SessionOpenRequest asks the host to open an optional product-defined route.
// Callers supply a route identifier, never an arbitrary URL.
type SessionOpenRequest struct {
	Route string `json:"route"`
}

// SessionOpenResponse carries the single-use web session entry URL minted by
// the host and the display label of the computer.
type SessionOpenResponse struct {
	URL     string `json:"url"`
	Machine string `json:"machine"`
}

// SessionOpenHandler mints a single-use web session entry for an admitted
// device grant. Implementations run inside the SDK session gate and must stay
// short and non-blocking.
type SessionOpenHandler func(ctx context.Context, grant DeviceGrant, route string) (SessionOpenResponse, error)

// NewSessionOpenOperation builds a reusable, fail-closed "session.open"
// Operation shared by Nexus, Calango, and future IAPro products. Each host
// defines its own allowedScopes (e.g. ["viewer","controller"] or
// ["full","approve_only","read"]) and retains full ownership of web sessions
// and route validation.
func NewSessionOpenOperation(allowedScopes []string, opener SessionOpenHandler) (Operation, error) {
	if opener == nil || len(allowedScopes) == 0 {
		return Operation{}, errors.New("session.open requires allowed scopes and handler")
	}
	scopeSet := make(map[string]struct{}, len(allowedScopes))
	scopes := make([]string, 0, len(allowedScopes))
	for _, s := range allowedScopes {
		s = strings.TrimSpace(s)
		if s == "" {
			return Operation{}, errors.New("session.open scope must be non-empty")
		}
		if _, dup := scopeSet[s]; !dup {
			scopeSet[s] = struct{}{}
			scopes = append(scopes, s)
		}
	}
	return Operation{
		Name:   SessionOpenOperationName,
		Scopes: scopes,
		Handle: func(ctx context.Context, grant DeviceGrant, payload json.RawMessage) (json.RawMessage, error) {
			if ctx == nil || ctx.Err() != nil || grant.RevokedAt != 0 || grant.DeviceID == "" {
				return nil, errors.New("remote session operation denied")
			}
			if _, ok := scopeSet[grant.Scope]; !ok {
				return nil, errors.New("remote session operation denied")
			}
			var req SessionOpenRequest
			if len(payload) > 0 && string(payload) != "null" {
				dec := json.NewDecoder(bytes.NewReader(payload))
				dec.DisallowUnknownFields()
				if err := dec.Decode(&req); err != nil {
					return nil, errors.New("remote session operation denied")
				}
				if err := dec.Decode(&struct{}{}); err != io.EOF {
					return nil, errors.New("remote session operation denied")
				}
			}
			resp, err := opener(ctx, grant, strings.TrimSpace(req.Route))
			if err != nil {
				return nil, err
			}
			if strings.TrimSpace(resp.URL) == "" {
				return nil, errors.New("remote session url unavailable")
			}
			return json.Marshal(resp)
		},
	}, nil
}
