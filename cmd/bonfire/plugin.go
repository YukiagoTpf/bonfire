package main

import (
	"context"
	"errors"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"

	"github.com/YukiagoTpf/bonfire/internal/daemon"
	"github.com/YukiagoTpf/bonfire/internal/plugincli"
	"github.com/YukiagoTpf/bonfire/internal/pluginstore"
)

func pluginCmd(args []string) error {
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	if len(args) == 3 && args[0] == "mcp-stdio" {
		if !filepath.IsAbs(args[1]) {
			return errors.New("invalid MCP launcher home")
		}
		store, err := pluginstore.New(args[1])
		if err != nil {
			return errors.New("invalid MCP launcher home")
		}
		return store.RunMCP(ctx, args[2], os.Stdin, os.Stdout)
	}
	home, err := daemon.Home()
	if err != nil {
		return err
	}
	store, err := pluginstore.New(home)
	if err != nil {
		return err
	}
	return plugincli.RunTTY(ctx, store, "bonfire", args)
}
