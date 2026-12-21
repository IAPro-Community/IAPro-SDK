package remoteconnect

import (
	"context"
	"crypto"
	"crypto/ed25519"
	"crypto/tls"
	"net"
	"time"
)

// ClientPeerConfig is built from independently trusted launcher configuration,
// pinned host identity and local device key. The endpoint must already be
// accepted by the durable sequence floor. The outer transport must have sent
// exactly the matching public selector before handing its stream to the SDK.
type ClientPeerConfig struct {
	Endpoint    Endpoint
	HostKey     ed25519.PublicKey
	Signer      crypto.Signer
	Context     ChannelContext
	MinSequence uint64
}

func dialBoundPeer(ctx context.Context, stream net.Conn, cfg ClientPeerConfig, purpose string) (*tls.Conn, error) {
	if stream == nil {
		return nil, ErrRemoteAdmission
	}
	ok := false
	defer func() {
		if !ok {
			_ = stream.Close()
		}
	}()
	if ctx == nil || ctx.Err() != nil || cfg.Signer == nil || cfg.Context.Purpose != purpose ||
		cfg.Endpoint.Sequence < cfg.MinSequence || !deviceScope.MatchString(cfg.Context.Scope) {
		return nil, ErrRemoteAdmission
	}
	if raw, valid := cfg.Signer.(ed25519.PrivateKey); valid && len(raw) != ed25519.PrivateKeySize {
		return nil, ErrRemoteAdmission
	}
	device, valid := cfg.Signer.Public().(ed25519.PublicKey)
	if !valid {
		return nil, ErrRemoteAdmission
	}
	expected, err := NewPeerContext(cfg.Endpoint, cfg.HostKey, device, cfg.Context.Audience, purpose, cfg.Context.ClientNonce, time.Now())
	if err != nil || expected != cfg.Context.PeerContext {
		return nil, ErrRemoteAdmission
	}
	conn, err := DialPeerTLS(ctx, stream, cfg.Signer, cfg.HostKey)
	if err != nil || BindPeerTLS(ctx, conn, cfg.Endpoint, cfg.HostKey, device, cfg.Context, false, time.Now()) != nil {
		return nil, ErrRemoteAdmission
	}
	ok = true
	return conn, nil
}

// DialAuthorizedResume takes ownership of the stream. It returns a live TLS
// connection only after exact context confirmation and explicit host admission.
// Caller owns its lifetime and operation protocol; closure/revocation must be
// observed as disconnection, never as permission to open another identity.
func DialAuthorizedResume(ctx context.Context, stream net.Conn, cfg ClientPeerConfig) (*tls.Conn, error) {
	conn, err := dialBoundPeer(ctx, stream, cfg, PeerResume)
	if err != nil {
		return nil, err
	}
	if err := AwaitResumeAdmission(ctx, conn); err != nil {
		return nil, err
	}
	return conn, nil
}

// PairOverBoundStream sends the offer secret and reader digest only after
// mutual pinning and context binding. The caller must persist its candidate
// credential before invoking this operation, and never infer approval from a
// failed or interrupted connection. The restricted channel always closes.
func PairOverBoundStream(ctx context.Context, stream net.Conn, cfg ClientPeerConfig, offerID, secret, readerHash string, display func(string)) error {
	conn, err := dialBoundPeer(ctx, stream, cfg, PeerPair)
	if err != nil {
		return err
	}
	return CompletePairingClient(ctx, conn, offerID, secret, readerHash, display)
}
