package main

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"

	"github.com/YukiagoTpf/bonfire/internal/daemon"
	"github.com/YukiagoTpf/bonfire/internal/daemon/runtimeenv"
)

// doctorCmd checks this machine's setup (docs/protocol.md §5.8): herdr,
// the agents and their hooks, the hub, the proxy.
func doctorCmd(args []string) error {
	if len(args) > 0 {
		return errors.New("usage: bonfire doctor")
	}
	home, err := daemon.Home()
	if err != nil {
		return err
	}
	cfg, err := daemon.LoadConfig(daemon.ConfigPath(home))
	if err != nil {
		return err
	}
	creds, err := daemon.LoadCredentials(daemon.CredentialsPath(home))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	doc := daemon.NewDoctor(cfg.HerdrSocket, creds)
	if cfg.Runtime.Enabled {
		doc.RuntimeAdapters = daemon.DefaultRuntimeAdapters()
		doc.RuntimeLaunchers = cfg.Runtime.EffectiveLaunchers()
		doc.RuntimeHost = runtimeenv.NewDaemonHost(runtimeenv.HostOptions{
			EnvID:   cfg.Runtime.EffectiveEnvID(),
			HomeDir: home,
		})
	}
	r := doc.Check(context.Background())
	if creds == nil {
		r.Items = append(r.Items, daemon.CheckItem{State: "fail", Name: "hub", Detail: "not paired", Fix: "bonfire kindle <hub url> <code> (the code comes from the app or firelink kindle machine)"})
	}
	r.Print(os.Stdout)
	if r.Failed() {
		return errors.New("some checks failed; fix them and run bonfire doctor again")
	}
	fmt.Println("All set.")
	return nil
}
