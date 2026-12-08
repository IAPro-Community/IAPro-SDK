//go:build js && wasm

package remoteconnect

import (
	"bytes"
	"context"
	"crypto"
	"crypto/ed25519"
	"syscall/js"
	"testing"
	"time"
)

func TestBrowserWebCryptoSigner(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	subtle := js.Global().Get("crypto").Get("subtle")
	keys, err := awaitBrowserPromise(ctx, func() js.Value {
		return subtle.Call("generateKey", "Ed25519", false, js.ValueOf([]any{"sign", "verify"}))
	}, func() {})
	if err != nil {
		t.Fatal("generate Web Crypto key:", err)
	}
	raw, err := awaitBrowserPromise(ctx, func() js.Value {
		return subtle.Call("exportKey", "raw", keys.Get("publicKey"))
	}, func() {})
	if err != nil {
		t.Fatal("export public key:", err)
	}
	pub := make(ed25519.PublicKey, ed25519.PublicKeySize)
	if js.CopyBytesToGo(pub, js.Global().Get("Uint8Array").New(raw)) != len(pub) {
		t.Fatal("invalid public key")
	}
	signer, err := NewWebCryptoSigner(ctx, keys.Get("privateKey"), pub)
	if err != nil {
		t.Fatal(err)
	}
	msg := []byte("synthetic TLS signing input")
	sig, err := signer.Sign(nil, msg, crypto.Hash(0))
	if err != nil || !ed25519.Verify(pub, msg, sig) {
		t.Fatal("Web Crypto signature invalid")
	}
	if _, err := signer.Sign(nil, msg, crypto.SHA256); err == nil {
		t.Fatal("hashed Ed25519 input accepted")
	}
	wrong, _ := tlsFixtureKey(t)
	wrongSigner, err := NewWebCryptoSigner(ctx, keys.Get("privateKey"), wrong)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := wrongSigner.Sign(nil, msg, crypto.Hash(0)); err == nil {
		t.Fatal("incorrect pinned key accepted")
	}
	if _, err := awaitBrowserPromise(ctx, func() js.Value {
		return subtle.Call("exportKey", "pkcs8", keys.Get("privateKey"))
	}, func() {}); err == nil {
		t.Fatal("private key unexpectedly exportable")
	}
	// Complete a standard TLS handshake using Web Crypto for the device.
	hostPub, hostKey := tlsFixtureKey(t)
	a, b := binaryFixture()
	serverStream, err := OpenBinaryStream(ctx, a)
	if err != nil {
		t.Fatal(err)
	}
	defer serverStream.Close()
	clientStream, err := OpenBinaryStream(ctx, b)
	if err != nil {
		t.Fatal(err)
	}
	defer clientStream.Close()
	server := make(chan tlsResult, 1)
	go func() {
		conn, err := (&HostIdentity{key: hostKey}).AcceptPeerTLS(ctx, serverStream, pub)
		server <- tlsResult{conn, err}
	}()
	client, err := DialPeerTLS(ctx, clientStream, signer, hostPub)
	if err != nil {
		t.Fatal(err)
	}
	if result := <-server; result.err != nil {
		t.Fatal(result.err)
	}
	if !client.ConnectionState().HandshakeComplete {
		t.Fatal("TLS handshake incomplete")
	}
}

func TestBrowserBinarySocketPort(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	object := js.Global().Get("Object").New()
	promise := js.Global().Get("Promise")
	closed := 0
	var written []byte
	read := js.FuncOf(func(_ js.Value, _ []js.Value) any {
		return promise.Call("resolve", browserBytes([]byte{1, 2, 3}))
	})
	write := js.FuncOf(func(_ js.Value, args []js.Value) any {
		written = make([]byte, args[0].Get("byteLength").Int())
		js.CopyBytesToGo(written, args[0])
		return promise.Call("resolve")
	})
	closeFn := js.FuncOf(func(_ js.Value, _ []js.Value) any {
		closed++
		return nil
	})
	defer read.Release()
	defer write.Release()
	defer closeFn.Release()
	object.Set("readFrame", read)
	object.Set("writeFrame", write)
	object.Set("close", closeFn)
	socket, err := NewBrowserBinarySocket(object)
	if err != nil {
		t.Fatal(err)
	}
	got, err := socket.ReadFrame(ctx, 3)
	if err != nil || !bytes.Equal(got, []byte{1, 2, 3}) {
		t.Fatal("read bridge failed")
	}
	if err := socket.WriteFrame(ctx, []byte{4, 5}); err != nil || !bytes.Equal(written, []byte{4, 5}) {
		t.Fatal("write bridge failed")
	}
	if _, err := socket.ReadFrame(ctx, 2); err == nil {
		t.Fatal("oversized bridge message accepted")
	}
	_ = socket.Close()
	if closed != 1 {
		t.Fatalf("expected exactly one close, got %d", closed)
	}
}
