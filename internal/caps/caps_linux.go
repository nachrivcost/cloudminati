// Package caps raises the capabilities of the agent binary.
package caps

import (
	"syscall"
	"unsafe"
)

// capVersion3 is _LINUX_CAPABILITY_VERSION_3 (capget(2)).
const capVersion3 = 0x20080522

type capHeader struct {
	version uint32
	pid     int32
}

type capData struct {
	effective, permitted, inheritable uint32
}

// Raise makes the permitted capabilities effective in every thread. The binary carries
// CAP_DAC_READ_SEARCH as permitted only: with the effective bit, exec would fail where the
// container does not grant it, and the agent could not run in restricted mode.
func Raise() error {
	hdr := capHeader{version: capVersion3}
	var data [2]capData
	if _, _, e := syscall.RawSyscall(syscall.SYS_CAPGET, uintptr(unsafe.Pointer(&hdr)), uintptr(unsafe.Pointer(&data[0])), 0); e != 0 { //nolint:gosec // capget(2) takes pointers
		return e
	}
	if data[0].permitted == data[0].effective && data[1].permitted == data[1].effective {
		return nil
	}
	data[0].effective, data[1].effective = data[0].permitted, data[1].permitted
	hdr.pid = 0
	// Capabilities are per thread; AllThreadsSyscall applies capset to all of them.
	if _, _, e := syscall.AllThreadsSyscall(syscall.SYS_CAPSET, uintptr(unsafe.Pointer(&hdr)), uintptr(unsafe.Pointer(&data[0])), 0); e != 0 { //nolint:gosec // capset(2) takes pointers
		return e
	}
	return nil
}
