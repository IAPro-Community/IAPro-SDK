package remoteconnect

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"net"
	"sync"
	"time"
)

const (
	MaxOperationFrame = 64 * 1024
	operationVersion  = 1
	operationTimeout  = 10 * time.Second
	maxOperations     = 128
)

var (
	ErrOperationProtocol  = errors.New("invalid remote operation protocol")
	ErrOperationBusy      = errors.New("remote operation already in flight")
	ErrOperationUncertain = errors.New("remote operation outcome uncertain; do not retry automatically")
)

type operationRequest struct {
	Version uint32          `json:"version"`
	ID      uint32          `json:"id"`
	Name    string          `json:"operation"`
	Payload json.RawMessage `json:"payload"`
}

type OperationResponse struct {
	Version uint32          `json:"version"`
	ID      uint32          `json:"id"`
	Status  string          `json:"status"`
	Payload json.RawMessage `json:"payload"`
}

const (
	OperationOK     = "ok"
	OperationDenied = "denied"
	OperationFailed = "failed"
)

// Operation is an explicit host registration, never an arbitrary URL or
// shell proxy. The handler executes within WithAuthorized: validate payload,
// enforce product permissions, and commit a SHORT effect. No network I/O,
// unbounded work, waiting for user interaction or reentry into SessionGate.
// Long-running/streaming effects require separate host fencing and protocol.
type Operation struct {
	Name   string
	Scopes []string
	Handle func(context.Context, DeviceGrant, json.RawMessage) (json.RawMessage, error)
}

type registeredOperation struct {
	scopes map[string]struct{}
	handle func(context.Context, DeviceGrant, json.RawMessage) (json.RawMessage, error)
}

// OperationRouter is immutable after construction. Exact operation and scope
// allowlists are product-owned, not negotiated from untrusted client input.
type OperationRouter struct {
	operations map[string]registeredOperation
}

func NewOperationRouter(entries []Operation) (*OperationRouter, error) {
	if len(entries) == 0 || len(entries) > maxOperations {
		return nil, ErrOperationProtocol
	}
	router := &OperationRouter{operations: make(map[string]registeredOperation, len(entries))}
	for _, entry := range entries {
		if !deviceScope.MatchString(entry.Name) || entry.Handle == nil ||
			len(entry.Scopes) == 0 || len(entry.Scopes) > 32 {
			return nil, ErrOperationProtocol
		}
		if _, exists := router.operations[entry.Name]; exists {
			return nil, ErrOperationProtocol
		}
		scopes := make(map[string]struct{}, len(entry.Scopes))
		for _, scope := range entry.Scopes {
			if !deviceScope.MatchString(scope) {
				return nil, ErrOperationProtocol
			}
			if _, exists := scopes[scope]; exists {
				return nil, ErrOperationProtocol
			}
			scopes[scope] = struct{}{}
		}
		router.operations[entry.Name] = registeredOperation{scopes, entry.Handle}
	}
	return router, nil
}

// Strict envelope parsing: exact fields, no duplicates or trailing data.
// Nested payload schemas are validated by each registered product operation.
func decodeOperationFields(frame []byte, fields map[string]any) error {
	if len(frame) == 0 || len(frame) > MaxOperationFrame {
		return ErrOperationProtocol
	}
	decoder := json.NewDecoder(bytes.NewReader(frame))
	start, err := decoder.Token()
	if err != nil || start != json.Delim('{') {
		return ErrOperationProtocol
	}
	for decoder.More() {
		name, err := decoder.Token()
		key, ok := name.(string)
		field, exists := fields[key]
		if err != nil || !ok || !exists || decoder.Decode(field) != nil {
			return ErrOperationProtocol
		}
		delete(fields, key)
	}
	end, err := decoder.Token()
	if err != nil || end != json.Delim('}') || len(fields) != 0 {
		return ErrOperationProtocol
	}
	if _, err := decoder.Token(); err != io.EOF {
		return ErrOperationProtocol
	}
	return nil
}

func readOperationFrame(conn net.Conn) ([]byte, error) {
	var header [4]byte
	if _, err := io.ReadFull(conn, header[:]); err != nil {
		return nil, err
	}
	size := binary.BigEndian.Uint32(header[:])
	if size == 0 || size > MaxOperationFrame {
		return nil, ErrOperationProtocol
	}
	frame := make([]byte, int(size))
	if _, err := io.ReadFull(conn, frame); err != nil {
		return nil, err
	}
	return frame, nil
}

func writeOperationFrame(conn net.Conn, frame []byte) error {
	if len(frame) == 0 || len(frame) > MaxOperationFrame {
		return ErrOperationProtocol
	}
	var header [4]byte
	binary.BigEndian.PutUint32(header[:], uint32(len(frame)))
	for _, part := range [][]byte{header[:], frame} {
		n, err := conn.Write(part)
		if err != nil {
			return err
		}
		if n != len(part) {
			return io.ErrShortWrite
		}
	}
	return nil
}

func decodeOperationRequest(frame []byte) (operationRequest, error) {
	var req operationRequest
	fields := map[string]any{"version": &req.Version, "id": &req.ID, "operation": &req.Name, "payload": &req.Payload}
	if decodeOperationFields(frame, fields) != nil || req.Version != operationVersion ||
		req.ID == 0 || !deviceScope.MatchString(req.Name) || !json.Valid(req.Payload) {
		return operationRequest{}, ErrOperationProtocol
	}
	return req, nil
}

