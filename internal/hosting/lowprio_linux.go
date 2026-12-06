package hosting

import (
	"runtime"
	"syscall"
)

// lowPriority runs fn on an operating system thread of its own at the
// lowest CPU priority (nice 19) and in the idle disk class, which is what
// "nice -n 19 ionice -c 3" gives a program. Linux applies both to a thread
// (by its id); the thread is never unlocked, so Go ends it when fn returns
// and the rest of the panel keeps its priority.
func lowPriority(fn func()) {
	done := make(chan struct{})
	go func() {
		defer close(done)
		runtime.LockOSThread()
		tid := syscall.Gettid()
		syscall.Setpriority(syscall.PRIO_PROCESS, tid, 19)
		// ioprio_set(IOPRIO_WHO_PROCESS, tid, IOPRIO_CLASS_IDLE << 13)
		syscall.Syscall(syscall.SYS_IOPRIO_SET, 1, uintptr(tid), 3<<13)
		fn()
	}()
	<-done
}
