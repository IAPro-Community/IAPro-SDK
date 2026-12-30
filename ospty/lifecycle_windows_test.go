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
	"unsafe"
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
	sess, err := Start(context.Background(), filepath.Join(os.Getenv("SystemRoot"), "System32", "cmd.exe"), Options{Args: []string{"/d", "/c", "exit 259"}, Env: []string{}})
	if err != nil {
		t.Fatal(err)
	}
	defer sess.Close()
	drained := make(chan error, 1)
	go func() { _, err := io.Copy(io.Discard, sess); drained <- err }()
	done := make(chan error, 1)
	go func() {
		code, err := sess.Wait()
		if err == nil && code != 259 {
			err = errors.New("exit 259 lost after wait")
		}
		done <- err
	}()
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

func TestConPTYInterrupt(t *testing.T) {
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	defer w.Close()
	var sig Signaler = &windowsSession{hpc: 1, inWrite: w}
	if err := sig.Signal(os.Kill); !errors.Is(err, errors.ErrUnsupported) {
		t.Fatalf("kill: %v", err)
	}
	if err := sig.Signal(os.Interrupt); err != nil {
		t.Fatal(err)
	}
	var b [1]byte
	if _, err := io.ReadFull(r, b[:]); err != nil || b[0] != 3 {
		t.Fatalf("Ctrl+C: %v %v", b, err)
	}
}

func TestConPTYStartupInfoSetsUseStdHandles(t *testing.T) {
	const fakeAttrList = uintptr(0x1234)
	si := newConPTYStartupInfo(fakeAttrList)
	if si.StartupInfo.Cb != uint32(unsafe.Sizeof(si)) {
		t.Fatalf("Cb = %d, want %d", si.StartupInfo.Cb, unsafe.Sizeof(si))
	}
	if si.StartupInfo.Flags != startfUseStdHandles {
		t.Fatalf("Flags = 0x%x, want 0x%x", si.StartupInfo.Flags, startfUseStdHandles)
	}
	if si.StartupInfo.StdInput != 0 || si.StartupInfo.StdOutput != 0 || si.StartupInfo.StdErr != 0 {
		t.Fatalf("expected zeroed standard handles, got in=%v out=%v err=%v", si.StartupInfo.StdInput, si.StartupInfo.StdOutput, si.StartupInfo.StdErr)
	}
	if si.AttributeList != fakeAttrList {
		t.Fatalf("AttributeList = 0x%x, want 0x%x", si.AttributeList, fakeAttrList)
	}
}

func TestExtraFilesRejectedOnWindows(t *testing.T) {
	f, err := os.CreateTemp(t.TempDir(), "extra-*")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	_, err = Start(context.Background(), "cmd.exe", Options{ExtraFiles: []*os.File{f}})
	if !errors.Is(err, errors.ErrUnsupported) {
		t.Fatalf("expected ErrUnsupported for ExtraFiles on Windows, got %v", err)
	}
}
