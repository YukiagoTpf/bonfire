package proc

import (
	"bytes"
	"encoding/binary"
	"strings"
)

// Getenv reads a variable from another process's environment, as it was
// when the process started (macOS and Linux, a process of the same user).
// ok is false when it is not set or cannot be read.
func Getenv(pid int, name string) (value string, ok bool) {
	if pid <= 0 {
		return "", false
	}
	env, err := environ(pid)
	if err != nil {
		return "", false
	}
	return lookup(env, name)
}

func lookup(env []string, name string) (string, bool) {
	for _, kv := range env {
		if k, v, ok := strings.Cut(kv, "="); ok && k == name {
			return v, true
		}
	}
	return "", false
}

// splitNUL reads Linux's /proc/<pid>/environ: NUL-terminated strings.
func splitNUL(b []byte) []string {
	var out []string
	for _, s := range bytes.Split(b, []byte{0}) {
		if len(s) > 0 {
			out = append(out, string(s))
		}
	}
	return out
}

// parseProcArgs2 reads the environment out of macOS's kern.procargs2: argc,
// the executable's path and its padding, argc arguments, then the
// environment up to an empty string.
func parseProcArgs2(b []byte) []string {
	if len(b) < 4 {
		return nil
	}
	argc := int(binary.LittleEndian.Uint32(b))
	rest := b[4:]
	i := bytes.IndexByte(rest, 0)
	if i < 0 {
		return nil
	}
	rest = bytes.TrimLeft(rest[i:], "\x00")
	for range argc {
		i := bytes.IndexByte(rest, 0)
		if i < 0 {
			return nil
		}
		rest = rest[i+1:]
	}
	var env []string
	for {
		i := bytes.IndexByte(rest, 0)
		if i <= 0 {
			return env
		}
		env = append(env, string(rest[:i]))
		rest = rest[i+1:]
	}
}
