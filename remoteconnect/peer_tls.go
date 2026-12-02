package remoteconnect

import (
	"context"
	"crypto"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"errors"
	"math/big"
	"net"
	"time"
)

const (
	peerTLSProtocol         = "iapro-remoteconnect/1"
	peerTLSHandshakeTimeout = 10 * time.Second
)

var ErrPeerTLS = errors.New("remote peer TLS authentication failed")

// DialPeerTLS establishes a mutually pinned TLS 1.3 channel over an ordered,
// reliable byte stream owned by the caller. The caller must independently
// authenticate the host pin. No WebSocket framing or browser transport is
// provided here. A successful handshake is NOT product-session admission.
// The trusted signer must implement Ed25519 and return promptly.
func DialPeerTLS(ctx context.Context, stream net.Conn, signer crypto.Signer, pinnedHost ed25519.PublicKey) (*tls.Conn, error) {
	return openPeerTLS(ctx, stream, signer, pinnedHost, false)
}

// AcceptPeerTLS requires the device key to be independently selected from an
// approved pairing intent or active grant, never from untrusted peer input.
// The caller rechecks the grant, role and current tunnel generation before
// admission and on privileged effects. Close the channel on revocation.
func (h *HostIdentity) AcceptPeerTLS(ctx context.Context, stream net.Conn, pinnedDevice ed25519.PublicKey) (*tls.Conn, error) {
	if h == nil {
		if stream != nil {
			_ = stream.Close()
		}
		return nil, ErrPeerTLS
	}
	return openPeerTLS(ctx, stream, h.key, pinnedDevice, true)
}

func openPeerTLS(ctx context.Context, stream net.Conn, signer crypto.Signer, pinned ed25519.PublicKey, server bool) (*tls.Conn, error) {
	if stream == nil {
		return nil, ErrPeerTLS
	}
	ok := false
	defer func() {
		if !ok {
			_ = stream.Close()
		}
	}()
	if ctx == nil || ctx.Err() != nil || signer == nil || len(pinned) != ed25519.PublicKeySize {
		return nil, ErrPeerTLS
	}
	// A typed nil/malformed raw Ed25519 key must not reach Public(), which
	// assumes a valid private key. Other signer implementations are trusted.
	if key, raw := signer.(ed25519.PrivateKey); raw && len(key) != ed25519.PrivateKeySize {
		return nil, ErrPeerTLS
	}
	local, valid := signer.Public().(ed25519.PublicKey)
	if !valid || len(local) != ed25519.PublicKeySize || local.Equal(pinned) {
		return nil, ErrPeerTLS
	}
	pin := append(ed25519.PublicKey(nil), pinned...)
	ctx, cancel := context.WithTimeout(ctx, peerTLSHandshakeTimeout)
	defer cancel()
	cert, err := peerTLSCertificate(signer, server, time.Now())
	if err != nil || ctx.Err() != nil {
		return nil, ErrPeerTLS
	}
	cfg := &tls.Config{
		MinVersion: tls.VersionTLS13, MaxVersion: tls.VersionTLS13,
		Certificates: []tls.Certificate{cert}, NextProtos: []string{peerTLSProtocol},
		SessionTicketsDisabled: true,
		VerifyConnection: func(state tls.ConnectionState) error {
			return verifyPeerTLS(state, pin, server, time.Now())
		},
	}
	var conn *tls.Conn
	if server {
		// The custom verifier replaces public CA validation with an exact pin.
		cfg.ClientAuth = tls.RequireAnyClientCert
		conn = tls.Server(stream, cfg)
	} else {
		// The host has no stable DNS certificate identity. This is safe ONLY
		// with the mandatory exact-key VerifyConnection above; no CA fallback.
		cfg.InsecureSkipVerify = true
		conn = tls.Client(stream, cfg)
	}
	if err := conn.HandshakeContext(ctx); err != nil {
		return nil, ErrPeerTLS
	}
	ok = true
	return conn, nil
}

func peerTLSCertificate(signer crypto.Signer, server bool, now time.Time) (tls.Certificate, error) {
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 128))
	if err != nil {
		return tls.Certificate{}, ErrPeerTLS
	}
	serial.Add(serial, big.NewInt(1))
	usage := x509.ExtKeyUsageClientAuth
	if server {
		usage = x509.ExtKeyUsageServerAuth
	}
	// The self-signed envelope carries the pinned key, not a hostname or CA.
	tmpl := &x509.Certificate{
		SerialNumber: serial, Subject: pkix.Name{CommonName: "IAPro Remote Connect"},
		NotBefore: now.Add(-2 * time.Minute), NotAfter: now.Add(24 * time.Hour),
		KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{usage},
		BasicConstraintsValid: true,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, signer.Public(), signer)
	if err != nil {
		return tls.Certificate{}, ErrPeerTLS
	}
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: signer}, nil
}

func verifyPeerTLS(state tls.ConnectionState, pinned ed25519.PublicKey, server bool, now time.Time) error {
	if state.Version != tls.VersionTLS13 || state.NegotiatedProtocol != peerTLSProtocol || state.DidResume || len(state.PeerCertificates) != 1 {
		return ErrPeerTLS
	}
	cert := state.PeerCertificates[0]
	key, valid := cert.PublicKey.(ed25519.PublicKey)
	usage := x509.ExtKeyUsageServerAuth
	if server {
		usage = x509.ExtKeyUsageClientAuth
	}
	if !valid || !key.Equal(pinned) || cert.IsCA || now.Before(cert.NotBefore) || !now.Before(cert.NotAfter) ||
		cert.KeyUsage != x509.KeyUsageDigitalSignature || len(cert.ExtKeyUsage) != 1 || cert.ExtKeyUsage[0] != usage ||
		cert.SignatureAlgorithm != x509.PureEd25519 || len(cert.UnhandledCriticalExtensions) != 0 ||
		cert.CheckSignature(cert.SignatureAlgorithm, cert.RawTBSCertificate, cert.Signature) != nil {
		return ErrPeerTLS
	}
	return nil
}
