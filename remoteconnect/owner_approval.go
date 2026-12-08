package remoteconnect

import (
	"context"
	"crypto/subtle"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"
)

// OwnerApprovalQueue bridges the SDK pairing callback to an explicitly
// authenticated LOCAL product UI. It has no HTTP listener, stores no offer
// secret, and never treats knowledge of the comparison code as owner auth.
type OwnerApprovalQueue struct {
	mu      sync.Mutex
	pending map[string]*ownerApprovalRequest
}

type ownerApprovalRequest struct {
	ctx      context.Context
	approval PairingApproval
	result   chan ownerApprovalDecision
}

type ownerApprovalDecision struct {
	label    string
	approved bool
}

// PendingOwnerApproval is safe for the authenticated local owner display.
// Never send it to the remote launcher or telemetry.
type PendingOwnerApproval struct {
	ID               string `json:"id"`
	DeviceID         string `json:"device_id"`
	RequestedScope   string `json:"requested_scope"`
	VerificationCode string `json:"verification_code"`
	ExpiresAt        int64  `json:"expires_at"`
}

func NewOwnerApprovalQueue() *OwnerApprovalQueue {
	return &OwnerApprovalQueue{pending: make(map[string]*ownerApprovalRequest)}
}

// Request implements OwnerPairingApproval. Cancellation removes the pending
// item, including on offer expiry, refresh, tunnel stop or peer disconnect.
// A buffered result avoids blocking the authenticated owner's decision.
func (q *OwnerApprovalQueue) Request(ctx context.Context, approval PairingApproval) (string, bool) {
	if q == nil || ctx == nil || ctx.Err() != nil ||
		!validRegistryToken(approval.OfferID) || !validHostID(approval.DeviceID) ||
		!deviceScope.MatchString(approval.Scope) || !validComparisonCode(approval.ComparisonCode) ||
		approval.ExpiresAt <= time.Now().Unix() {
		return "", false
	}
	run, cancel := context.WithDeadline(ctx, time.Unix(approval.ExpiresAt, 0))
	defer cancel()
	request := &ownerApprovalRequest{ctx: run, approval: approval, result: make(chan ownerApprovalDecision, 1)}
	q.mu.Lock()
	if q.pending == nil || len(q.pending) >= MaxPairingOffers || q.pending[approval.OfferID] != nil {
		q.mu.Unlock()
		return "", false
	}
	q.pending[approval.OfferID] = request
	q.mu.Unlock()
	defer func() {
		q.mu.Lock()
		defer q.mu.Unlock()
		if q.pending[approval.OfferID] == request {
			delete(q.pending, approval.OfferID)
		}
	}()
	select {
	case <-run.Done():
		return "", false
	case decision := <-request.result:
		if run.Err() != nil {
			return "", false
		}
		return decision.label, decision.approved
	}
}

func validComparisonCode(code string) bool {
	if len(code) != 6 {
		return false
	}
	for _, digit := range code {
		if digit < '0' || digit > '9' {
			return false
		}
	}
	return true
}

// Pending returns a redacted snapshot, never a grant or a credential.
func (q *OwnerApprovalQueue) Pending() []PendingOwnerApproval {
	q.mu.Lock()
	defer q.mu.Unlock()
	out := make([]PendingOwnerApproval, 0, len(q.pending))
	for _, request := range q.pending {
		a := request.approval
		if request.ctx.Err() == nil && a.ExpiresAt > time.Now().Unix() {
			out = append(out, PendingOwnerApproval{ID: a.OfferID, DeviceID: a.DeviceID,
				RequestedScope: a.Scope, VerificationCode: a.ComparisonCode, ExpiresAt: a.ExpiresAt})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// Decide is called only after the product authenticates the local owner and
// the owner explicitly compares the displayed codes. A decision binds the
// exact offer, device, scope and code; it is not a remote credential. The
// pairing channel still decides whether durable enrollment actually succeeds.
func (q *OwnerApprovalQueue) Decide(id, deviceID, scope, comparedCode, label string, approve bool) error {
	if q == nil || !validRegistryToken(id) {
		return ErrPairing
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	request := q.pending[id]
	if request == nil || request.ctx.Err() != nil || request.approval.ExpiresAt <= time.Now().Unix() ||
		request.approval.DeviceID != deviceID || request.approval.Scope != scope {
		return ErrPairing
	}
	label = strings.TrimSpace(label)
	if approve && (!validComparisonCode(comparedCode) ||
		subtle.ConstantTimeCompare([]byte(comparedCode), []byte(request.approval.ComparisonCode)) != 1 ||
		label == "" || len(label) > 128 || !utf8.ValidString(label) || strings.IndexFunc(label, unicode.IsControl) >= 0) {
		return ErrPairing
	}
	delete(q.pending, id)
	request.result <- ownerApprovalDecision{label: label, approved: approve}
	return nil
}

var _ OwnerPairingApproval = NewOwnerApprovalQueue().Request