func decodeOperationResponse(frame []byte, id uint32) (OperationResponse, error) {
	var res OperationResponse
	fields := map[string]any{"version": &res.Version, "id": &res.ID, "status": &res.Status, "payload": &res.Payload}
	if decodeOperationFields(frame, fields) != nil || res.Version != operationVersion || res.ID != id ||
		!json.Valid(res.Payload) {
		return OperationResponse{}, ErrOperationProtocol
	}
	switch res.Status {
	case OperationOK:
	case OperationDenied, OperationFailed:
		if string(res.Payload) != "null" {
			return OperationResponse{}, ErrOperationProtocol
		}
	default:
		return OperationResponse{}, ErrOperationProtocol
	}
	return res, nil
}

// Serve owns an admitted session until disconnect, protocol error or
// revocation. Only the registered operation runs under the gate. Response
// writes occur outside the gate lock. Sequence IDs reject duplicate/reordered
// requests within a session; they do not provide cross-session idempotency.
func (r *OperationRouter) Serve(session *RemoteSession) {
	if session == nil {
		return
	}
	defer session.Close()
	if r == nil {
		return
	}
	conn := session.Channel()
	for id := uint32(1); id != 0 && session.Context().Err() == nil; id++ {
		// The gate closes the transport at session expiry or revocation.
		// Bound a stalled reader without accepting unbounded payloads.
		if conn.SetReadDeadline(time.Now().Add(remoteSessionTTL)) != nil {
			return
		}
		frame, err := readOperationFrame(conn)
		req, decodeErr := decodeOperationRequest(frame)
		if err != nil || decodeErr != nil || req.ID != id {
			return
		}
		res := OperationResponse{Version: operationVersion, ID: id, Status: OperationDenied, Payload: json.RawMessage("null")}
		entry, exists := r.operations[req.Name]
		err = session.WithAuthorized(session.Context(), func(ctx context.Context, grant DeviceGrant) error {
			if _, allowed := entry.scopes[grant.Scope]; !exists || !allowed {
				return nil
			}
			payload, err := entry.handle(ctx, grant, req.Payload)
			// An effect may have committed despite error. Never retry it.
			res.Status = OperationFailed
			if err == nil && ctx.Err() == nil && len(payload) <= MaxOperationFrame && json.Valid(payload) {
				res.Status, res.Payload = OperationOK, payload
			}
			return nil
		})
		if err != nil {
			return
		}
		encoded, err := json.Marshal(res)
		if err != nil || len(encoded) > MaxOperationFrame {
			// The handler may have committed, so close rather than issue
			// an apparent denial or retryable response.
			return
		}
		if conn.SetWriteDeadline(time.Now().Add(operationTimeout)) != nil || writeOperationFrame(conn, encoded) != nil {
			return
		}
	}
}

// OperationClient owns only an already admitted channel. It is intentionally
// single-flight: no hidden queue or auto retry after ambiguous effects.
type OperationClient struct {
	conn net.Conn
	mu   sync.Mutex
	next uint32
}

func NewOperationClient(admitted net.Conn) (*OperationClient, error) {
	if admitted == nil {
		return nil, ErrOperationProtocol
	}
	return &OperationClient{conn: admitted, next: 1}, nil
}

func (c *OperationClient) Call(ctx context.Context, name string, payload json.RawMessage) (OperationResponse, error) {
	if c == nil || ctx == nil || ctx.Err() != nil || !deviceScope.MatchString(name) ||
		len(payload) > MaxOperationFrame || !json.Valid(payload) {
		return OperationResponse{}, ErrOperationProtocol
	}
	if !c.mu.TryLock() {
		return OperationResponse{}, ErrOperationBusy
	}
	defer c.mu.Unlock()
	if c.next == 0 {
		return OperationResponse{}, ErrOperationProtocol
	}
	req := operationRequest{Version: operationVersion, ID: c.next, Name: name, Payload: payload}
	frame, err := json.Marshal(req)
	if err != nil || len(frame) > MaxOperationFrame {
		return OperationResponse{}, ErrOperationProtocol
	}
	run, cancel := context.WithTimeout(ctx, operationTimeout)
	defer cancel()
	if run.Err() != nil {
		return OperationResponse{}, ErrOperationProtocol
	}
	ok := false
	stop := context.AfterFunc(run, func() { _ = c.conn.Close() })
	defer func() {
		stop()
		if !ok {
			c.next = 0
			_ = c.conn.Close()
		}
	}()
	deadline, _ := run.Deadline()
	if c.conn.SetDeadline(deadline) != nil || writeOperationFrame(c.conn, frame) != nil {
		return OperationResponse{}, ErrOperationUncertain
	}
	raw, err := readOperationFrame(c.conn)
	res, decodeErr := decodeOperationResponse(raw, c.next)
	if err != nil || decodeErr != nil || !stop() || run.Err() != nil ||
		c.conn.SetDeadline(time.Time{}) != nil {
		return OperationResponse{}, ErrOperationUncertain
	}
	c.next++
	ok = true
	return res, nil
}
