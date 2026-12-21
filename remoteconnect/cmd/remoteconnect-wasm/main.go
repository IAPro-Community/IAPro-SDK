//go:build js && wasm

package main

import (
	"context"
	"crypto/ed25519"
	"crypto/tls"
	"encoding/base64"
	"encoding/json"
	"sync"
	"syscall/js"
	"time"

	rc "github.com/IAPro-Community/IAPro-SDK/remoteconnect"
)

// Only trusted stable-origin launcher code may call this API. It is a
// single-channel transport runtime, not a product API or authorization UI.
type operation struct {
	id     string
	ctx    context.Context
	cancel context.CancelFunc
	conn   *tls.Conn
	client *rc.OperationClient
}

var (
	mu      sync.Mutex
	current *operation
)

func publicKey(value string) (ed25519.PublicKey, bool) {
	raw, err := base64.RawURLEncoding.Strict().DecodeString(value)
	return raw, err == nil && len(raw) == ed25519.PublicKeySize &&
		base64.RawURLEncoding.EncodeToString(raw) == value
}

func textField(object js.Value, name string, max int) string {
	v := object.Get(name)
	if v.Type() != js.TypeString {
		return ""
	}
	s := v.String()
	if len(s) > max {
		return ""
	}
	return s
}

func promise(work func() (any, error)) js.Value {
	executor := js.FuncOf(func(_ js.Value, args []js.Value) any {
		resolve, reject := args[0], args[1]
		go func() {
			defer func() {
				if recover() != nil {
					reject.Invoke(js.Global().Get("Error").New("remote runtime unavailable"))
				}
			}()
			value, err := work()
			if err != nil {
				reject.Invoke(js.Global().Get("Error").New("remote runtime unavailable"))
				return
			}
			resolve.Invoke(value)
		}()
		return nil
	})
	defer executor.Release()
	return js.Global().Get("Promise").New(executor)
}

func release(op *operation) {
	op.cancel()
	mu.Lock()
	defer mu.Unlock()
	if current == op {
		current = nil
	}
}

