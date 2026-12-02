package remoteconnect

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"testing"
	"time"
)

type testSequence struct {
	value uint64
}

func (s *testSequence) NextSequence(_ context.Context, _ string) (uint64, error) {
	s.value++
	return s.value, nil
}

type testPresenceRegistry struct {
	endpoints   []Endpoint
	withdrawals []Withdrawal
	publishErr  error
	withdrawErr error
}

func (r *testPresenceRegistry) Publish(_ context.Context, e Endpoint, key ed25519.PublicKey, _ string) error {
	if err := VerifyEndpoint(e, key, time.Now()); err != nil {
		return err
	}
	r.endpoints = append(r.endpoints, e)
	return r.publishErr
}

func (r *testPresenceRegistry) Withdraw(ctx context.Context, w Withdrawal, key ed25519.PublicKey, _ string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := VerifyWithdrawal(w, key, time.Now()); err != nil {
		return err
	}
	r.withdrawals = append(r.withdrawals, w)
	return r.withdrawErr
}

func TestPublisherLifecycle(t *testing.T) {
	_, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	token := base64.RawURLEncoding.EncodeToString(make([]byte, 32))
	store := &testSequence{}
	registry := &testPresenceRegistry{}
	p, err := NewPublisher(registry, store, key, token)
	if err != nil {
		t.Fatal(err)
	}
	for _, address := range []string{"https://first.trycloudflare.com", "https://second.trycloudflare.com"} {
		ctx, cancel := context.WithCancel(context.Background())
		err := p.Run(ctx, address, func(err error) {
			cancel()
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	if len(registry.endpoints) != 2 || len(registry.withdrawals) != 2 {
		t.Fatal("missing lifecycle records")
	}
	for i, e := range registry.endpoints {
		w := registry.withdrawals[i]
		if e.HostID != w.HostID || e.Sequence != uint64(i*2+1) || w.Sequence != e.Sequence+1 {
			t.Fatalf("unexpected sequence at generation %d", i)
		}
	}
	if registry.endpoints[0].HostID != registry.endpoints[1].HostID {
		t.Fatal("identity changed after URL rotation")
	}

	registry.publishErr = errors.New("ambiguous publication")
	registry.withdrawErr = errors.New("unavailable")
	ctx, cancel := context.WithCancel(context.Background())
	err = p.Run(ctx, "https://third.trycloudflare.com", func(got error) {
		if !errors.Is(got, registry.publishErr) {
			t.Errorf("publish error missing: %v", got)
		}
		cancel()
	})
	if !errors.Is(err, registry.withdrawErr) || len(registry.withdrawals) != 3 || registry.withdrawals[2].Sequence != 6 {
		t.Fatalf("ambiguous publication was not withdrawn: %v", err)
	}
}

func TestWithdrawalDomain(t *testing.T) {
	pub, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Unix(1780000000, 0)
	w, err := SignWithdrawal(key, 2, now, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if err := VerifyWithdrawal(w, pub, now); err != nil {
		t.Fatal(err)
	}
	tampered := w
	tampered.Sequence++
	if !errors.Is(VerifyWithdrawal(tampered, pub, now), ErrSignature) {
		t.Fatal("tampered withdrawal accepted")
	}
	e, err := SignEndpoint(key, "https://valid.trycloudflare.com", 2, now, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	w.Signature = e.Signature
	if !errors.Is(VerifyWithdrawal(w, pub, now), ErrSignature) {
		t.Fatal("publication signature accepted as withdrawal")
	}
}
