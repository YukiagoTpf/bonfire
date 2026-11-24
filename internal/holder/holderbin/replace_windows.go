//go:build windows

package holderbin

import (
	"errors"
	"os"
	"strconv"
	"time"
)

func replace(source, destination string) error {
	old := destination + ".old-" + strconv.FormatInt(time.Now().UnixNano(), 36)
	if err := os.Rename(destination, old); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err := os.Rename(source, destination); err != nil {
		_ = os.Rename(old, destination)
		return err
	}
	return nil
}
