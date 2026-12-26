//go:build linux

package people

import "syscall"

// LowPriority gives the thread that calls it the lowest priority (nice 19), so the NAS's own work comes first. On Linux a
// priority belongs to a thread, so it has to be called on the thread of the worker, after runtime.LockOSThread.
func LowPriority() {
	_ = syscall.Setpriority(syscall.PRIO_PROCESS, syscall.Gettid(), 19)
}
