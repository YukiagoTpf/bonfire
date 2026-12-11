package herdr

import (
	"crypto/sha256"
	"encoding/hex"
	"net"
	"strconv"
)

func serverIdentity(conn net.Conn) string {
	pid, start := serverProcess(conn)
	if pid <= 1 || start == "" {
		return ""
	}
	hash := sha256.Sum256([]byte(strconv.Itoa(pid) + ":" + start))
	return hex.EncodeToString(hash[:16])
}
