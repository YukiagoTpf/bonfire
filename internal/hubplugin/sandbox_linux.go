//go:build linux

package hubplugin

import (
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"unsafe"

	"golang.org/x/sys/unix"
)

const sandboxArgs = 3
const readPath = unix.LANDLOCK_ACCESS_FS_READ_DIR | unix.LANDLOCK_ACCESS_FS_READ_FILE | unix.LANDLOCK_ACCESS_FS_EXECUTE
const workPath = unix.LANDLOCK_ACCESS_FS_READ_DIR | unix.LANDLOCK_ACCESS_FS_READ_FILE |
	unix.LANDLOCK_ACCESS_FS_WRITE_FILE | unix.LANDLOCK_ACCESS_FS_TRUNCATE |
	unix.LANDLOCK_ACCESS_FS_REMOVE_DIR | unix.LANDLOCK_ACCESS_FS_REMOVE_FILE |
	unix.LANDLOCK_ACCESS_FS_MAKE_DIR | unix.LANDLOCK_ACCESS_FS_MAKE_REG |
	unix.LANDLOCK_ACCESS_FS_MAKE_SYM | unix.LANDLOCK_ACCESS_FS_REFER

const handledFiles = readPath | workPath | unix.LANDLOCK_ACCESS_FS_MAKE_BLOCK |
	unix.LANDLOCK_ACCESS_FS_MAKE_CHAR | unix.LANDLOCK_ACCESS_FS_MAKE_FIFO | unix.LANDLOCK_ACCESS_FS_MAKE_SOCK

var systemPaths = []string{"/usr/bin", "/usr/lib", "/usr/lib64", "/bin", "/lib", "/lib64"}

func prepareSandbox(home, installed, work, executable string) ([]string, error) {
	var err error
	home, err = filepath.EvalSymlinks(home)
	if err != nil {
		return nil, err
	}
	paths := []string{installed, work, executable}
	for i, name := range paths {
		paths[i], err = filepath.EvalSymlinks(name)
		if err != nil {
			return nil, err
		}
	}
	if os.Geteuid() == 0 || !beneath(home, paths[0]) || !beneath(home, paths[1]) ||
		paths[0] == home || paths[1] == home || beneath(paths[1], paths[0]) ||
		(beneath(home, paths[2]) && !beneath(paths[0], paths[2])) {
		return nil, errors.New("invalid hub plugin sandbox paths or service user")
	}
	for _, system := range systemPaths {
		p, err := filepath.EvalSymlinks(system)
		if err == nil && beneath(p, home) {
			return nil, errors.New("hub data overlaps a system directory available to plugins")
		}
	}
	return paths, nil
}

// SandboxExec is Firelink's private subprocess entry point. FD 3 supplies the
// plugin environment without exposing loader variables to this trusted helper.
func SandboxExec(args []string) error {
	if len(args) < sandboxArgs {
		return errors.New("missing hub plugin sandbox arguments")
	}
	in := os.NewFile(3, "plugin environment")
	if in == nil {
		return errors.New("missing hub plugin environment")
	}
	data, err := io.ReadAll(io.LimitReader(in, maxEnvironment+1))
	in.Close()
	defer clear(data)
	var env []string
	if err != nil || len(data) > maxEnvironment || json.Unmarshal(data, &env) != nil {
		return errors.New("invalid hub plugin environment")
	}
	for _, value := range env {
		if strings.ContainsRune(value, 0) {
			return errors.New("invalid hub plugin environment")
		}
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if err := unix.CloseRange(3, uint(^uint32(0)), unix.CLOSE_RANGE_CLOEXEC); err != nil {
		return err
	}
	if err := enterSandbox(args[0], args[1], args[2]); err != nil {
		return err
	}
	return unix.Exec(args[2], args[2:], env)
}

func enterSandbox(installed, work, executable string) error {
	version, _, errno := unix.Syscall(unix.SYS_LANDLOCK_CREATE_RULESET, 0, 0, unix.LANDLOCK_CREATE_RULESET_VERSION)
	if errno != 0 || version < 3 {
		return errors.New("hub plugins require Linux Landlock ABI 3 or later")
	}
	rules := unix.LandlockRulesetAttr{Handled_access_fs: handledFiles}
	size := uintptr(8)
	if version >= 6 {
		rules.Scoped = unix.LANDLOCK_SCOPE_SIGNAL | unix.LANDLOCK_SCOPE_ABSTRACT_UNIX_SOCKET
		size = 24
	}
	fd, _, errno := unix.Syscall(unix.SYS_LANDLOCK_CREATE_RULESET, uintptr(unsafe.Pointer(&rules)), size, 0)
	if errno != 0 {
		return errno
	}
	defer unix.Close(int(fd))

	allow := func(path string, rights uint64, optional bool) error {
		f, err := unix.Open(path, unix.O_PATH|unix.O_CLOEXEC, 0)
		if err != nil {
			if optional && errors.Is(err, unix.ENOENT) {
				return nil
			}
			return err
		}
		defer unix.Close(f)
		rule := unix.LandlockPathBeneathAttr{Allowed_access: rights, Parent_fd: int32(f)}
		_, _, errno := unix.Syscall6(unix.SYS_LANDLOCK_ADD_RULE, fd, unix.LANDLOCK_RULE_PATH_BENEATH, uintptr(unsafe.Pointer(&rule)), 0, 0, 0)
		if errno != 0 {
			return errno
		}
		return nil
	}
	for _, path := range systemPaths {
		if err := allow(path, readPath, true); err != nil {
			return err
		}
	}
	if err := allow(installed, readPath, false); err != nil {
		return err
	}
	if err := allow(work, workPath, false); err != nil {
		return err
	}
	if err := allow(executable, unix.LANDLOCK_ACCESS_FS_READ_FILE|unix.LANDLOCK_ACCESS_FS_EXECUTE, false); err != nil {
		return err
	}
	if err := allow("/etc/ld.so.cache", unix.LANDLOCK_ACCESS_FS_READ_FILE, true); err != nil {
		return err
	}
	if err := allow("/dev/null", unix.LANDLOCK_ACCESS_FS_READ_FILE|unix.LANDLOCK_ACCESS_FS_WRITE_FILE, true); err != nil {
		return err
	}
	if err := unix.Prctl(unix.PR_SET_NO_NEW_PRIVS, 1, 0, 0, 0); err != nil {
		return err
	}
	if _, _, errno := unix.Syscall(unix.SYS_LANDLOCK_RESTRICT_SELF, fd, 0, 0); errno != 0 {
		return errno
	}
	return nil
}
