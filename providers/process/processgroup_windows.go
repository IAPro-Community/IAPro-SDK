//go:build windows

package process

import (
	"os/exec"
	"sync"
	"syscall"
	"time"
	"unsafe"
)

// Windows API values used here. syscall exposes some of them; the ones it does
// not are declared locally so this package keeps its zero third-party
// dependency rule.
const (
	createSuspended     = 0x00000004
	processSetQuota     = 0x0100
	threadSuspendResume = 0x0002
	infinite            = 0xFFFFFFFF
)

var (
	kernel32                     = syscall.NewLazyDLL("kernel32.dll")
	procCreateJobObject          = kernel32.NewProc("CreateJobObjectW")
	procAssignProcessToJobObject = kernel32.NewProc("AssignProcessToJobObject")
	procTerminateJobObject       = kernel32.NewProc("TerminateJobObject")
	procThread32First            = kernel32.NewProc("Thread32First")
	procThread32Next             = kernel32.NewProc("Thread32Next")
	procOpenThread               = kernel32.NewProc("OpenThread")
	procResumeThread             = kernel32.NewProc("ResumeThread")
)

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

// windowsJobs maps an in-flight CLI process to the job object that owns it. A
// process assigned to a job passes the job to every child it creates, so one
// TerminateJobObject call kills the whole tree.
var windowsJobs sync.Map // map[*exec.Cmd]*processJob

type processJob struct {
	job      syscall.Handle
	assigned chan struct{}
	started  chan uint32
	once     sync.Once

	mu       sync.Mutex
	canceled bool
	closed   bool
}

// configureProcessGroup starts the CLI suspended and assigns it to a job
// object. Starting suspended removes the race between CreateProcess and the
// assignment: the CLI cannot spawn a child before it belongs to the job. A
// watcher resumes the process after the assignment succeeds.
func configureProcessGroup(cmd *exec.Cmd) {
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	cmd.SysProcAttr.CreationFlags |= createSuspended
	job, err := newJobObject()
	if err != nil {
		// Keep the run possible: cancellation then kills only the direct child.
		return
	}
	pj := &processJob{job: job, assigned: make(chan struct{}), started: make(chan uint32, 1)}
	windowsJobs.Store(cmd, pj)
	cmd.Cancel = func() error {
		pj.terminate()
		if cmd.Process != nil {
			_ = cmd.Process.Kill()
		}
		return nil
	}
	go pj.watch(cmd)
}

func newJobObject() (syscall.Handle, error) {
	handle, _, err := procCreateJobObject.Call(0, 0)
	if handle == 0 {
		return 0, err
	}
	return syscall.Handle(handle), nil
}

// watch assigns the started process to the job and then resumes it. A failed
// assignment kills the suspended process instead of leaving it hanging.
func (j *processJob) watch(cmd *exec.Cmd) {
	defer windowsJobs.Delete(cmd)
	// Cmd.Start publishes the process; a failed launch never does.
	deadline := time.Now().Add(30 * time.Second)
	for cmd.Process == nil && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	if cmd.Process == nil {
		j.close()
		return
	}
	pid := uint32(cmd.Process.Pid)
	// The pid is published for callers that need to observe descendants
	// before cancellation (tests); it is buffered and never blocks.
	j.started <- pid
	proc, err := syscall.OpenProcess(processSetQuota|syscall.PROCESS_TERMINATE|syscall.SYNCHRONIZE, false, pid)
	if err != nil {
		_ = cmd.Process.Kill()
		j.close()
		return
	}
	defer syscall.CloseHandle(proc)

	if !j.isCanceled() {
		if assigned, _, _ := procAssignProcessToJobObject.Call(uintptr(j.job), uintptr(proc)); assigned == 0 {
			_ = cmd.Process.Kill()
			j.close()
			return
		}
	}
	if j.isCanceled() {
		j.terminate()
		_ = cmd.Process.Kill()
		j.close()
		return
	}
	resumeProcess(pid)
	j.settle()
	_, _ = syscall.WaitForSingleObject(proc, infinite)
	j.close()
}

func (j *processJob) isCanceled() bool {
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.canceled
}

// terminate marks the job canceled and kills every process assigned to it. It
// is safe before the assignment: the watcher terminates the job again once the
// process belongs to it.
func (j *processJob) terminate() {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.closed {
		return
	}
	j.canceled = true
	if j.job != 0 {
		_, _, _ = procTerminateJobObject.Call(uintptr(j.job), 1)
	}
}

func (j *processJob) settle() { j.once.Do(func() { close(j.assigned) }) }

// waitStarted waits for the watcher to publish the process id. It exists for
// the package's own tests: callers outside the package never need it.
func waitStarted(cmd *exec.Cmd, timeout time.Duration) (uint32, bool) {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if value, ok := windowsJobs.Load(cmd); ok {
			select {
			case pid := <-value.(*processJob).started:
				return pid, true
			case <-time.After(10 * time.Millisecond):
			}
		}
		time.Sleep(time.Millisecond)
	}
	return 0, false
}

func (j *processJob) close() {
	j.mu.Lock()
	if j.closed {
		j.mu.Unlock()
		return
	}
	j.closed = true
	job := j.job
	j.job = 0
	j.mu.Unlock()
	if job != 0 {
		_ = syscall.CloseHandle(job)
	}
	j.settle()
}

// resumeProcess resumes every thread of a process created with
// CREATE_SUSPENDED. A freshly created process has only its primary thread.
func resumeProcess(pid uint32) {
	snapshot, err := syscall.CreateToolhelp32Snapshot(syscall.TH32CS_SNAPTHREAD, 0)
	if err != nil {
		return
	}
	defer syscall.CloseHandle(snapshot)
	var entry threadEntry32
	entry.Size = uint32(unsafe.Sizeof(entry))
	ok, _, _ := procThread32First.Call(uintptr(snapshot), uintptr(unsafe.Pointer(&entry)))
	for ok != 0 {
		if entry.OwnerProcessID == pid {
			thread, _, _ := procOpenThread.Call(threadSuspendResume, 0, uintptr(entry.ThreadID))
			if thread != 0 {
				_, _, _ = procResumeThread.Call(thread)
				_ = syscall.CloseHandle(syscall.Handle(thread))
			}
		}
		ok, _, _ = procThread32Next.Call(uintptr(snapshot), uintptr(unsafe.Pointer(&entry)))
	}
}
