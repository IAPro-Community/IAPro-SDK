package remoteconnect

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"time"
)

// OwnerAPIPath is NOT a public remote endpoint. The consuming product must
// mount this handler behind its authenticated LOCAL owner and CSRF boundary.
// The launcher, Registry and peer TLS stream must never access these routes.
const OwnerAPIPath = "/api/v1/remote-connect/owner/"

type ownerHandler struct {
	host   *HostRuntime
	queue  *OwnerApprovalQueue
	scopes map[string]struct{}
}

// NewOwnerHandler shares the owner protocol across products. The queue must
// be the same instance supplied as HostRuntime's approval callback. The
// product chooses allowed scope labels; the SDK does not infer permissions.
func NewOwnerHandler(host *HostRuntime, queue *OwnerApprovalQueue, allowedScopes []string) (http.Handler, error) {
	if host == nil || queue == nil || len(allowedScopes) == 0 || len(allowedScopes) > 8 {
		return nil, ErrPairing
	}
	scopes := make(map[string]struct{}, len(allowedScopes))
	for _, scope := range allowedScopes {
		if !deviceScope.MatchString(scope) {
			return nil, ErrPairing
		}
		scopes[scope] = struct{}{}
	}
	return &ownerHandler{host: host, queue: queue, scopes: scopes}, nil
}

func (h *ownerHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	fail := func(status int) {
		w.WriteHeader(status)
		_, _ = io.WriteString(w, `{"error":"remote owner operation unavailable"}`)
	}
	if r.URL.RawQuery != "" || r.URL.RawPath != "" || r.URL.ForceQuery {
		fail(http.StatusBadRequest)
		return
	}
	decode := func(fields map[string]any) bool {
		if r.Method != http.MethodPost || strings.TrimSpace(strings.SplitN(r.Header.Get("Content-Type"), ";", 2)[0]) != "application/json" {
			return false
		}
		body, err := io.ReadAll(io.LimitReader(r.Body, MaxResumeSelectorBytes+1))
		return err == nil && decodeSelectorFields(body, fields) == nil
	}
	send := func(v any) {
		_ = json.NewEncoder(w).Encode(v)
	}
	switch r.URL.Path {
	case OwnerAPIPath + "state":
		if r.Method != http.MethodGet {
			fail(http.StatusMethodNotAllowed)
			return
		}
		devices, err := h.host.OwnerDevices(r.Context())
		if err != nil {
			fail(http.StatusServiceUnavailable)
			return
		}
		send(struct {
			Devices  []OwnerDevice          `json:"devices"`
			Pending  []PendingOwnerApproval `json:"pending"`
			Pairable bool                   `json:"pairable"`
		}{Devices: devices, Pending: h.queue.Pending(), Pairable: h.host.OwnerPairingReady()})
	case OwnerAPIPath + "offer":
		var scope string
		if !decode(map[string]any{"scope": &scope}) {
			fail(http.StatusBadRequest)
			return
		}
		if _, ok := h.scopes[scope]; !ok {
			fail(http.StatusForbidden)
			return
		}
		offer, err := h.host.IssuePairingOffer(scope)
		if err != nil {
			fail(http.StatusConflict)
			return
		}
		link, err := offer.LauncherURL(time.Now())
		if err != nil {
			_ = h.host.CancelPairingOffer(offer.ID)
			fail(http.StatusConflict)
			return
		}
		// The sole explicit secret export is the locally requested QR
		// fragment. Never include it in the state response or logs.
		send(struct {
			ID          string `json:"id"`
			LauncherURL string `json:"launcher_url"`
			ExpiresAt   int64  `json:"expires_at"`
		}{offer.ID, link, offer.ExpiresAt})
	case OwnerAPIPath + "decision":
		var id, device, scope, code, label string
		var approve bool
		if !decode(map[string]any{"id": &id, "device_id": &device, "scope": &scope, "compared_code": &code, "label": &label, "approve": &approve}) {
			fail(http.StatusBadRequest)
			return
		}
		if _, ok := h.scopes[scope]; !ok || h.queue.Decide(id, device, scope, code, label, approve) != nil {
			fail(http.StatusConflict)
			return
		}
		// Acceptance is only the local decision, not proof of enrollment.
		w.WriteHeader(http.StatusAccepted)
		send(struct {
			Accepted bool `json:"accepted"`
		}{Accepted: true})
	case OwnerAPIPath + "cancel":
		var id string
		if !decode(map[string]any{"id": &id}) {
			fail(http.StatusBadRequest)
			return
		}
		if h.host.CancelPairingOffer(id) != nil {
			fail(http.StatusConflict)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	case OwnerAPIPath + "revoke":
		var id string
		if !decode(map[string]any{"device_id": &id}) {
			fail(http.StatusBadRequest)
			return
		}
		if _, err := h.host.Revoke(r.Context(), id); err != nil {
			fail(http.StatusConflict)
			return
		}
		// Only local revocation is confirmed. Registry reconciliation
		// follows the durable outbox, including after a later reconnect.
		w.WriteHeader(http.StatusNoContent)
	default:
		fail(http.StatusNotFound)
	}
}
