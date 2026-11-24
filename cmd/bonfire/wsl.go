package main

// `bonfire env` runs inside WSL for the Windows daemon; `bonfire wsl`
// sets that up from Windows (docs/architecture.md §12.2).

import (
	"bytes"
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"

	"github.com/YukiagoTpf/bonfire/internal/daemon"
	"github.com/YukiagoTpf/bonfire/internal/holder/holderbin"
	holderprotocol "github.com/YukiagoTpf/bonfire/internal/holder/protocol"
)

func envCmd(args []string) error {
	fs := flag.NewFlagSet("env", flag.ContinueOnError)
	stdio := fs.Bool("stdio", false, "serve over stdin and stdout")
	id := fs.String("id", "", "environment id")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if !*stdio || *id == "" {
		return errors.New("usage: bonfire env --stdio --id <env id> (started by the Windows daemon)")
	}
	level := slog.LevelInfo
	if os.Getenv("BONFIRE_LOG") == "debug" {
		level = slog.LevelDebug
	}
	// stdout carries the protocol; the log goes to stderr, which the
	// Windows daemon copies into its own.
	log := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: level}))
	if home, err := daemon.Home(); err == nil {
		removeOldHolders(home, log)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	return daemon.RunEnv(ctx, *id, os.Stdin, os.Stdout, log)
}

// removeOldHolders removes holder builds for other protocol majors once no
// holder runs. Inside WSL nothing else does: the distribution has no
// updater of its own; the Windows daemon copies new holder builds in
// (daemon.WSLHolderInstallScript) and starts this environment after.
func removeOldHolders(home string, log *slog.Logger) {
	if err := holderbin.Cleanup(home, holderprotocol.Version, runtime.GOOS); err != nil {
		log.Info("old holder builds stay for now", "err", err)
	}
}

const wslUsage = `usage:
  bonfire wsl install [-bin <linux bonfire>] [-holder-bin <linux holder>] <distro>
                                                        copy bonfire and its holder into WSL and follow it
  bonfire wsl remove <distro>                           stop following it
  bonfire wsl list`

func wslCmd(args []string) error {
	if runtime.GOOS != "windows" {
		return errors.New("bonfire wsl runs on Windows")
	}
	if len(args) == 0 {
		return errors.New(wslUsage)
	}
	home, err := daemon.Home()
	if err != nil {
		return err
	}
	switch args[0] {
	case "install":
		return wslInstall(home, args[1:])
	case "remove":
		if len(args) != 2 {
			return errors.New(wslUsage)
		}
		if err := daemon.SetWSLFollowed(home, args[1], false); err != nil {
			return err
		}
		fmt.Printf("No longer following %s. Its copy of bonfire stays in ~/.bonfire there.\n", args[1])
		return nil
	case "list":
		l, err := daemon.WSLFollowed(home)
		if err != nil {
			return err
		}
		if len(l) == 0 {
			fmt.Println("No WSL distribution is followed. Add one with `bonfire wsl install <distro>`.")
		}
		for _, d := range l {
			fmt.Println(d, " ", daemon.WSLEnvID(d))
		}
		return nil
	}
	return errors.New(wslUsage)
}

func wslInstall(home string, args []string) error {
	fs := flag.NewFlagSet("wsl install", flag.ContinueOnError)
	bin := fs.String("bin", "", "the Linux build of bonfire (default: bonfire-linux or bonfire-linux-amd64 next to this program)")
	holderBin := fs.String("holder-bin", "", "the Linux bonfire-holder build (default: holder-linux or holder-linux-amd64 next to bonfire)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 1 {
		return errors.New(wslUsage)
	}
	distro := fs.Arg(0)
	if *bin == "" {
		self, err := os.Executable()
		if err != nil {
			return err
		}
		if *bin = linuxBeside(self); *bin == "" {
			*bin = filepath.Join(filepath.Dir(self), "bonfire-linux")
		}
	}
	f, err := os.Open(*bin)
	if err != nil {
		return fmt.Errorf("%w (build it with `make build-windows`, or pass -bin)", err)
	}
	defer f.Close()
	magic := make([]byte, 4)
	if _, err := f.ReadAt(magic, 0); err != nil || !bytes.Equal(magic, []byte("\x7fELF")) {
		return fmt.Errorf("%s is not a Linux program", *bin)
	}

	cmd := exec.Command("wsl.exe", "-d", distro, "-e", "sh", "-c", daemon.WSLInstallScript)
	cmd.Env = append(os.Environ(), "WSL_UTF8=1") // its own warnings in UTF-8
	cmd.Stdin = f
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("copy into %s: %v: %s", distro, err, bytes.TrimSpace(out))
	}
	if *holderBin == "" {
		*holderBin = holderbin.FindLinuxBeside(*bin)
	}
	holderInstalled := false
	if *holderBin != "" {
		holderFile, err := os.Open(*holderBin)
		if err != nil {
			return err
		}
		holderCmd := exec.Command("wsl.exe", "-d", distro, "-e", "sh", "-c", daemon.WSLHolderInstallScript())
		holderCmd.Env = cmd.Env
		holderCmd.Stdin = holderFile
		out, copyErr := holderCmd.CombinedOutput()
		holderFile.Close()
		if copyErr != nil {
			return fmt.Errorf("copy holder into %s: %v: %s", distro, copyErr, bytes.TrimSpace(out))
		}
		holderInstalled = true
	} else {
		fmt.Println("Note: no Linux bonfire-holder build was found beside bonfire; a later automatic update can install it.")
	}
	checkScript := "$HOME/.bonfire/bin/bonfire version"
	if holderInstalled {
		checkScript += fmt.Sprintf("; $HOME/.bonfire/bin/bonfire-holder-%d -version", holderprotocol.Version)
	}
	checkScript += "; command -v herdr || echo 'no herdr'"
	check := exec.Command("wsl.exe", "-d", distro, "-e", "sh", "-lc", checkScript)
	check.Env = cmd.Env
	out, err := check.CombinedOutput()
	if err != nil {
		return fmt.Errorf("run bonfire in %s: %v: %s", distro, err, bytes.TrimSpace(out))
	}
	fmt.Print(string(out))
	if strings.Contains(string(out), "no herdr") {
		fmt.Printf("Note: herdr is not on the PATH in %s; install it there to see its agents.\n", distro)
	}
	if err := daemon.SetWSLFollowed(home, distro, true); err != nil {
		return err
	}
	fmt.Printf("Following %s as environment %s: while it runs, the daemon serves it within 30 seconds.\n", distro, daemon.WSLEnvID(distro))
	fmt.Println("A running WSL environment keeps its old version until the daemon restarts.")
	return nil
}
