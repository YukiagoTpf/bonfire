package hubplugin

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/pluginstore"
	"github.com/YukiagoTpf/bonfire/internal/protocol"
	"github.com/YukiagoTpf/bonfire/internal/sysproc"
)

const maxEnvironment = 256 << 10
const BootstrapCommand = "__hub-plugin"

type processStream struct {
	*protocol.Stream
	in, out *os.File
	window  time.Time
	frames  int
	close   func() error
	done    chan struct{}
}

func (p *processStream) ReadFrame(ctx context.Context) ([]byte, error) {
	deadline, _ := ctx.Deadline()
	if err := p.out.SetReadDeadline(deadline); err != nil {
		return nil, err
	}
	data, err := p.Stream.ReadFrame(ctx)
	now := time.Now()
	if now.Sub(p.window) >= time.Second {
		p.window, p.frames = now, 0
	}
	p.frames++
	if p.frames > 128 || len(data) > protocol.MaxPluginStateBytes {
		return nil, errors.New("hub plugin exceeded its inbound frame limit")
	}
	return data, err
}

func (p *processStream) WriteFrame(ctx context.Context, data []byte) error {
	deadline, ok := ctx.Deadline()
	if !ok {
		deadline = time.Now().Add(protocol.HubPluginCallTimeout)
	}
	if err := p.in.SetWriteDeadline(deadline); err != nil {
		return err
	}
	return p.Stream.WriteFrame(ctx, data)
}

func (p *processStream) Close(string) error { return p.close() }

func (h *Host) launch(ctx context.Context, plugin *pluginstore.Installed) (protocol.Transport, error) {
	command, err := plugin.Resolve(*plugin.Manifest.Run, true)
	if err != nil {
		return nil, err
	}
	work := filepath.Join(plugin.Data, "work")
	if err := os.MkdirAll(work, 0o700); err != nil {
		return nil, err
	}
	paths, err := prepareSandbox(h.store.Home, plugin.Dir, work, command.Path)
	if err != nil {
		return nil, err
	}
	cwd, err := filepath.EvalSymlinks(command.Dir)
	if err != nil || !beneath(paths[0], cwd) {
		return nil, errors.New("hub plugin working directory must be inside its installed package")
	}
	self, err := os.Executable()
	if err != nil {
		return nil, err
	}
	cmd := exec.CommandContext(ctx, self, append([]string{BootstrapCommand}, append(paths, command.Args...)...)...)
	sysproc.HideWindow(cmd)
	cmd.Dir = cwd
	cmd.Env = []string{"PATH=/usr/bin:/bin", "LANG=C.UTF-8"}
	env := slices.Clone(cmd.Env)
	env = append(env, "HOME="+paths[1], "TMPDIR="+paths[1], "BONFIRE_PLUGIN_DIR="+paths[1])
	for key, value := range command.Env {
		if key != "PATH" && key != "LANG" && key != "HOME" && key != "TMPDIR" && key != "BONFIRE_PLUGIN_DIR" {
			if strings.ContainsRune(value, 0) {
				return nil, errors.New("invalid plugin environment")
			}
			env = append(env, key+"="+value)
		}
	}
	data, err := json.Marshal(env)
	if err != nil || len(data) > maxEnvironment {
		return nil, errors.New("plugin environment exceeds the size limit")
	}
	childIn, parentIn, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	defer childIn.Close()
	parentOut, childOut, err := os.Pipe()
	if err != nil {
		parentIn.Close()
		return nil, err
	}
	defer childOut.Close()
	envIn, envOut, err := os.Pipe()
	if err != nil {
		parentIn.Close()
		parentOut.Close()
		return nil, err
	}
	defer envIn.Close()
	cmd.Stdin, cmd.Stdout, cmd.ExtraFiles = childIn, childOut, []*os.File{envIn}
	// Stderr goes to the null device because the plugin can print secrets.
	var once sync.Once
	closePipes := func() error {
		once.Do(func() {
			parentIn.Close()
			parentOut.Close()
			envOut.Close()
		})
		return nil
	}
	if err := cmd.Start(); err != nil {
		closePipes()
		return nil, err
	}
	go func() {
		_, _ = envOut.Write(data)
		clear(data)
		envOut.Close()
	}()
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = cmd.Wait()
		closePipes()
	}()
	return &processStream{Stream: protocol.NewStream(parentOut, parentIn, nil),
		in: parentIn, out: parentOut, close: closePipes, done: done}, nil
}

func beneath(root, path string) bool {
	rel, err := filepath.Rel(root, path)
	return err == nil && (rel == "." || filepath.IsLocal(rel))
}
