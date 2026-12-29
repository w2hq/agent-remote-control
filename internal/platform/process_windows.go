package platform

import (
	"strconv"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

func ProcessStart(pid int) string {
	created, ok := processCreation(pid)
	if !ok {
		return ""
	}
	return strconv.FormatUint(filetimeTicks(created), 10)
}

func ProcessStartTime(pid int) (time.Time, bool) {
	created, ok := processCreation(pid)
	if !ok {
		return time.Time{}, false
	}
	return time.Unix(0, created.Nanoseconds()), true
}

func ProcessInfo(pid int) (string, time.Time, string, bool) {
	if pid <= 0 {
		return "", time.Time{}, "", false
	}
	handle, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION|windows.SYNCHRONIZE, false, uint32(pid))
	if err != nil {
		return "", time.Time{}, "", false
	}
	defer windows.CloseHandle(handle)
	created, ok := liveProcessCreation(handle)
	if !ok {
		return "", time.Time{}, "", false
	}
	buf := make([]uint16, 4096)
	size := uint32(len(buf))
	exe := ""
	if err := windows.QueryFullProcessImageName(handle, 0, &buf[0], &size); err == nil && size > 0 {
		exe = windows.UTF16ToString(buf[:size])
	}
	return strconv.FormatUint(filetimeTicks(created), 10), time.Unix(0, created.Nanoseconds()), exe, true
}

func ProcessExecutable(pid int) string {
	_, _, exe, ok := ProcessInfo(pid)
	if !ok {
		return ""
	}
	return exe
}

func ProcessAncestors(pid, limit int) []int {
	if pid <= 0 || limit <= 0 {
		return nil
	}
	created, ok := processCreation(pid)
	if !ok {
		return nil
	}
	parents := processParents()
	if len(parents) == 0 {
		return nil
	}
	seen := map[uint32]bool{uint32(pid): true}
	cur := uint32(pid)
	curStart := filetimeTicks(created)
	var ancestors []int
	for len(ancestors) < limit {
		parent := parents[cur]
		if parent == 0 || seen[parent] || parent > 1<<31-1 {
			break
		}
		seen[parent] = true
		parentCreated, ok := processCreation(int(parent))
		if !ok {
			break
		}
		parentStart := filetimeTicks(parentCreated)
		if parentStart > curStart {
			break
		}
		ancestors = append(ancestors, int(parent))
		cur, curStart = parent, parentStart
	}
	return ancestors
}

func processCreation(pid int) (windows.Filetime, bool) {
	if pid <= 0 {
		return windows.Filetime{}, false
	}
	handle, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION|windows.SYNCHRONIZE, false, uint32(pid))
	if err != nil {
		return windows.Filetime{}, false
	}
	defer windows.CloseHandle(handle)
	return liveProcessCreation(handle)
}

func liveProcessCreation(handle windows.Handle) (windows.Filetime, bool) {
	var created, exited, kernel, user windows.Filetime
	if err := windows.GetProcessTimes(handle, &created, &exited, &kernel, &user); err != nil {
		return windows.Filetime{}, false
	}
	// Why: Windows GetProcessTimes still reports a creation time for an exited process while any handle pins it; confirm liveness with WaitForSingleObject.
	if status, err := windows.WaitForSingleObject(handle, 0); err != nil || status != uint32(windows.WAIT_TIMEOUT) {
		return windows.Filetime{}, false
	}
	if filetimeTicks(created) == 0 {
		return windows.Filetime{}, false
	}
	return created, true
}

func liveProcessStart(handle windows.Handle) uint64 {
	created, ok := liveProcessCreation(handle)
	if !ok {
		return 0
	}
	return filetimeTicks(created)
}

func processParents() map[uint32]uint32 {
	snapshot, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return nil
	}
	defer windows.CloseHandle(snapshot)
	entry := windows.ProcessEntry32{}
	entry.Size = uint32(unsafe.Sizeof(entry))
	parents := make(map[uint32]uint32)
	for err := windows.Process32First(snapshot, &entry); err == nil; err = windows.Process32Next(snapshot, &entry) {
		parents[entry.ProcessID] = entry.ParentProcessID
	}
	return parents
}

func filetimeTicks(value windows.Filetime) uint64 {
	return uint64(value.HighDateTime)<<32 | uint64(value.LowDateTime)
}
