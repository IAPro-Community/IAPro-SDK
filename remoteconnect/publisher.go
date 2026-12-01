package remoteconnect

import (
	"context"
	"crypto/ed25519"
	"errors"
	"sync"
	"time"
)

const (
	RefreshInterval = 15 * time.Minute
	RetryInterval   = time.Minute
	ShutdownTimeout = 15 * time.Second
)

// SequenceAllocator must allocate a strictly increasing JSON-safe sequence,
// durably and atomically before returning. It must never reset the counter on
// restart, disablement or endpoint expiry. Cross-process ownership of the
// active tunnel is the host's responsibility.
type SequenceAllocator interface {
	NextSequence(ctx context.Context, hostID string) (uint64, error)
}

type PresenceRegistry interface {
	Publish(context.Context, Endpoint, ed25519.PublicKey, string) error
	Withdraw(context.Context, Withdrawal, ed25519.PublicKey, string) error
}

// Publisher is a single-owner presence loop. The host supplies secure,
// persistent identity and credentials; no private material is stored here
// on disk. Do not share the same identity across independent host runtimes.
type Publisher struct {
	registry PresenceRegistry
	store    SequenceAllocator
	key      ed25519.PrivateKey
	pub      ed25519.PublicKey
	hostID   string
	token    string
	runMu    sync.Mutex
}

func NewPublisher(registry PresenceRegistry, store SequenceAllocator, key ed25519.PrivateKey, token string) (*Publisher, error) {
	if registry == nil || store == nil {
		return nil, errors.New("publisher dependencies are required")
	}
	if len(key) != ed25519.PrivateKeySize {
		return nil, ErrIdentity
	}
	if !validRegistryToken(token) {
		return nil, ErrRegistryCredential
	}
	keyCopy := append(ed25519.PrivateKey(nil), key...)
	pub := keyCopy.Public().(ed25519.PublicKey)
	id, err := HostID(pub)
	if err != nil {
		return nil, err
	}
	return &Publisher{registry: registry, store: store, key: keyCopy, pub: pub, hostID: id, token: token}, nil
}

func (p *Publisher) publish(ctx context.Context, address string) error {
	seq, err := p.store.NextSequence(ctx, p.hostID)
	if err != nil {
		return errors.New("allocate endpoint sequence")
	}
	record, err := SignEndpoint(p.key, address, seq, time.Now(), MaxTTL)
	if err != nil {
		return err
	}
	return p.registry.Publish(ctx, record, p.pub, p.token)
}

func (p *Publisher) withdraw(ctx context.Context) error {
	seq, err := p.store.NextSequence(ctx, p.hostID)
	if err != nil {
		return errors.New("allocate withdrawal sequence")
	}
	record, err := SignWithdrawal(p.key, seq, time.Now(), MaxTTL)
	if err != nil {
		return err
	}
	return p.registry.Withdraw(ctx, record, p.pub, p.token)
}

// Run announces a ready Quick Tunnel, refreshes before expiry, and retries
// failed publications at a bounded rate. Cancel when the owned tunnel stops,
// then wait for Run to return before starting a new generation. It does not
// create or restart the transport. The observer, if supplied, is synchronous
// and must return promptly; nil error means the latest publication succeeded.
// Shutdown attempts a higher-sequence withdrawal even after ambiguous network
// errors. If that fails, return the error; expiry remains the fallback.
func (p *Publisher) Run(ctx context.Context, address string, observe func(error)) error {
	if err := ValidateQuickTunnelURL(address); err != nil {
		return err
	}
	if !p.runMu.TryLock() {
		return errors.New("publisher already running")
	}
	defer p.runMu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}

	for {
		err := p.publish(ctx, address)
		if observe != nil {
			observe(err)
		}
		delay := RefreshInterval
		if err != nil {
			delay = RetryInterval
		}
		timer := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			timer.Stop()
			// The canceled tunnel context cannot be used for withdrawal.
			stopCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), ShutdownTimeout)
			defer cancel()
			return p.withdraw(stopCtx)
		case <-timer.C:
		}
	}
}
