package daemon

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/sysproc"
)

const (
	herdrLogName = "herdr-server.log"
	herdrLogMax  = 1 << 20
)

// spawnHerdr passes only file descriptors to the server so they still work
// after the daemon exits. The context bounds fallback, never the server.
func spawnHerdr(ctx context.Context, binary, socket, logPath string) (<-chan error, error) {
	binary, err := filepath.Abs(binary)
	if err != nil {
		return nil, err
	}
	env := herdrServerEnv(os.Environ(), socket)
	commands := herdrServerCommands(binary, socket)
	start := func(args []string) (*exec.Cmd, error) {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		log, err := os.OpenFile(logPath, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
		if err != nil {
			return nil, err
		}
		defer log.Close()
		return sysproc.StartDetached(func() *exec.Cmd {
			cmd := exec.Command(args[0], args[1:]...)
			cmd.Env, cmd.Stdout, cmd.Stderr = env, log, log
			return cmd
		})
	}

	result := make(chan error, 1)
	// Reap any wrapper that exits before trying the next launch mode.
	reap := func(cmd *exec.Cmd, tail [][]string) {
		defer close(result)
		err := cmd.Wait()
		for _, next := range tail {
			if ctx.Err() != nil {
				break
			}
			cmd, startErr := start(next)
			err = startErr
			if err == nil {
				err = cmd.Wait()
			}
		}
		result <- err
	}
	for i, args := range commands {
		cmd, startErr := start(args)
		if startErr == nil {
			go reap(cmd, commands[i+1:])
			return result, nil
		}
		err = startErr
	}
	return nil, fmt.Errorf("starting herdr server: %w", err)
}

func herdrServerCommands(binary, socket string) [][]string {
	direct := []string{binary, "server"}
	if runtime.GOOS == "windows" {
		return [][]string{direct}
	}
	var commands [][]string
	shell := os.Getenv("SHELL")
	if runtime.GOOS == "linux" && os.Getenv("INVOCATION_ID") != "" {
		if runner, err := exec.LookPath("systemd-run"); err == nil {
			scope := []string{runner, "--user", "--scope", "--quiet", "--collect", "--unit", "bonfire-herdr-" + randomHex(8), "--"}
			scope = append(scope, direct...)
			if login := herdrLoginCommand(shell, socket, scope); login != nil {
				scope = login
			}
			commands = append(commands, scope)
		}
	}
	if login := herdrLoginCommand(shell, socket, direct); login != nil {
		commands = append(commands, login)
	}
	return append(commands, direct)
}

func herdrLoginCommand(shell, socket string, args []string) []string {
	if !filepath.IsAbs(shell) {
		return nil
	}
	// Pass paths as arguments. Set the socket again after the login files
	// have run, including when the shell gives systemd-run its environment.
	switch filepath.Base(shell) {
	case "sh", "bash", "dash", "zsh", "ksh", "ash":
		return append([]string{shell, "-l", "-c", `socket=$1; shift; exec /usr/bin/env "HERDR_SOCKET_PATH=$socket" "$@"`, "herdr", socket}, args...)
	case "fish":
		return append([]string{shell, "-l", "-c", `exec /usr/bin/env "HERDR_SOCKET_PATH=$argv[1]" $argv[2..-1]`, socket}, args...)
	default:
		return nil
	}
}

func herdrServerEnv(parent []string, socket string) []string {
	env := make([]string, 0, len(parent)+2)
	hasLocale := false
	for _, entry := range parent {
		key, value, _ := strings.Cut(entry, "=")
		key = strings.ToUpper(key)
		if strings.HasPrefix(key, "BONFIRE_") || strings.HasPrefix(key, "HERDR_") {
			continue
		}
		if (key == "LANG" || key == "LC_ALL" || key == "LC_CTYPE") && value != "" {
			hasLocale = true
		}
		env = append(env, entry)
	}
	if !hasLocale {
		switch runtime.GOOS {
		case "darwin":
			env = append(env, "LANG=en_US.UTF-8")
		case "linux":
			env = append(env, "LANG=C.UTF-8")
		}
	}
	return append(env, "HERDR_SOCKET_PATH="+socket)
}

// Truncate in place so the same file stays usable by a server inherited
// from a previous daemon, including on Windows.
func maintainHerdrLog(ctx context.Context, path string) {
	t := time.NewTicker(time.Second)
	defer t.Stop()
	for {
		if f, err := os.OpenFile(path, os.O_WRONLY, 0); err == nil {
			if info, err := f.Stat(); err == nil && info.Size() >= herdrLogMax {
				_ = f.Truncate(0)
			}
			f.Close()
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

func herdrLogTail(path string) string {
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return ""
	}
	var tail [1024]byte
	n, _ := f.ReadAt(tail[:], max(0, info.Size()-int64(len(tail))))
	return strings.TrimSpace(strings.ToValidUTF8(string(tail[:n]), "�"))
}
