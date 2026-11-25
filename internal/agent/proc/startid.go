package proc

import (
	"strconv"
	"strings"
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
