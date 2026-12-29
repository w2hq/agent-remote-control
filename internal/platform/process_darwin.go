package platform

import (
	"fmt"
	"sync"
	"time"

	"github.com/ebitengine/purego"
	"golang.org/x/sys/unix"
)

func ProcessStart(pid int) string {
	info := darwinLiveProc(pid)
	if info == nil {
		return ""
	}
	start := info.Proc.P_starttime
	return fmt.Sprintf("%d.%d", start.Sec, start.Usec)
}

func ProcessStartTime(pid int) (time.Time, bool) {
	info := darwinLiveProc(pid)
	if info == nil {
		return time.Time{}, false
	}
	start := info.Proc.P_starttime
	return time.Unix(start.Sec, int64(start.Usec)*1000), true
}

func ProcessInfo(pid int) (string, time.Time, string, bool) {
	info := darwinLiveProc(pid)
	if info == nil {
		return "", time.Time{}, "", false
	}
	startVal := info.Proc.P_starttime
	start := fmt.Sprintf("%d.%d", startVal.Sec, startVal.Usec)
	startTime := time.Unix(startVal.Sec, int64(startVal.Usec)*1000)
	exe := darwinProcExecutable(pid, info)
	if ProcessStart(pid) != start {
		return "", time.Time{}, "", false
	}
	return start, startTime, exe, true
}

func ProcessExecutable(pid int) string {
	_, _, exe, ok := ProcessInfo(pid)
	if !ok {
		return ""
	}
	return exe
}

func darwinProcExecutable(pid int, info *unix.KinfoProc) string {
	if fn, err := procPIDPathFn(); err == nil {
		buf := make([]byte, 4096)
		if n := fn(int32(pid), &buf[0], uint32(len(buf))); n > 0 && int(n) <= len(buf) {
			return string(buf[:n])
		}
	}
	var comm []byte
	for _, b := range info.Proc.P_comm {
		if b == 0 {
			break
		}
		comm = append(comm, byte(b))
	}
	return string(comm)
}

func ProcessAncestors(pid, limit int) []int {
	if pid <= 0 || limit <= 0 {
		return nil
	}
	seen := map[int]bool{pid: true}
	cur := darwinLiveProc(pid)
	if cur == nil {
		return nil
	}
	curTime := time.Unix(cur.Proc.P_starttime.Sec, int64(cur.Proc.P_starttime.Usec)*1000)
	var ancestors []int
	for len(ancestors) < limit {
		parent := int(cur.Eproc.Ppid)
		if parent <= 0 || seen[parent] {
			break
		}
		seen[parent] = true
		info := darwinLiveProc(parent)
		if info == nil {
			break
		}
		parentTime := time.Unix(info.Proc.P_starttime.Sec, int64(info.Proc.P_starttime.Usec)*1000)
		if parentTime.After(curTime) {
			break
		}
		ancestors = append(ancestors, parent)
		cur, curTime = info, parentTime
	}
	return ancestors
}

func darwinLiveProc(pid int) *unix.KinfoProc {
	if pid <= 0 {
		return nil
	}
	info, err := unix.SysctlKinfoProc("kern.proc.pid", pid)
	if err != nil || info == nil || info.Proc.P_pid != int32(pid) || info.Proc.P_stat == 5 {
		return nil
	}
	return info
}

var procPIDPathFn = sync.OnceValues(func() (func(int32, *byte, uint32) int32, error) {
	library, err := purego.Dlopen("/usr/lib/libSystem.B.dylib", purego.RTLD_LAZY|purego.RTLD_LOCAL)
	if err != nil {
		return nil, err
	}
	symbol, err := purego.Dlsym(library, "proc_pidpath")
	if err != nil {
		return nil, err
	}
	var fn func(int32, *byte, uint32) int32
	purego.RegisterFunc(&fn, symbol)
	return fn, nil
})
