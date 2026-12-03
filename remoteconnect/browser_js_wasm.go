//go:build js && wasm

package remoteconnect

import (
	"context"
	"crypto"
	"crypto/ed25519"
	"errors"
	"io"
	"sync"
	"sync/atomic"
	"syscall/js"
	"time"
)

var ErrBrowserBridge = errors.New("remote browser bridge unavailable or invalid")

type browserResult struct {
	value js.Value
	err   error
}

// awaitBrowserPromise is called from a Go goroutine, never directly from a
// synchronous JS callback. A canceled waiter does not release callbacks still
// owned by a live Promise. They are released when the Promise settles.
// Callers bound outstanding promises and must close their transport on cancel.
func awaitBrowserPromise(ctx context.Context, start func() js.Value, settled func()) (value js.Value, err error) {
	if ctx.Err() != nil {
		settled()
		return js.Undefined(), ErrBrowserBridge
	}
	result := make(chan browserResult, 1)
	var resolve, reject js.Func
	var once sync.Once
	finish := func(r browserResult) {
		once.Do(func() {
			resolve.Release()
			reject.Release()
			settled()
			result <- r
		})
	}
	resolve = js.FuncOf(func(_ js.Value, args []js.Value) any {
		var v js.Value
		if len(args) != 0 {
			v = args[0]
		}
		finish(browserResult{value: v})
		return nil
	})
	reject = js.FuncOf(func(_ js.Value, _ []js.Value) any {
		finish(browserResult{err: ErrBrowserBridge})
		return nil
	})
	// Web Crypto and the trusted socket adapter return native Promises.
	// Suppress synchronous JS exception details, never log key/input values.
	func() {
		defer func() {
			if recover() != nil {
				finish(browserResult{err: ErrBrowserBridge})
			}
		}()
		start().Call("then", resolve, reject)
	}()
	select {
	case <-ctx.Done():
		return js.Undefined(), ErrBrowserBridge
	case r := <-result:
		if ctx.Err() != nil {
			return js.Undefined(), ErrBrowserBridge
		}
		return r.value, r.err
	}
}

func browserBytes(data []byte) js.Value {
	v := js.Global().Get("Uint8Array").New(len(data))
	js.CopyBytesToJS(v, data)
	return v
}

// WebCryptoSigner bridges standard crypto.Signer to a non-extractable Ed25519
// CryptoKey held by the stable browser origin. No private bytes enter WASM.
// A sign operation that times out retains the one-operation lock until the
// native Promise settles; it cannot cause unlimited outstanding sign calls.
type WebCryptoSigner struct {
	ctx  context.Context
	key  js.Value
	pub  ed25519.PublicKey
	busy atomic.Bool
}

// NewWebCryptoSigner requires a trusted CryptoKey from the identity store,
// not a value supplied by a remote peer. The caller must retain the same
// signer for a connection lifecycle and perform blocking Go work in goroutines.
func NewWebCryptoSigner(ctx context.Context, privateKey js.Value, publicKey ed25519.PublicKey) (signer *WebCryptoSigner, err error) {
	defer func() {
		if recover() != nil {
			signer, err = nil, ErrBrowserBridge
		}
	}()
	if ctx == nil || ctx.Err() != nil || len(publicKey) != ed25519.PublicKeySize ||
		privateKey.Type() != js.TypeObject || privateKey.Get("type").String() != "private" ||
		privateKey.Get("extractable").Type() != js.TypeBoolean || privateKey.Get("extractable").Bool() ||
		privateKey.Get("algorithm").Get("name").String() != "Ed25519" {
		return nil, ErrBrowserBridge
	}
	return &WebCryptoSigner{ctx: ctx, key: privateKey, pub: append(ed25519.PublicKey(nil), publicKey...)}, nil
}

func (s *WebCryptoSigner) Public() crypto.PublicKey {
	return append(ed25519.PublicKey(nil), s.pub...)
}

