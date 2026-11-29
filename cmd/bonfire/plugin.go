package main

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"syscall"

	"golang.org/x/term"

	"github.com/YukiagoTpf/bonfire/internal/daemon"
	"github.com/YukiagoTpf/bonfire/internal/pluginstore"
)

const pluginUsage = `usage:
  bonfire plugin source add <name> --kind git --url <url> [--ref <ref>] [--trust ask|pinned] [--commit <hash>]...
  bonfire plugin source add <name> --kind dir --path <absolute path>
  bonfire plugin source list
  bonfire plugin source remove <name>
  bonfire plugin available [--from <source>]
  bonfire plugin install <id> --from <source> [--yes]
  bonfire plugin upgrade <id> [--yes]
  bonfire plugin remove <id> [--purge]
  bonfire plugin list
  bonfire plugin show <id>
  bonfire plugin config set <id> <name> <value>
  bonfire plugin secret set <id> <NAME>  (reads stdin)`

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
	interactive := term.IsTerminal(int(os.Stdin.Fd()))
	var in io.Reader = os.Stdin
	if interactive && len(args) == 4 && args[0] == "secret" && args[1] == "set" {
		fmt.Fprint(os.Stderr, "Plugin secret: ")
		b, err := term.ReadPassword(int(os.Stdin.Fd()))
		fmt.Fprintln(os.Stderr)
		if err != nil {
			return errors.New("could not read plugin secret")
		}
		in = bytes.NewReader(b)
	}
	return runPlugin(ctx, store, args, in, os.Stdout, os.Stderr, interactive)
}

func runPlugin(ctx context.Context, store *pluginstore.Store, args []string, in io.Reader, out, diagnostics io.Writer, interactive bool) error {
	if len(args) == 0 {
		return errors.New(pluginUsage)
	}
	review := func(yes bool) pluginstore.Review {
		return func(m *pluginstore.Manifest, required bool) error {
			fmt.Fprintf(out, "%s %s\nPermissions: %s\n", m.ID, m.Version, strings.Join(m.Permissions, ", "))
			fmt.Fprintf(out, "Extension points: %s\n", strings.Join(m.Provides, ", "))
			for _, server := range m.AgentTools.MCP {
				fmt.Fprintf(out, "MCP %s roles: %s\n", server.Name, strings.Join(server.Roles, ", "))
			}
			if !required || yes {
				return nil
			}
			if !interactive {
				return errors.New("confirmation required; review the permissions and use --yes")
			}
			fmt.Fprint(diagnostics, "Approve these permissions? [y/N] ")
			read := make(chan string, 1)
			go func() {
				answer, _ := bufio.NewReader(io.LimitReader(in, 4096)).ReadString('\n')
				read <- strings.TrimSpace(strings.ToLower(answer))
			}()
			select {
			case <-ctx.Done():
				return ctx.Err()
			case answer := <-read:
				if answer != "y" && answer != "yes" {
					return errors.New("plugin permissions not approved")
				}
			}
			return nil
		}
	}
	switch args[0] {
	case "help", "-h", "--help":
		fmt.Fprintln(out, pluginUsage)
		return nil
	case "source":
		return pluginSource(store, args[1:], out)
	case "available":
		pos, options, err := pluginOptions(args[1:], "from", "")
		if err != nil || len(pos) != 0 {
			return errors.New("usage: bonfire plugin available [--from <source>]")
		}
		sources, err := store.Sources()
		if err != nil {
			return err
		}
		available, err := store.Available(ctx, sources, one(options, "from"))
		for _, c := range available {
			fmt.Fprintf(out, "%s\t%s\t%s\t%s\n", c.Manifest.ID, c.Manifest.Version, c.Source, c.Description)
		}
		return err
	case "list":
		if len(args) != 1 {
			return errors.New("usage: bonfire plugin list")
		}
		installed, err := store.Installed()
		for _, p := range installed {
			printInstalled(out, p)
		}
		return err
	case "install", "upgrade":
		keys := ""
		if args[0] == "install" {
			keys = "from"
		}
		pos, options, err := pluginOptions(args[1:], keys, "yes")
		if err != nil || len(pos) != 1 {
			return errors.New(pluginUsage)
		}
		var p *pluginstore.Installed
		if args[0] == "install" {
			p, err = store.Install(ctx, pos[0], one(options, "from"), review(one(options, "yes") != ""))
		} else {
			p, err = store.Upgrade(ctx, pos[0], review(one(options, "yes") != ""))
		}
		if err == nil {
			printInstalled(out, p)
		}
		return err
	case "remove":
		pos, options, err := pluginOptions(args[1:], "", "purge")
		if err != nil || len(pos) != 1 {
			return errors.New("usage: bonfire plugin remove <id> [--purge]")
		}
		return store.Remove(pos[0], one(options, "purge") != "")
	case "config":
		if len(args) == 5 && args[1] == "set" {
			return store.SetConfig(args[2], args[3], args[4])
		}
	case "secret":
		if len(args) == 4 && args[1] == "set" {
			return store.SetSecret(args[2], args[3], in)
		}
	case "show":
		if len(args) == 2 {
			return pluginShow(store, args[1], out)
		}
	}
	return errors.New(pluginUsage)
}

