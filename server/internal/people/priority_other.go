//go:build !linux

package people

// LowPriority does nothing off Linux (the package runs on a Synology NAS; this is only for developing elsewhere).
func LowPriority() {}
