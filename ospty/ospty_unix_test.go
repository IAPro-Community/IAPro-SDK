//go:build !windows

// SPDX-License-Identifier: MIT

package ospty

import (
	"context"
	"io"
	"strings"
	"testing"
)

func TestUnixPTYEchoResizeAndClose(t *testing.T) {
	sess, err := Start(context.Background(), "/bin/sh", Options{
		Args: []string{"-c", "echo hello-ospty"},
		Cols: 100,
		Rows: 30,
	})
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	defer sess.Close()
	if sess.PID() <= 0 {
		t.Fatalf("expected positive PID, got %d", sess.PID())
	}
	_ = sess.Resize(120, 40)
	buf := make([]byte, 4096)
	var out strings.Builder
	for {
		n, rerr := sess.Read(buf)
		if n > 0 {
			out.Write(buf[:n])
		}
		if rerr == io.EOF || rerr != nil {
			break
		}
	}
	code, err := sess.Wait()
	if err != nil || code != 0 {
		t.Fatalf("Wait got (%d, %v), out=%q", code, err, out.String())
	}
	if !strings.Contains(out.String(), "hello-ospty") {
		t.Fatalf("expected hello-ospty in output, got %q", out.String())
	}
}
