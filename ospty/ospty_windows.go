//go:build windows

// SPDX-License-Identifier: MIT

package ospty

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"syscall"
	"unsafe"
)

const (
	createSuspended                   = 0x00000004
	createUnicodeEnvironment          = 0x00000400
	extendedStartupInfoPresent        = 0x00080000
	procThreadAttributePseudoConsole  = 0x00020016
	jobObjectExtendedLimitInformation = 9
	jobObjectLimitKillOnClose         = 0x00002000
	// Win32 ABI: JOBOBJECT_EXTENDED_LIMIT_INFORMATION is 112 bytes on 32-bit
	// and 144 bytes on 64-bit.
	jobExtendedLimitSize = 112 + 8*(unsafe.Sizeof(uintptr(0))-4)
	stillActive          = 259
)

var (
	kernel32                         = syscall.NewLazyDLL("kernel32.dll")
	procCreatePseudoConsole          = kernel32.NewProc("CreatePseudoConsole")
	procResizePseudoConsole          = kernel32.NewProc("ResizePseudoConsole")
	procClosePseudoConsole           = kernel32.NewProc("ClosePseudoConsole")
	procInitializeProcThreadAttrList = kernel32.NewProc("InitializeProcThreadAttributeList")
	procUpdateProcThreadAttribute    = kernel32.NewProc("UpdateProcThreadAttribute")
	procDeleteProcThreadAttrList     = kernel32.NewProc("DeleteProcThreadAttributeList")
	procCreateProcessW               = kernel32.NewProc("CreateProcessW")
	procCreateJobObjectW             = kernel32.NewProc("CreateJobObjectW")
	procSetInformationJobObject      = kernel32.NewProc("SetInformationJobObject")
	procAssignProcessToJobObject     = kernel32.NewProc("AssignProcessToJobObject")
	procTerminateJobObject           = kernel32.NewProc("TerminateJobObject")
	procResumeThread                 = kernel32.NewProc("ResumeThread")
	procGetExitCodeProcess           = kernel32.NewProc("GetExitCodeProcess")
)

type coord struct {
	X int16
	Y int16
}

type startupInfoEx struct {
	StartupInfo   syscall.StartupInfo
	AttributeList uintptr
}

type windowsSession struct {
	hpc      uintptr
	job      syscall.Handle
	process  syscall.Handle
	pid      int
	inWrite  *os.File
	outRead  *os.File
	mu       sync.Mutex
	closed   bool
	waitOnce sync.Once
	exitCode int
	waitErr  error
}