func pluginSource(store *pluginstore.Store, args []string, out io.Writer) error {
	if len(args) == 0 {
		return errors.New(pluginUsage)
	}
	switch args[0] {
	case "add":
		pos, opt, err := pluginOptions(args[1:], "kind url path ref trust commit", "")
		if err != nil || len(pos) != 1 {
			return errors.New(pluginUsage)
		}
		return store.AddSource(pluginstore.Source{
			Name: pos[0], Kind: one(opt, "kind"), URL: one(opt, "url"), Path: one(opt, "path"),
			Ref: one(opt, "ref"), Trust: one(opt, "trust"), Commits: opt["commit"],
		})
	case "list":
		if len(args) == 1 {
			sources, err := store.Sources()
			for _, src := range sources {
				fmt.Fprintf(out, "%s\t%s\t%s\t%s%s\n", src.Name, src.Kind, src.Trust, src.URL, src.Path)
			}
			return err
		}
	case "remove":
		if len(args) == 2 {
			return store.RemoveSource(args[1])
		}
	}
	return errors.New(pluginUsage)
}

func pluginOptions(args []string, values, toggles string) ([]string, map[string][]string, error) {
	var pos []string
	out := map[string][]string{}
	for i := 0; i < len(args); i++ {
		name, ok := strings.CutPrefix(args[i], "--")
		if !ok {
			pos = append(pos, args[i])
			continue
		}
		switch {
		case slices.Contains(strings.Fields(toggles), name):
			out[name] = []string{"true"}
		case slices.Contains(strings.Fields(values), name) && i+1 < len(args) && !strings.HasPrefix(args[i+1], "--"):
			if len(out[name]) != 0 && name != "commit" {
				return nil, nil, errors.New("duplicate plugin option")
			}
			i++
			out[name] = append(out[name], args[i])
		default:
			return nil, nil, errors.New("unknown or incomplete plugin option")
		}
	}
	return pos, out, nil
}

func one(options map[string][]string, key string) string {
	if v := options[key]; len(v) > 0 {
		return v[0]
	}
	return ""
}

func printInstalled(out io.Writer, p *pluginstore.Installed) {
	commit := p.Commit
	if commit == "" {
		commit = "-"
	}
	fmt.Fprintf(out, "%s\t%s\t%s\t%s\n", p.ID, p.Manifest.Version, p.Source, commit)
}

func pluginShow(store *pluginstore.Store, id string, out io.Writer) error {
	p, err := store.Get(id)
	if err != nil {
		return err
	}
	printInstalled(out, p)
	settings, err := p.ConfigValues()
	if err != nil {
		return err
	}
	for _, name := range slices.Sorted(maps.Keys(p.Manifest.Config)) {
		if value, ok := settings[name]; ok {
			fmt.Fprintf(out, "config %s = %q\n", name, value)
		} else {
			fmt.Fprintf(out, "config %s: not set\n", name)
		}
	}
	for _, name := range slices.Sorted(maps.Keys(p.Manifest.Secrets)) {
		state := "not set"
		if p.SecretSet(name) {
			state = "set"
		}
		fmt.Fprintf(out, "secret %s: %s\n", name, state)
	}
	return nil
}
