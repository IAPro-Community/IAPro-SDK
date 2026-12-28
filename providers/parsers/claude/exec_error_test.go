package claude

import (
	"errors"
	"testing"

	"github.com/IAPro-Community/IAPro-SDK/model"
)

func TestExecDecoderClassifiesJSONLFailure(t *testing.T) {
	tests := []struct {
		name     string
		result   string
		wantKind model.FailureKind
	}{
		{
			name:     "rate limit",
			result:   `{"type":"result","subtype":"error","session_id":"s1","is_error":true,"result":"rate limit exceeded retry after 30s"}` + "\n",
			wantKind: model.FailureRateLimit,
		},
		{
			name:     "auth failure",
			result:   `{"type":"result","subtype":"error","session_id":"s1","is_error":true,"error":"unauthorized: invalid api key"}` + "\n",
			wantKind: model.FailureAuth,
		},
		{
			name:     "model unsupported",
			result:   `{"type":"result","subtype":"error","session_id":"s1","is_error":true,"error":"model not found or not supported"}` + "\n",
			wantKind: model.FailureModelUnsupported,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			d := NewExecDecoder(nil)
			if _, err := d.Write([]byte(`{"type":"system","subtype":"init","session_id":"s1"}` + "\n")); err != nil {
				t.Fatalf("init failed: %v", err)
			}
			_, err := d.Write([]byte(tc.result))
			if !errors.Is(err, ErrIncompleteTurn) {
				t.Fatalf("expected ErrIncompleteTurn, got %v", err)
			}
			res, _ := d.Finish()
			if res.Failure.Kind != tc.wantKind {
				t.Fatalf("got FailureKind %q, want %q", res.Failure.Kind, tc.wantKind)
			}
		})
	}
}