func start(input js.Value) (result any, err error) {
	id := textField(input, "id", 43)
	if _, ok := publicKey(id); !ok {
		return nil, rc.ErrBrowserBridge
	}
	socket, err := rc.NewBrowserBinarySocket(input.Get("socket"))
	if err != nil {
		return nil, err
	}
	owned := false
	defer func() {
		if !owned {
			_ = socket.Close()
		}
	}()
	mu.Lock()
	if current != nil {
		mu.Unlock()
		return nil, rc.ErrBrowserBridge
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
	op := &operation{id: id, ctx: ctx, cancel: cancel}
	current = op
	mu.Unlock()
	keep := false
	defer func() {
		if !keep {
			release(op)
		}
	}()

	var endpoint rc.Endpoint
	var binding rc.ChannelContext
	recordJSON := textField(input, "endpointJSON", 2048)
	selectorJSON := textField(input, "selectorJSON", rc.MaxResumeSelectorBytes)
	if json.Unmarshal([]byte(recordJSON), &endpoint) != nil ||
		json.Unmarshal([]byte(selectorJSON), &binding) != nil {
		return nil, rc.ErrBrowserBridge
	}
	host, hostOK := publicKey(textField(input, "hostPublicKey", 43))
	device, deviceOK := publicKey(textField(input, "devicePublicKey", 43))
	if !hostOK || !deviceOK {
		return nil, rc.ErrBrowserBridge
	}
	signer, err := rc.NewWebCryptoSigner(ctx, input.Get("privateKey"), device)
	if err != nil {
		return nil, err
	}
	// Decimal string avoids precision conversion through syscall/js.Int.
	var floor uint64
	if json.Unmarshal([]byte(textField(input, "minSequence", 16)), &floor) != nil ||
		floor > (1<<53)-1 || endpoint.Sequence < floor {
		return nil, rc.ErrBrowserBridge
	}
	expected, err := rc.NewPeerContext(endpoint, host, device, binding.Audience, binding.Purpose, binding.ClientNonce, time.Now())
	if err != nil || expected != binding.PeerContext ||
		(binding.Purpose != rc.PeerPair && binding.Purpose != rc.PeerResume) {
		return nil, rc.ErrBrowserBridge
	}
	// Rebuild the public wire frame instead of forwarding unknown fields.
	var selector any = binding
	offerID := textField(input, "offerID", 43)
	if binding.Purpose == rc.PeerPair {
		if _, ok := publicKey(offerID); !ok || input.Get("onCode").Type() != js.TypeFunction {
			return nil, rc.ErrBrowserBridge
		}
		selector = struct {
			rc.ChannelContext
			OfferID   string `json:"offer_id"`
			PublicKey string `json:"device_public_key"`
		}{binding, offerID, textField(input, "devicePublicKey", 43)}
	}
	frame, err := json.Marshal(selector)
	if err != nil || len(frame) > rc.MaxResumeSelectorBytes {
		return nil, rc.ErrBrowserBridge
	}
	send, endSend := context.WithTimeout(ctx, 5*time.Second)
	err = socket.WriteFrame(send, frame)
	endSend()
	if err != nil {
		return nil, err
	}
	stream, err := rc.OpenBinaryStream(ctx, socket)
	if err != nil {
		return nil, err
	}
	owned = true
	defer func() {
		if !keep {
			_ = stream.Close()
		}
	}()
	cfg := rc.ClientPeerConfig{Endpoint: endpoint, HostKey: host, Signer: signer, Context: binding, MinSequence: floor}
	if binding.Purpose == rc.PeerPair {
		err := rc.PairOverBoundStream(ctx, stream, cfg, offerID, textField(input, "secret", 43),
			textField(input, "readerHash", 43), func(code string) { input.Get("onCode").Invoke(code) })
		if err != nil {
			return nil, err
		}
		return "LOCAL_APPROVED", nil
	}
	conn, err := rc.DialAuthorizedResume(ctx, stream, cfg)
	if err != nil {
		return nil, err
	}
	client, err := rc.NewOperationClient(conn)
	if err != nil {
		return nil, err
	}
	mu.Lock()
	if ctx.Err() != nil || current != op {
		mu.Unlock()
		return nil, rc.ErrBrowserBridge
	}
	op.conn = conn
	op.client = client
	mu.Unlock()
	keep = true
	go func() {
		<-stream.Done()
		release(op)
	}()
	return "ADMITTED", nil
}

func find(id string) *operation {
	mu.Lock()
	defer mu.Unlock()
	if current == nil || current.id != id || current.conn == nil || current.ctx.Err() != nil {
		return nil
	}
	return current
}

func main() {
	startFn := js.FuncOf(func(_ js.Value, args []js.Value) any {
		if len(args) != 1 || args[0].Type() != js.TypeObject {
			return promise(func() (any, error) { return nil, rc.ErrBrowserBridge })
		}
		input := args[0]
		return promise(func() (any, error) { return start(input) })
	})
	closeFn := js.FuncOf(func(_ js.Value, args []js.Value) any {
		if len(args) == 1 && args[0].Type() == js.TypeString {
			mu.Lock()
			if current != nil && current.id == args[0].String() {
				current.cancel()
			}
			mu.Unlock()
		}
		return nil
	})
	// The opaque operation ID scopes cancellation, status and requests.
	// There is no raw read/write capability and no automatic retry.
	requestFn := js.FuncOf(func(_ js.Value, args []js.Value) any {
		if len(args) != 3 || args[0].Type() != js.TypeString || args[1].Type() != js.TypeString || args[2].Type() != js.TypeString {
			return promise(func() (any, error) { return nil, rc.ErrBrowserBridge })
		}
		id, name, payload := args[0].String(), args[1].String(), args[2].String()
		return promise(func() (any, error) {
			op := find(id)
			if op == nil || len(name) > 64 || len(payload) > rc.MaxOperationFrame {
				return nil, rc.ErrBrowserBridge
			}
			res, err := op.client.Call(op.ctx, name, json.RawMessage(payload))
			if err != nil {
				return nil, err
			}
			encoded, err := json.Marshal(res)
			if err != nil {
				return nil, err
			}
			return string(encoded), nil
		})
	})
	activeFn := js.FuncOf(func(_ js.Value, args []js.Value) any {
		return len(args) == 1 && args[0].Type() == js.TypeString && find(args[0].String()) != nil
	})
	js.Global().Set("iaproRemoteConnectV1", map[string]any{
		"start": startFn, "close": closeFn, "active": activeFn, "request": requestFn,
	})
	select {}
}
