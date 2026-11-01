package codex

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/YukiagoTpf/bonfire/internal/agent"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

// Codex changes a session's model and reasoning effort with arguments to
// /model, for this session only: "/model gpt-6-luna", "/model
// --reasoning=high" (opened bare, its picker saves the choice as the
// user's default). It answers on screen, one line each:
//
//	• Model changed to gpt-6-luna medium for this session only
//	■ Reasoning level 'ultra' is unavailable for gpt-6-luna. Available: low, medium, high.
//
// The models and the efforts each offers are in its models cache.

var (
	changedRe   = regexp.MustCompile(`^\s*• Model changed to (\S+) (\S+) for this session only`)
	refusedRe   = regexp.MustCompile(`^\s*■ (.+?)\s*$`)
	availableRe = regexp.MustCompile(`Available: ([a-z, ]+)\.`)
)

func (a *Adapter) SetEffort(ctx context.Context, d agent.Driver, effort string) (*pb.SessionMeta, error) {
	return a.change(ctx, d, "/model --reasoning="+effort)
}

func (a *Adapter) SetModel(ctx context.Context, d agent.Driver, model string) (*pb.SessionMeta, error) {
	return a.change(ctx, d, "/model "+model)
}

// change types a /model command and reads Codex's answer, a line that was
// not on screen before. The transcript tells only with the next turn, so
// the answer is returned as the session's settings.
func (a *Adapter) change(ctx context.Context, d agent.Driver, command string) (*pb.SessionMeta, error) {
	before, err := agent.ScreenTexts(ctx, d)
	if err != nil {
		return nil, err
	}
	was := answers(before)
	if err := d.Command(ctx, command); err != nil {
		return nil, err
	}
	texts, ok := agent.Await(ctx, d, func(t []string) bool { return !slices.Equal(answers(t), was) })
	if !ok {
		return nil, fmt.Errorf("%w: Codex did not answer %s", agent.ErrNotConfirmed, command)
	}
	now := answers(texts)
	last := now[len(now)-1]
	if m := changedRe.FindStringSubmatch(last); m != nil {
		return &pb.SessionMeta{Model: m[1], Effort: m[2], Efforts: a.efforts(m[1])}, nil
	}
	var seen *pb.SessionMeta
	if m := availableRe.FindStringSubmatch(last); m != nil {
		seen = &pb.SessionMeta{Efforts: splitList(m[1])}
	}
	return seen, fmt.Errorf("%w: %s", agent.ErrNoSuchOption, refusedRe.FindStringSubmatch(last)[1])
}

// answers are the lines in which Codex answers /model, oldest first.
func answers(texts []string) []string {
	var out []string
	for _, t := range texts {
		if changedRe.MatchString(t) || refusedRe.MatchString(t) {
			out = append(out, t)
		}
	}
	return out
}

func splitList(s string) []string {
	var out []string
	for _, f := range strings.Split(s, ",") {
		if f = strings.TrimSpace(f); f != "" {
			out = append(out, f)
		}
	}
	return out
}

// Models lists the models Codex offers, from its cache.
func (a *Adapter) Models(context.Context, agent.Driver) ([]*pb.ModelOption, error) {
	models, err := a.cachedModels()
	if err != nil {
		return nil, err
	}
	var out []*pb.ModelOption
	for _, m := range models {
		if m.Visibility == "list" {
			out = append(out, &pb.ModelOption{Label: m.Slug, Description: m.Description})
		}
	}
	return out, nil
}

// efforts are the reasoning efforts a model offers; nil if unknown.
func (a *Adapter) efforts(slug string) []string {
	models, _ := a.cachedModels()
	for _, m := range models {
		if m.Slug == slug {
			var out []string
			for _, l := range m.Levels {
				out = append(out, l.Effort)
			}
			return out
		}
	}
	return nil
}

type cachedModel struct {
	Slug        string `json:"slug"`
	Description string `json:"description"`
	Visibility  string `json:"visibility"`
	Levels      []struct {
		Effort string `json:"effort"`
	} `json:"supported_reasoning_levels"`
}

// cachedModels reads Codex's models cache (models_cache.json in its home).
func (a *Adapter) cachedModels() ([]cachedModel, error) {
	home := a.Home
	if home == "" {
		var err error
		if home, err = Home(); err != nil {
			return nil, err
		}
	}
	b, err := os.ReadFile(filepath.Join(home, "models_cache.json"))
	if err != nil {
		return nil, fmt.Errorf("codex models: %w", err)
	}
	var c struct {
		Models []cachedModel `json:"models"`
	}
	if err := json.Unmarshal(b, &c); err != nil {
		return nil, fmt.Errorf("codex models: %w", err)
	}
	return c.Models, nil
}

// NewSessionModels lists the models in Codex's cache, each with the
// efforts it offers (agent.NewSessionModels).
func (a *Adapter) NewSessionModels(ctx context.Context) ([]*pb.ModelOption, error) {
	models, err := a.Models(ctx, nil)
	for _, m := range models {
		m.Efforts = a.efforts(m.Label)
	}
	return models, err
}
