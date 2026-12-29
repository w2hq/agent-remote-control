package platform

import (
	"os"
	"strconv"
	"strings"
	"sync"
	"time"
)

func ProcessStart(pid int) string {
	_, _, ticks, ok := linuxLiveProcStat(pid)
	if !ok {
		return ""
	}
	return strconv.FormatUint(ticks, 10)
}

func ProcessStartTime(pid int) (time.Time, bool) {
	_, _, ticks, ok := linuxLiveProcStat(pid)
	if !ok {
		return time.Time{}, false
	}
	boot, ok := linuxBootTime()
	if !ok {
		return time.Time{}, false
	}
	// Linux USER_HZ is 100 ticks/second on x86_64 and arm64.
	return time.Unix(boot, 0).Add(time.Duration(ticks) * 10 * time.Millisecond), true
}

func ProcessInfo(pid int) (string, time.Time, string, bool) {
	comm, _, ticks, ok := linuxLiveProcStat(pid)
	if !ok {
		return "", time.Time{}, "", false
	}
	start := strconv.FormatUint(ticks, 10)
	var startTime time.Time
	if boot, bootOK := linuxBootTime(); bootOK {
		startTime = time.Unix(boot, 0).Add(time.Duration(ticks) * 10 * time.Millisecond)
	}
	exe := comm
	if link, err := os.Readlink("/proc/" + strconv.Itoa(pid) + "/exe"); err == nil && link != "" {
		exe = strings.TrimSuffix(link, " (deleted)")
	}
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

func ProcessAncestors(pid, limit int) []int {
	if pid <= 0 || limit <= 0 {
		return nil
	}
	seen := map[int]bool{pid: true}
	_, ppid, curTicks, ok := linuxLiveProcStat(pid)
	if !ok {
		return nil
	}
	var ancestors []int
	for len(ancestors) < limit {
		if ppid <= 0 || seen[ppid] {
			break
		}
		seen[ppid] = true
		_, nextPPID, parentTicks, alive := linuxLiveProcStat(ppid)
		if !alive || parentTicks > curTicks {
			break
		}
		ancestors = append(ancestors, ppid)
		ppid, curTicks = nextPPID, parentTicks
	}
	return ancestors
}

func linuxLiveProcStat(pid int) (comm string, ppid int, startTicks uint64, alive bool) {
	if pid <= 0 {
		return "", 0, 0, false
	}
	data, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
	if err != nil {
		return "", 0, 0, false
	}
	raw := string(data)
	open := strings.IndexByte(raw, '(')
	after := strings.LastIndexByte(raw, ')')
	if open < 0 || after <= open {
		return "", 0, 0, false
	}
	fields := strings.Fields(raw[after+1:])
	if len(fields) <= 19 || fields[0] == "Z" {
		return "", 0, 0, false
	}
	parent, err := strconv.Atoi(fields[1])
	if err != nil {
		return "", 0, 0, false
	}
	ticks, err := strconv.ParseUint(fields[19], 10, 64)
	if err != nil {
		return "", 0, 0, false
	}
	return raw[open+1 : after], parent, ticks, true
}

var linuxBootTime = sync.OnceValues(func() (int64, bool) {
	data, err := os.ReadFile("/proc/stat")
	if err != nil {
		return 0, false
	}
	for line := range strings.SplitSeq(string(data), "\n") {
		if value, ok := strings.CutPrefix(line, "btime "); ok {
			seconds, err := strconv.ParseInt(strings.TrimSpace(value), 10, 64)
			if err == nil && seconds > 0 {
				return seconds, true
			}
		}
	}
	return 0, false
})
