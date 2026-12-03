package opencode

import (
	"errors"
	"strings"
	"testing"

	"github.com/IAPro-Community/IAPro-SDK/providers"
)

const textEvent = `{"type":"text","sessionID":"ses_fixture","part":{"id":"text1","type":"text","sessionID":"ses_fixture","text":"hello"}}`
const stopEvent = `{"type":"step_finish","sessionID":"ses_fixture","part":{"id":"finish1","type":"step-finish","sessionID":"ses_fixture","reason":"stop","tokens":{"input":42,"output":9}}}`

func TestExecDecoderRootStream(t *testing.T) {
	var out string
	d := NewExecDecoder(func(e providers.Event) error {
		out += e.Text
		return nil
	})
	input := textEvent + "\n" + textEvent + "\n" + stopEvent
	for _, ch := range []byte(input) {
		if _, err := d.Write([]byte{ch}); err != nil {
			t.Fatal(err)
		}
	}
	result, err := d.Finish()
	if err != nil || out != "hello" || result.SessionID != "ses_fixture" || result.InputTokens != nil || result.OutputTokens != nil {
		t.Fatalf("root stream: %+v %v text=%q", result, err, out)
	}
}

func TestExecDecoderFailsClosed(t *testing.T) {
	for _, tc := range []struct {
		name string
		raw  string
	}{
		{"missing terminal", textEvent},
		{"no text", stopEvent},
		{"nonterminal", textEvent + "\n" + strings.Replace(stopEvent, "\"stop\"", "\"tool-calls\"", 1)},
		{"session mismatch", textEvent + "\n" + strings.ReplaceAll(stopEvent, "ses_fixture", "ses_other")},
		{"conflicting replay", textEvent + "\n" + strings.Replace(textEvent, "hello", "other", 1) + "\n" + stopEvent},
		{"new step after stop", textEvent + "\n" + stopEvent + "\n" + `{"type":"step_start","sessionID":"ses_fixture","part":{"id":"start2","type":"step-start","sessionID":"ses_fixture"}}`},
		{"provider error", textEvent + "\n" + `{"type":"error","sessionID":"ses_fixture","error":{"data":{"message":"private"}}}`},
		{"malformed", "not json"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := NewExecDecoder(nil)
			_, _ = d.Write([]byte(tc.raw))
			result, err := d.Finish()
			if err == nil || strings.Contains(err.Error(), "private") || strings.Contains(result.Failure.Message, "private") {
				t.Fatalf("unsafe result: %+v %v", result, err)
			}
		})
	}
}

func TestExecDecoderSinkFailure(t *testing.T) {
	sinkErr := errors.New("sink closed")
	d := NewExecDecoder(func(providers.Event) error { return sinkErr })
	if _, err := d.Write([]byte(textEvent + "\n")); !errors.Is(err, sinkErr) {
		t.Fatal(err)
	}
	if _, err := d.Finish(); !errors.Is(err, sinkErr) {
		t.Fatal(err)
	}
}
