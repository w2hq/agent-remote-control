package platform

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"strings"
	"sync"

	"github.com/ebitengine/purego"
	"golang.org/x/sys/unix"
)

func ProcessStart(pid int) string {
	if pid <= 0 {
		return ""
	}
	info, err := unix.SysctlKinfoProc("kern.proc.pid", pid)
	if err != nil || info == nil || info.Proc.P_pid != int32(pid) || info.Proc.P_stat == 5 {
		return ""
	}
	start := info.Proc.P_starttime
	return fmt.Sprintf("%d.%d", start.Sec, start.Usec)
}

var darwinProcArgs = sync.OnceValues(func() (func(int) ([]byte, error), error) {
	lib, err := purego.Dlopen("/usr/lib/libSystem.B.dylib", purego.RTLD_LOCAL|purego.RTLD_LAZY)
	if err != nil {
		return nil, err
	}
	var call func(*int32, uint32, *byte, *uintptr, *byte, uintptr) int32
	purego.RegisterLibFunc(&call, lib, "sysctl")
	const kernProcargs2 = 49
	return func(pid int) ([]byte, error) {
		mib := [...]int32{unix.CTL_KERN, kernProcargs2, int32(pid)}
		var size uintptr
		if call(&mib[0], uint32(len(mib)), nil, &size, nil, 0) != 0 || size < 4 || size > 1<<20 {
			return nil, unix.EINVAL
		}
		data := make([]byte, size)
		if call(&mib[0], uint32(len(mib)), &data[0], &size, nil, 0) != 0 || size < 4 || size > uintptr(len(data)) {
			return nil, unix.EINVAL
		}
		return data[:size], nil
	}, nil
})

func ProcessCommand(pid int) string {
	if pid <= 0 {
		return ""
	}
	read, err := darwinProcArgs()
	if err != nil {
		return ""
	}
	data, err := read(pid)
	if err != nil || len(data) < 4 {
		return ""
	}
	argc := int(binary.NativeEndian.Uint32(data[:4]))
	execBytes, rest, ok := bytes.Cut(data[4:], []byte{0})
	if !ok {
		return ""
	}
	execPath := strings.TrimSpace(string(execBytes))
	if argc <= 0 {
		return execPath
	}
	rest = bytes.TrimLeft(rest, "\x00")
	parts := make([]string, 0, min(argc, 32)+1)
	if execPath != "" {
		parts = append(parts, execPath)
	}
	for i := 0; i < argc && i < 32 && len(rest) > 0; i++ {
		argBytes, next, found := bytes.Cut(rest, []byte{0})
		arg := strings.TrimSpace(string(argBytes))
		if arg != "" && (i > 0 || execPath == "") {
			parts = append(parts, arg)
		}
		if !found {
			break
		}
		rest = next
	}
	return strings.Join(parts, " ")
}