func (s *WebCryptoSigner) Sign(_ io.Reader, message []byte, opts crypto.SignerOpts) (signature []byte, err error) {
	defer func() {
		if recover() != nil {
			signature, err = nil, ErrBrowserBridge
		}
	}()
	if s == nil || opts == nil || opts.HashFunc() != crypto.Hash(0) || len(message) > 64*1024 || s.ctx.Err() != nil {
		return nil, ErrBrowserBridge
	}
	if options, ok := opts.(*ed25519.Options); ok && options.Context != "" {
		return nil, ErrBrowserBridge
	}
	if !s.busy.CompareAndSwap(false, true) {
		return nil, ErrBrowserBridge
	}
	ctx, cancel := context.WithTimeout(s.ctx, 10*time.Second)
	defer cancel()
	v, err := awaitBrowserPromise(ctx, func() js.Value {
		return js.Global().Get("crypto").Get("subtle").Call("sign", "Ed25519", s.key, browserBytes(message))
	}, func() { s.busy.Store(false) })
	if err != nil || v.Type() != js.TypeObject || !v.InstanceOf(js.Global().Get("ArrayBuffer")) || v.Get("byteLength").Int() != ed25519.SignatureSize {
		return nil, ErrBrowserBridge
	}
	signature = make([]byte, ed25519.SignatureSize)
	if js.CopyBytesToGo(signature, js.Global().Get("Uint8Array").New(v)) != len(signature) ||
		!ed25519.Verify(s.pub, message, signature) {
		return nil, ErrBrowserBridge
	}
	return signature, nil
}

// BrowserBinarySocket adapts the trusted binary-socket.mjs object to the
// Go BinarySocket port. The adapter has one read and one write in flight;
// context cancellation closes it, so Promise callbacks settle.
type BrowserBinarySocket struct {
	adapter js.Value
	once    sync.Once
	reading atomic.Bool
	writing atomic.Bool
	closed  atomic.Bool
}

func NewBrowserBinarySocket(adapter js.Value) (socket *BrowserBinarySocket, err error) {
	defer func() {
		if recover() != nil {
			socket, err = nil, ErrBrowserBridge
		}
	}()
	if adapter.Type() != js.TypeObject {
		return nil, ErrBrowserBridge
	}
	for _, method := range []string{"readFrame", "writeFrame", "close"} {
		if adapter.Get(method).Type() != js.TypeFunction {
			return nil, ErrBrowserBridge
		}
	}
	return &BrowserBinarySocket{adapter: adapter}, nil
}

func (s *BrowserBinarySocket) ReadFrame(ctx context.Context, maxBytes int) (frame []byte, err error) {
	defer func() {
		if recover() != nil {
			frame, err = nil, ErrBrowserBridge
			_ = s.Close()
		}
	}()
	if ctx == nil || s.closed.Load() || maxBytes <= 0 || maxBytes > MaxBinaryFrame || !s.reading.CompareAndSwap(false, true) {
		return nil, ErrBrowserBridge
	}
	v, err := awaitBrowserPromise(ctx, func() js.Value {
		return s.adapter.Call("readFrame", maxBytes)
	}, func() { s.reading.Store(false) })
	if err != nil || !v.InstanceOf(js.Global().Get("Uint8Array")) || v.Get("byteLength").Int() <= 0 || v.Get("byteLength").Int() > maxBytes {
		_ = s.Close()
		return nil, ErrBrowserBridge
	}
	frame = make([]byte, v.Get("byteLength").Int())
	if js.CopyBytesToGo(frame, v) != len(frame) {
		_ = s.Close()
		return nil, ErrBrowserBridge
	}
	return frame, nil
}

func (s *BrowserBinarySocket) WriteFrame(ctx context.Context, frame []byte) (err error) {
	defer func() {
		if recover() != nil {
			err = ErrBrowserBridge
			_ = s.Close()
		}
	}()
	if ctx == nil || s.closed.Load() || len(frame) == 0 || len(frame) > MaxBinaryFrame || !s.writing.CompareAndSwap(false, true) {
		return ErrBrowserBridge
	}
	_, err = awaitBrowserPromise(ctx, func() js.Value {
		return s.adapter.Call("writeFrame", browserBytes(frame))
	}, func() { s.writing.Store(false) })
	if err != nil {
		_ = s.Close()
	}
	return err
}

func (s *BrowserBinarySocket) Close() (err error) {
	defer func() {
		if recover() != nil {
			err = ErrBrowserBridge
		}
	}()
	s.once.Do(func() {
		s.closed.Store(true)
		s.adapter.Call("close")
	})
	return nil
}

var _ crypto.Signer = (*WebCryptoSigner)(nil)
var _ BinarySocket = (*BrowserBinarySocket)(nil)
