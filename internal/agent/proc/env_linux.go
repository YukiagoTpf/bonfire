package proc

import (
	"os"
	"strconv"
)

func environ(pid int) ([]string, error) {
	b, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/environ")
	if err != nil {
		return nil, err
	}
	return splitNUL(b), nil
}