func startPlatform(_ context.Context, path string, opts Options) (Session, error) {
	cols, rows := opts.normalizedSize()
	var inRead, inWrite, outRead, outWrite syscall.Handle
	if err := syscall.CreatePipe(&inRead, &inWrite, nil, 0); err != nil {
		return nil, err
	}
	if err := syscall.CreatePipe(&outRead, &outWrite, nil, 0); err != nil {
		_ = syscall.CloseHandle(inRead)
		_ = syscall.CloseHandle(inWrite)
		return nil, err
	}
	var hpc uintptr
	size := coord{X: int16(cols), Y: int16(rows)}
	szVal := *(*uintptr)(unsafe.Pointer(&size))
	hr, _, _ := procCreatePseudoConsole.Call(szVal, uintptr(inRead), uintptr(outWrite), 0, uintptr(unsafe.Pointer(&hpc)))
	_ = syscall.CloseHandle(inRead)
	_ = syscall.CloseHandle(outWrite)
	if hr != 0 || hpc == 0 {
		_ = syscall.CloseHandle(inWrite)
		_ = syscall.CloseHandle(outRead)
		return nil, fmt.Errorf("ospty: CreatePseudoConsole failed: 0x%x", uint32(hr))
	}

	var attrSize uintptr
	_, _, _ = procInitializeProcThreadAttrList.Call(0, 1, 0, uintptr(unsafe.Pointer(&attrSize)))
	if attrSize == 0 {
		_, _, _ = procClosePseudoConsole.Call(hpc)
		_ = syscall.CloseHandle(inWrite)
		_ = syscall.CloseHandle(outRead)
		return nil, errors.New("ospty: InitializeProcThreadAttributeList size failed")
	}
	attrBuf := make([]byte, attrSize)
	attrPtr := uintptr(unsafe.Pointer(&attrBuf[0]))
	if ok, _, err := procInitializeProcThreadAttrList.Call(attrPtr, 1, 0, uintptr(unsafe.Pointer(&attrSize))); ok == 0 {
		_, _, _ = procClosePseudoConsole.Call(hpc)
		_ = syscall.CloseHandle(inWrite)
		_ = syscall.CloseHandle(outRead)
		return nil, fmt.Errorf("ospty: InitializeProcThreadAttributeList: %w", err)
	}
	defer procDeleteProcThreadAttrList.Call(attrPtr)

	if ok, _, err := procUpdateProcThreadAttribute.Call(attrPtr, 0, procThreadAttributePseudoConsole, hpc, unsafe.Sizeof(hpc), 0, 0); ok == 0 {
		_, _, _ = procClosePseudoConsole.Call(hpc)
		_ = syscall.CloseHandle(inWrite)
		_ = syscall.CloseHandle(outRead)
		return nil, fmt.Errorf("ospty: UpdateProcThreadAttribute: %w", err)
	}

	job, err := createKillOnCloseJob()
	if err != nil {
		_, _, _ = procClosePseudoConsole.Call(hpc)
		_ = syscall.CloseHandle(inWrite)
		_ = syscall.CloseHandle(outRead)
		return nil, err
	}

	cmdLine, err := syscall.UTF16PtrFromString(buildCommandLine(path, opts.Args))
	if err != nil {
		_ = syscall.CloseHandle(job)
		_, _, _ = procClosePseudoConsole.Call(hpc)
		_ = syscall.CloseHandle(inWrite)
		_ = syscall.CloseHandle(outRead)
		return nil, err
	}
	var dirPtr *uint16
	if opts.Dir != "" {
		dirPtr, _ = syscall.UTF16PtrFromString(opts.Dir)
	}
	var envPtr *uint16
	if len(opts.Env) > 0 {
		block := strings.Join(opts.Env, "\x00") + "\x00\x00"
		u16, uerr := syscall.UTF16FromString(block)
		if uerr == nil && len(u16) > 0 {
			envPtr = &u16[0]
		}
	}

	var si startupInfoEx
	si.StartupInfo.Cb = uint32(unsafe.Sizeof(si))
	si.AttributeList = attrPtr
	var pi syscall.ProcessInformation

	// Start suspended so no child process can spawn before Job Object assignment.
	ok, _, callErr := procCreateProcessW.Call(
		0,
		uintptr(unsafe.Pointer(cmdLine)),
		0, 0, 0,
		extendedStartupInfoPresent|createUnicodeEnvironment|createSuspended,
		uintptr(unsafe.Pointer(envPtr)),
		uintptr(unsafe.Pointer(dirPtr)),
		uintptr(unsafe.Pointer(&si)),
		uintptr(unsafe.Pointer(&pi)),
	)
	if ok == 0 {
		_ = syscall.CloseHandle(job)
		_, _, _ = procClosePseudoConsole.Call(hpc)
		_ = syscall.CloseHandle(inWrite)
		_ = syscall.CloseHandle(outRead)
		return nil, fmt.Errorf("ospty: CreateProcessW: %w", callErr)
	}

	if assigned, _, aerr := procAssignProcessToJobObject.Call(uintptr(job), uintptr(pi.Process)); assigned == 0 {
		_ = syscall.TerminateProcess(pi.Process, 1)
		_ = syscall.CloseHandle(pi.Thread)
		_ = syscall.CloseHandle(pi.Process)
		_ = syscall.CloseHandle(job)
		_, _, _ = procClosePseudoConsole.Call(hpc)
		_ = syscall.CloseHandle(inWrite)
		_ = syscall.CloseHandle(outRead)
		return nil, fmt.Errorf("ospty: AssignProcessToJobObject: %w", aerr)
	}
	if prev, _, rerr := procResumeThread.Call(uintptr(pi.Thread)); uint32(prev) == 0xFFFFFFFF {
		_, _, _ = procTerminateJobObject.Call(uintptr(job), 1)
		_ = syscall.CloseHandle(pi.Thread)
		_ = syscall.CloseHandle(pi.Process)
		_ = syscall.CloseHandle(job)
		_, _, _ = procClosePseudoConsole.Call(hpc)
		_ = syscall.CloseHandle(inWrite)
		_ = syscall.CloseHandle(outRead)
		return nil, fmt.Errorf("ospty: ResumeThread: %w", rerr)
	}
	_ = syscall.CloseHandle(pi.Thread)

	return &windowsSession{
		hpc:     hpc,
		job:     job,
		process: pi.Process,
		pid:     int(pi.ProcessId),
		inWrite: os.NewFile(uintptr(inWrite), "ospty-in"),
		outRead: os.NewFile(uintptr(outRead), "ospty-out"),
	}, nil
}

