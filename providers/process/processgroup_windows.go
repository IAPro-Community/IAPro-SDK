//go:build windows

package process

import (
	"errors"
	"fmt"
	"os/exec"
	"sync"
	"syscall"
	"unsafe"
)

// Windows API values and entry points used here. syscall exposes part of the
// API; the remaining calls are declared through NewLazyDLL so this package
// keeps its zero third-party dependency rule.
const (
	createSuspended                   = 0x00000004
	processSetQuota                   = 0x0100
	threadSuspendResume               = 0x0002
	jobObjectExtendedLimitInformation = 9
	jobObjectLimitKillOnClose         = 0x00002000
	// Win32 ABI: JOBOBJECT_EXTENDED_LIMIT_INFORMATION is112bytes on32bit
	// and144 on64bit. Its header is two LARGE_INTEGERs followed by a DWORD.
	jobExtendedLimitSize = 112 + 8*(unsafe.Sizeof(uintptr(0))-4)
)

var (
	kernel32                     = syscall.NewLazyDLL("kernel32.dll")
	procCreateJobObject          = kernel32.NewProc("CreateJobObjectW")
	procSetInformationJobObject  = kernel32.NewProc("SetInformationJobObject")
	procAssignProcessToJobObject = kernel32.NewProc("AssignProcessToJobObject")
	procTerminateJobObject       = kernel32.NewProc("TerminateJobObject")
	procThread32First            = kernel32.NewProc("Thread32First")
	procThread32Next             = kernel32.NewProc("Thread32Next")
	procOpenThread               = kernel32.NewProc("OpenThread")
	procResumeThread             = kernel32.NewProc("ResumeThread")
)

// Isolate the OS allocation boundary so failure tests can prove that a
// requested job never degrades into an uncontained, runnable subprocess.
var createProcessJob = func() (syscall.Handle, error) {
	handle, _, err := procCreateJobObject.Call(0, 0)
	if handle == 0 {
		return 0, err
	}
	// The handle is not inheritable. Closing the last owner handle must kill
	// every member even when the owner is terminated before Go cleanup runs.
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
		return 0, fmt.Errorf("process: configure job ownership: %w", setErr)
	}
	return syscall.Handle(handle), nil
}

// threadEntry32 mirrors THREADENTRY32 from the Windows API.
type threadEntry32 struct {
	Size           uint32
	Usage          uint32
	ThreadID       uint32
	OwnerProcessID uint32
	BasePri        int32
	DeltaPri       int32
	Flags          uint32
}

// windowsJobs maps an in-flight command to the job object that owns it. A
// process assigned to a job passes the job to every child it creates, so one
// TerminateJobObject call kills the whole tree.
var windowsJobs sync.Map // map[*exec.Cmd]syscall.Handle

// configureProcessGroup creates the job object and starts the CLI suspended,
// so it cannot create a child before armProcessGroup assigns it to the job.
//
// The assignment itself must run after Cmd.Start, in the goroutine that
// started the command: os/exec publishes cmd.Process inside Start, and a
// goroutine that waited for that field would read it concurrently with the
// write, which the race detector reports. The SDK owns Start, so it can arm
// the job right after it instead of polling.
func configureProcessGroup(cmd *exec.Cmd) error {
	handle, err := createProcessJob()
	if err != nil || handle == 0 {
		return fmt.Errorf("process: create requested job object: %w", err)
	}
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	cmd.SysProcAttr.CreationFlags |= createSuspended
	windowsJobs.Store(cmd, handle)
	cmd.Cancel = func() error {
		killProcessGroup(cmd)
		return nil
	}
	return nil
}

// armProcessGroup assigns the started CLI to its job object and resumes it.
// It runs in the same goroutine that called Cmd.Start, so cmd.Process is
// already published and no other goroutine reads it.
//
// Failure is fail-closed: the suspended command is killed and the error is
// returned, so a caller never leaves an unattached suspended process behind.
func armProcessGroup(cmd *exec.Cmd) error {
	value, ok := windowsJobs.Load(cmd)
	if !ok {
		return nil
	}
	if cmd.Process == nil {
		return errors.New("process: command was not started")
	}
	job := value.(syscall.Handle)
	pid := uint32(cmd.Process.Pid)
	fail := func(err error) error {
		_ = cmd.Process.Kill()
		return err
	}
	proc, err := syscall.OpenProcess(
		processSetQuota|syscall.PROCESS_TERMINATE|syscall.SYNCHRONIZE, false, pid)
	if err != nil {
		return fail(fmt.Errorf("process: open CLI for the job object: %w", err))
	}
	defer syscall.CloseHandle(proc)
	if assigned, _, callErr := procAssignProcessToJobObject.Call(uintptr(job), uintptr(proc)); assigned == 0 {
		return fail(fmt.Errorf("process: assign CLI to the job object: %w", callErr))
	}
	if err := resumeProcess(pid); err != nil {
		return fail(err)
	}
	return nil
}

// releaseProcessGroup closes the job object of a finished command. It runs
// after Cmd.Wait, which already waited for the cancellation callback, so the
// handle is not in use anymore.
func releaseProcessGroup(cmd *exec.Cmd) {
	value, ok := windowsJobs.LoadAndDelete(cmd)
	if !ok {
		return
	}
	_ = syscall.CloseHandle(value.(syscall.Handle))
}

// killProcessGroup terminates the job, which kills the CLI and every process
// it spawned, and also kills the direct child. It runs from cmd.Cancel: the
// goroutine that calls the callback is created inside Cmd.Start, after the
// process is published, so reading cmd.Process here is ordered.
func killProcessGroup(cmd *exec.Cmd) {
	if cmd == nil {
		return
	}
	if value, ok := windowsJobs.Load(cmd); ok {
		_, _, _ = procTerminateJobObject.Call(uintptr(value.(syscall.Handle)), 1)
	}
	if cmd.Process != nil {
		_ = cmd.Process.Kill()
	}
}

// resumeProcess resumes every thread of a process created with
// CREATE_SUSPENDED. A freshly created process has only its primary thread.
func resumeProcess(pid uint32) error {
	snapshot, err := syscall.CreateToolhelp32Snapshot(syscall.TH32CS_SNAPTHREAD, 0)
	if err != nil {
		return fmt.Errorf("process: list CLI threads: %w", err)
	}
	defer syscall.CloseHandle(snapshot)
	var entry threadEntry32
	entry.Size = uint32(unsafe.Sizeof(entry))
	resumed := 0
	ok, _, _ := procThread32First.Call(uintptr(snapshot), uintptr(unsafe.Pointer(&entry)))
	for ok != 0 {
		if entry.OwnerProcessID == pid {
			thread, _, _ := procOpenThread.Call(threadSuspendResume, 0, uintptr(entry.ThreadID))
			if thread != 0 {
				// ResumeThread returns the previous suspend count, or
				// (DWORD)-1 on failure; the API is 32-bit, so only the low
				// word is meaningful.
				if count, _, _ := procResumeThread.Call(thread); uint32(count) != 0xFFFFFFFF {
					resumed++
				}
				_ = syscall.CloseHandle(syscall.Handle(thread))
			}
		}
		ok, _, _ = procThread32Next.Call(uintptr(snapshot), uintptr(unsafe.Pointer(&entry)))
	}
	if resumed == 0 {
		return errors.New("process: no CLI thread was resumed")
	}
	return nil
}
