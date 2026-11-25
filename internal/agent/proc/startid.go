package proc

import (
	"strconv"
	"strings"
	"time"
)

// parseStatStartTime reads the start time, in clock ticks since boot, from
// a Linux /proc/<pid>/stat line (proc(5), field 22). The command name in
// field 2 may hold spaces and parentheses, so the fields are counted from
// its last ')'.
func parseStatStartTime(stat string) (uint64, bool) {
	end := strings.LastIndexByte(stat, ')')
	if end < 0 {
		return 0, false
	}
	// Field 3 (state) is the first after the name; 22 is the twentieth.
	fields := strings.Fields(stat[end+1:])
	if len(fields) < 20 {
		return 0, false
	}
	ticks, err := strconv.ParseUint(fields[19], 10, 64)
	if err != nil {
		return 0, false
	}
	return ticks, true
}

// startIDPrefix marks a Linux start id: "linux-stat:<boot id>:<ticks>",
// or "linux-stat:<ticks>" from holders before the boot id was recorded.
const startIDPrefix = "linux-stat:"

func formatStartID(boot string, ticks uint64) string {
	if boot == "" {
		return startIDPrefix + strconv.FormatUint(ticks, 10)
	}
	return startIDPrefix + boot + ":" + strconv.FormatUint(ticks, 10)
}

// parseStartID splits a start id into its boot id ("" when it has none)
// and start ticks.
func parseStartID(id string) (boot string, ticks uint64, ok bool) {
	rest, found := strings.CutPrefix(id, startIDPrefix)
	if !found {
		return "", 0, false
	}
	if i := strings.LastIndexByte(rest, ':'); i >= 0 {
		boot, rest = rest[:i], rest[i+1:]
	}
	ticks, err := strconv.ParseUint(rest, 10, 64)
	if err != nil {
		return "", 0, false
	}
	return boot, ticks, true
}

// SameStartID reports whether two start ids name the same process start.
// Ids from before the boot id was recorded compare by their ticks alone;
// ids that both carry a boot id must match on it too. Anything else is
// compared as a whole.
func SameStartID(recorded, current string) bool {
	rb, rt, rok := parseStartID(recorded)
	cb, ct, cok := parseStartID(current)
	if !rok || !cok {
		return recorded == current
	}
	if rt != ct {
		return false
	}
	return rb == "" || cb == "" || rb == cb
}

// userHZ is the unit of the start field in /proc/<pid>/stat: the kernel
// reports it in USER_HZ, which is 100 on every Linux architecture Go runs on.
const userHZ = 100

// parseBootTime reads the boot time, in seconds since the epoch, from the
// "btime" line of Linux's /proc/stat.
func parseBootTime(procStat string) (int64, bool) {
	for line := range strings.Lines(procStat) {
		rest, ok := strings.CutPrefix(line, "btime ")
		if !ok {
			continue
		}
		n, err := strconv.ParseInt(strings.TrimSpace(rest), 10, 64)
		if err != nil || n <= 0 {
			return 0, false
		}
		return n, true
	}
	return 0, false
}

// startTimeFromStat is a process's start time from its /proc/<pid>/stat
// line and /proc/stat: boot time plus the start field in hz ticks.
func startTimeFromStat(stat, procStat string, hz uint64) (time.Time, bool) {
	ticks, ok := parseStatStartTime(stat)
	if !ok || hz == 0 {
		return time.Time{}, false
	}
	boot, ok := parseBootTime(procStat)
	if !ok {
		return time.Time{}, false
	}
	sec := ticks / hz
	nsec := (ticks % hz) * uint64(time.Second) / hz
	return time.Unix(boot+int64(sec), int64(nsec)), true
}