func createKillOnCloseJob() (syscall.Handle, error) {
	handle, _, err := procCreateJobObjectW.Call(0, 0)
	if handle == 0 {
		return 0, fmt.Errorf("ospty: CreateJobObjectW: %w", err)
	}
	var limits struct {
		perProcessTime int64
		perJobTime     int64
		flags          uint32
		_              [jobExtendedLimitSize - 20]byte
	}
	limits.flags = jobObjectLimitKillOnClose
	if ok, _, setErr := procSetInformationJobObject.Call(
		handle, jobObjectExtendedLimitInformation,
		uintptr(unsafe.Pointer(&limits)), unsafe.Sizeof(limits),
	); ok == 0 {
		_ = syscall.CloseHandle(syscall.Handle(handle))
		return 0, fmt.Errorf("ospty: SetInformationJobObject: %w", setErr)
	}
	return syscall.Handle(handle), nil
}

func buildCommandLine(path string, args []string) string {
	parts := make([]string, 0, len(args)+1)
	parts = append(parts, syscall.EscapeArg(path))
	for _, a := range args {
		parts = append(parts, syscall.EscapeArg(a))
	}
	return strings.Join(parts, " ")
}

func (s *windowsSession) PID() int { return s.pid }

func (s *windowsSession) Read(p []byte) (int, error)  { return s.outRead.Read(p) }
func (s *windowsSession) Write(p []byte) (int, error) { return s.inWrite.Write(p) }

func (s *windowsSession) Resize(cols, rows uint16) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return ErrClosed
	}
	if cols == 0 {
		cols = defaultCols
	}
	if rows == 0 {
		rows = defaultRows
	}
	size := coord{X: int16(cols), Y: int16(rows)}
	szVal := *(*uintptr)(unsafe.Pointer(&size))
	hr, _, _ := procResizePseudoConsole.Call(s.hpc, szVal)
	if hr != 0 {
		return fmt.Errorf("ospty: ResizePseudoConsole failed: 0x%x", uint32(hr))
	}
	return nil
}

func (s *windowsSession) KillTree() error {
	s.mu.Lock()
	job := s.job
	s.mu.Unlock()
	if job == 0 {
		return nil
	}
	if ok, _, err := procTerminateJobObject.Call(uintptr(job), 1); ok == 0 {
		return err
	}
	return nil
}

func (s *windowsSession) Wait() (int, error) {
	s.waitOnce.Do(func() {
		_, err := syscall.WaitForSingleObject(s.process, syscall.INFINITE)
		if err != nil {
			s.waitErr = err
			s.exitCode = -1
			return
		}
		var code uint32
		if ok, _, gerr := procGetExitCodeProcess.Call(uintptr(s.process), uintptr(unsafe.Pointer(&code))); ok == 0 {
			s.waitErr = gerr
			s.exitCode = -1
			return
		}
		if code == stillActive {
			s.exitCode = -1
			return
		}
		s.exitCode = int(code)
	})
	return s.exitCode, s.waitErr
}

func (s *windowsSession) Close() error {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil
	}
	s.closed = true
	job := s.job
	hpc := s.hpc
	proc := s.process
	s.mu.Unlock()

	if job != 0 {
		_, _, _ = procTerminateJobObject.Call(uintptr(job), 1)
		_ = syscall.CloseHandle(job)
	}
	if hpc != 0 {
		_, _, _ = procClosePseudoConsole.Call(hpc)
	}
	_ = s.inWrite.Close()
	_ = s.outRead.Close()
	_, _ = s.Wait()
	if proc != 0 {
		_ = syscall.CloseHandle(proc)
	}
	return nil
}
