package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"github.com/YukiagoTpf/bonfire/internal/plugincli"
	"github.com/YukiagoTpf/bonfire/internal/pluginstore"
)

func firelinkPluginCmd(args []string) error {
	path := os.Getenv("FIRELINK_CONFIG")
	if path == "" {
		path = defaultConfigPath
	}
	var pos []string
	for i := 0; i < len(args); i++ {
		arg := args[i]
		switch {
		case arg == "-config" || arg == "--config":
			i++
			if i == len(args) {
				return errors.New("expected a config path")
			}
			path = args[i]
		case strings.HasPrefix(arg, "-config="):
			path = strings.TrimPrefix(arg, "-config=")
		case strings.HasPrefix(arg, "--config="):
			path = strings.TrimPrefix(arg, "--config=")
		default:
			pos = append(pos, arg)
		}
	}
	if len(pos) == 0 || len(pos) == 1 && (pos[0] == "help" || pos[0] == "--help" || pos[0] == "-h") {
		fmt.Println(plugincli.Usage("firelink"))
		return nil
	}
	cfg, err := loadConfig(path)
	if err != nil {
		return err
	}
	store, err := pluginstore.NewHub(cfg.DataDir, path)
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	return plugincli.RunTTY(ctx, store, "firelink", pos)
}
