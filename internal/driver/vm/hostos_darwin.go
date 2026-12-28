package vm

import (
	"encoding/binary"
	"syscall"
)

// hostSupport is nil: the VM routes run on a macOS host.
func hostSupport(bool) error { return nil }

// hostMemory is the host's physical memory in bytes (sysctl hw.memsize). syscall.Sysctl drops the value's trailing
// zero byte, so the little-endian uint64 is padded back to eight bytes.
func hostMemory() (uint64, error) {
	s, err := syscall.Sysctl("hw.memsize")
	if err != nil {
		return 0, err
	}
	var b [8]byte
	copy(b[:], s)
	return binary.LittleEndian.Uint64(b[:]), nil
}

// hostPressure is the host's memory pressure level.
func hostPressure() (memPressure, error) {
	n, err := syscall.SysctlUint32("kern.memorystatus_vm_pressure_level")
	return memPressure(n), err
}
