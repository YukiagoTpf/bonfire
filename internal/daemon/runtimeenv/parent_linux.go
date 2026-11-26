//go:build linux

package runtimeenv

import (
	"os"
	"strconv"
	"strings"
)

// parentPID reads the parent of pid from /proc/<pid>/stat (proc(5),
// field 4), or 0 if it cannot be read. The command name in field 2 may
// hold spaces and parentheses, so fields are counted from its last ')'.
func parentPID(pid int) int {
	if pid <= 0 {
		return 0
	}
	b, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
	if err != nil {
		return 0
	}
	return parseStatParent(string(b))
}

func parseStatParent(stat string) int {
	end := strings.LastIndexByte(stat, ')')
	if end < 0 {
		return 0
	}
	fields := strings.Fields(stat[end+1:])
	if len(fields) < 2 {
		return 0
	}
	ppid, err := strconv.Atoi(fields[1])
	if err != nil {
		return 0
	}
	return ppid
}
