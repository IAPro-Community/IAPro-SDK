// SPDX-License-Identifier: MIT
package ospty

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"syscall"
	"testing"
	"time"
)

func TestEnvironmentBlock(t *testing.T) {
	for _, tt := range []struct {
		env  []string
		want []uint16
	}{
		{nil, []uint16{0, 0}}, {[]string{}, []uint16{0, 0}},
		{[]string{"A=1", "B=2"}, []uint16{'A', '=', '1', 0, 'B', '=', '2', 0, 0}},
	} {
		got, err := environmentBlock(tt.env)
		if err != nil || !reflect.DeepEqual(got, tt.want) {
			t.Fatalf("block=%v err=%v", got, err)
		}
	}
	if _, err := environmentBlock([]string{"A=a\x00B=b"}); err == nil {
		t.Fatal("embedded NUL accepted")
	}
	if !errors.Is(pipeError(syscall.ERROR_BROKEN_PIPE), os.ErrClosed) {
		t.Fatal("broken pipe was not translated")
	}
}
func TestNaturalExitReleasesConPTY(t *testing.T) {
	sess, err := Start(context.Background(), filepath.Join(os.Getenv("SystemRoot"), "System32", "cmd.exe"), Options{Args: []string{"/d", "/c", "exit 0"}, Env: []string{}})
	if err != nil {
		t.Fatal(err)
	}
	defer sess.Close()
	drained := make(chan error, 1)
	go func() { _, err := io.Copy(io.Discard, sess); drained <- err }()
	done := make(chan error, 1)
	go func() { _, err := sess.Wait(); done <- err }()
	for _, ch := range []chan error{done, drained} {
		select {
		case err := <-ch:
			if err != nil && !errors.Is(err, os.ErrClosed) {
				t.Fatal(err)
			}
		case <-time.After(12 * time.Second):
			t.Fatal("ConPTY did not finish")
		}
	}
	if !errors.Is(sess.Resize(90, 24), ErrClosed) {
		t.Fatal("resize after natural exit")
	}
}
