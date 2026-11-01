package pi

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/YukiagoTpf/bonfire/internal/agent"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

// Pi changes a session's model and thinking level with arguments,
// "/model deepseek/deepseek-flash" and "/thinking high", for this session
// only (Ctrl+S in its pickers would save them as defaults). Its footer
// then reads "deepseek-flash • high". A level the model lacks is refused
// with the ones it has; a model it does not know opens its search with
// "No matching models".

var (
	footerRe  = regexp.MustCompile(`(\S+) • (\S+)\s*$`)
	unknownRe = regexp.MustCompile(`Unknown thinking level "([^"]+)"\. Available levels: ([a-z, ]+)\.`)
)

// footer reads the model and thinking level from the last line.
func footer(texts []string) (model, level string) {
	for i := len(texts) - 1; i >= 0; i-- {
		if strings.TrimSpace(texts[i]) == "" {
			continue
		}
		if m := footerRe.FindStringSubmatch(texts[i]); m != nil {
			return m[1], m[2]
		}
		return "", ""
	}
	return "", ""
}

func (a *Adapter) SetEffort(ctx context.Context, d agent.Driver, level string) (*pb.SessionMeta, error) {
	if err := d.Command(ctx, "/thinking "+level); err != nil {
		return nil, err
	}
	var refused []string
	_, ok := agent.Await(ctx, d, func(t []string) bool {
		if _, at := footer(t); at == level {
			return true
		}
		for _, line := range t {
			if m := unknownRe.FindStringSubmatch(line); m != nil && m[1] == level {
				refused = splitList(m[2])
			}
		}
		return refused != nil
	})
	switch {
	case refused != nil:
		return &pb.SessionMeta{Efforts: refused}, fmt.Errorf("%w: thinking level %q (Pi offers %s)", agent.ErrNoSuchOption, level, strings.Join(refused, ", "))
	case !ok:
		return nil, fmt.Errorf("%w: the thinking level did not become %s", agent.ErrNotConfirmed, level)
	}
	return &pb.SessionMeta{Effort: level}, nil
}

// SetModel takes "provider/model", as Models lists them.
func (a *Adapter) SetModel(ctx context.Context, d agent.Driver, model string) (*pb.SessionMeta, error) {
	_, id, _ := strings.Cut(model, "/")
	if id == "" {
		id = model
	}
	if err := d.Command(ctx, "/model "+model); err != nil {
		return nil, err
	}
	texts, ok := agent.Await(ctx, d, func(t []string) bool {
		at, _ := footer(t)
		return at == id || slices.ContainsFunc(t, isNoMatch)
	})
	if slices.ContainsFunc(texts, isNoMatch) {
		d.Keys(ctx, "esc")
		return nil, fmt.Errorf("%w: model %q", agent.ErrNoSuchOption, model)
	}
	if !ok {
		return nil, fmt.Errorf("%w: the model did not become %s", agent.ErrNotConfirmed, model)
	}
	// The level may have moved to one the new model has.
	_, level := footer(texts)
	return &pb.SessionMeta{Model: id, Effort: level, Efforts: a.efforts(id)}, nil
}

func isNoMatch(line string) bool { return strings.TrimSpace(line) == "No matching models" }

func splitList(s string) []string {
	var out []string
	for _, f := range strings.Split(s, ",") {
		if f = strings.TrimSpace(f); f != "" {
			out = append(out, f)
		}
	}
	return out
}

// Models lists the models of the providers set up in Pi's model store.
func (a *Adapter) Models(context.Context, agent.Driver) ([]*pb.ModelOption, error) {
	providers, err := a.storedModels()
	if err != nil {
		return nil, err
	}
	var out []*pb.ModelOption
	for _, name := range slices.Sorted(maps.Keys(providers)) {
		for _, m := range providers[name].Models {
			out = append(out, &pb.ModelOption{Label: name + "/" + m.ID, Description: m.Name})
		}
	}
	return out, nil
}

// levels is the order of Pi's thinking levels.
var levels = []string{"off", "minimal", "low", "medium", "high", "xhigh", "max"}

// efforts are the thinking levels a model offers: off alone without
// reasoning; otherwise all but those it maps to nothing, with xhigh and
// max only when it names them. Nil if the store does not know the model.
func (a *Adapter) efforts(id string) []string {
	providers, _ := a.storedModels()
	for _, p := range providers {
		for _, m := range p.Models {
			if m.ID != id {
				continue
			}
			if !m.Reasoning {
				return []string{"off"}
			}
			var out []string
			for _, l := range levels {
				mapped, named := m.LevelMap[l]
				if named && mapped == nil || (l == "xhigh" || l == "max") && !named {
					continue
				}
				out = append(out, l)
			}
			return out
		}
	}
	return nil
}

type storedProvider struct {
	Models []struct {
		ID        string `json:"id"`
		Name      string `json:"name"`
		Reasoning bool   `json:"reasoning"`
		// A level mapped to null is one the model lacks.
		LevelMap map[string]*string `json:"thinkingLevelMap"`
	} `json:"models"`
}

// storedModels reads Pi's model store (models-store.json in its
// directory), by provider.
func (a *Adapter) storedModels() (map[string]storedProvider, error) {
	dir := a.Dir
	if dir == "" {
		var err error
		if dir, err = AgentDir(); err != nil {
			return nil, err
		}
	}
	b, err := os.ReadFile(filepath.Join(dir, "models-store.json"))
	if err != nil {
		return nil, fmt.Errorf("pi models: %w", err)
	}
	var out map[string]storedProvider
	if err := json.Unmarshal(b, &out); err != nil {
		return nil, fmt.Errorf("pi models: %w", err)
	}
	return out, nil
}

// NewSessionModels lists the models of the providers set up in Pi, each
// with the thinking levels it offers (agent.NewSessionModels).
func (a *Adapter) NewSessionModels(ctx context.Context) ([]*pb.ModelOption, error) {
	models, err := a.Models(ctx, nil)
	for _, m := range models {
		_, id, _ := strings.Cut(m.Label, "/")
		m.Efforts = a.efforts(id)
	}
	return models, err
}
