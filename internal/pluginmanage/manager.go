// Package pluginmanage implements owner plugin operations for both hosts.
package pluginmanage

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"io/fs"
	"maps"
	"net/url"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"google.golang.org/protobuf/proto"

	"github.com/YukiagoTpf/bonfire/internal/pluginstore"
	"github.com/YukiagoTpf/bonfire/internal/protocol"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

const ApprovalTTL = 2 * time.Minute
const maxPluginApprovals = 128
const pluginPollEvery = time.Second

type Manager struct {
	store   *pluginstore.Store
	now     func() time.Time
	changed chan struct{}

	mu      sync.Mutex
	pending map[string]pluginPending
}

type pluginChoice struct {
	requester, operation, id, source string
}

type pluginBasis struct {
	source, commit, policy, manifest, contents, before string
}

type pluginPending struct {
	choice  pluginChoice
	basis   pluginBasis
	expires time.Time
}

func New(store *pluginstore.Store, now func() time.Time) *Manager {
	if now == nil {
		now = time.Now
	}
	return &Manager{store: store, now: now, changed: make(chan struct{}, 1),
		pending: make(map[string]pluginPending)}
}

func (m *Manager) refresh() {
	select {
	case m.changed <- struct{}{}:
	default:
	}
}

// publish starts one worker per hub connection. It never sends an older
// snapshot after a newer one and also notices mutations by the local CLI.
func (m *Manager) Publish(ctx context.Context, up interface {
	Notify(context.Context, *pb.Envelope) error
}) func() {
	ctx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		ticker := time.NewTicker(pluginPollEvery)
		defer ticker.Stop()
		refresh, last := true, ""
		for {
			if ctx.Err() != nil {
				return
			}
			if rev := m.store.Revision(); refresh || rev != last {
				state := m.Snapshot(ctx)
				if rev == m.store.Revision() && ctx.Err() == nil {
					ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
					err := up.Notify(ctx, &pb.Envelope{Body: &pb.Envelope_PluginState{PluginState: state}})
					cancel()
					if err == nil {
						refresh, last = false, rev
					}
				}
			}
			select {
			case <-ctx.Done():
				return
			case <-m.changed:
				refresh = true
			case <-ticker.C:
			}
		}
	}()
	return func() { cancel(); <-done }
}

func (m *Manager) Snapshot(ctx context.Context) *pb.PluginState {
	state := &pb.PluginState{}
	sources, err := m.store.Sources()
	if err != nil {
		state.Problems = append(state.Problems, "plugin sources could not be read")
	}
	for _, source := range sources {
		state.Sources = append(state.Sources, &pb.PluginSource{Name: source.Name, Kind: source.Kind,
			Url: DisplaySourceURL(source.URL), Path: source.Path, Ref: source.Ref, Trust: source.Trust, Commits: source.Commits})
	}
	installed, err := m.store.Installed()
	if err != nil {
		state.Problems = append(state.Problems, "some installed plugins could not be read")
	}
	health := make(map[string][]string)
	ctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	status, _ := m.store.Check(ctx)
	for _, p := range status {
		health[p.ID] = p.Issues
	}
	for _, p := range installed {
		item := &pb.InstalledPlugin{Manifest: installedManifest(p), Problems: health[p.ID]}
		values, err := p.ConfigValues()
		if err != nil && len(item.Problems) == 0 {
			item.Problems = append(item.Problems, "invalid configuration")
		}
		for _, name := range slices.Sorted(maps.Keys(p.Manifest.Config)) {
			entry := p.Manifest.Config[name]
			setting := &pb.PluginSetting{Name: name, Type: entry.Type, Description: entry.Description}
			if val, ok := entry.DefaultValue(); ok {
				setting.DefaultValue = &val
			}
			if val, ok := values[name]; ok {
				setting.Value = &val
			}
			item.Config = append(item.Config, setting)
		}
		for _, name := range slices.Sorted(maps.Keys(p.Manifest.Secrets)) {
			item.Secrets = append(item.Secrets, &pb.PluginSecret{Name: name,
				Description: p.Manifest.Secrets[name].Description, Set: p.SecretSet(name)})
		}
		state.Installed = append(state.Installed, item)
	}
	if proto.Size(state) > protocol.MaxPluginStateBytes {
		return &pb.PluginState{Problems: []string{"plugin catalog exceeds the report size limit"}}
	}
	return state
}

func DisplaySourceURL(raw string) string {
	if filepath.IsAbs(raw) {
		return raw
	}
	if strings.Contains(raw, "://") {
		u, err := url.Parse(raw)
		if err != nil {
			return ""
		}
		u.User, u.RawQuery, u.Fragment = nil, "", ""
		return u.String()
	}
	if host, path, ok := strings.Cut(raw, ":"); ok {
		if _, bare, ok := strings.Cut(host, "@"); ok {
			host = bare
		}
		return host + ":" + path
	}
	return ""
}

func installedManifest(p *pluginstore.Installed) *pb.PluginManifest {
	if p == nil {
		return nil
	}
	return pluginManifest(p.Manifest, p.Source, p.Commit)
}

func pluginManifest(m *pluginstore.Manifest, source, commit string) *pb.PluginManifest {
	out := &pb.PluginManifest{PluginId: m.ID, Version: m.Version, Source: source, Commit: commit,
		Provides: m.Provides, Permissions: m.Permissions}
	for _, server := range m.AgentTools.MCP {
		out.McpServers = append(out.McpServers, &pb.PluginTool{Name: server.Name, Roles: server.Roles})
	}
	for _, tool := range m.Tools {
		out.Tools = append(out.Tools, &pb.PluginTool{Name: tool.Name, Description: tool.Description, Roles: tool.Roles, Write: tool.Write})
	}
	return out
}

func (m *Manager) Handle(ctx context.Context, owner string, req *pb.PluginRequest) (*pb.Envelope, error) {
	if owner == "" || len(owner) > 128 || !protocol.ValidPluginRequest(req) {
		return nil, protocol.Errorf(protocol.CodeInvalid, "invalid plugin request")
	}
	ctx, cancel := context.WithTimeout(ctx, 50*time.Second)
	defer cancel()
	reply := &pb.PluginReply{}
	var err error
	switch action := req.GetAction().(type) {
	case *pb.PluginRequest_Available:
		source := action.Available.GetSource()
		var sources []pluginstore.Source
		sources, err = m.store.Sources()
		if err != nil {
			break
		}
		if !slices.ContainsFunc(sources, func(s pluginstore.Source) bool { return s.Name == source }) {
			return nil, protocol.Errorf(protocol.CodeNotFound, "plugin source was not found")
		}
		var candidates []pluginstore.Candidate
		candidates, err = m.store.Available(ctx, sources, source)
		if err != nil {
			break
		}
		available := &pb.PluginAvailable{}
		for _, c := range candidates {
			item := pluginManifest(c.Manifest, c.Source, c.Commit)
			item.Description = c.Description
			available.Plugins = append(available.Plugins, item)
		}
		reply.Result = &pb.PluginReply_Available{Available: available}
	case *pb.PluginRequest_Install:
		a := action.Install
		return m.change(ctx, pluginChoice{owner, "install", a.GetPluginId(), a.GetSource()}, a.GetConfirmationToken())
	case *pb.PluginRequest_Upgrade:
		a := action.Upgrade
		return m.change(ctx, pluginChoice{owner, "upgrade", a.GetPluginId(), ""}, a.GetConfirmationToken())
	case *pb.PluginRequest_Remove:
		err = m.store.Remove(action.Remove.GetPluginId(), action.Remove.GetPurge())
		m.refresh() // removal can become visible before deferred cleanup fails
	case *pb.PluginRequest_SetConfig:
		a := action.SetConfig
		err = m.store.SetConfig(a.GetPluginId(), a.GetName(), a.GetValue())
	case *pb.PluginRequest_SetSecret:
		a := action.SetSecret
		err = m.store.SetSecret(a.GetPluginId(), a.GetName(), bytes.NewReader(a.GetValue()))
		reply.Result = &pb.PluginReply_SecretStatus{SecretStatus: &pb.PluginSecretStatus{Set: true}}
	case *pb.PluginRequest_AddSource:
		a := action.AddSource.GetSource()
		src := pluginstore.Source{Name: a.GetName(), Kind: a.GetKind(), URL: a.GetUrl(), Path: a.GetPath(),
			Ref: a.GetRef(), Trust: a.GetTrust(), Commits: a.GetCommits()}
		if _, err := src.Validated(); err != nil {
			return nil, protocol.Errorf(protocol.CodeInvalid, "invalid plugin source")
		}
		err = m.store.AddSource(src)
	case *pb.PluginRequest_RemoveSource:
		err = m.store.RemoveSource(action.RemoveSource.GetSource())
	default:
		return nil, protocol.Errorf(protocol.CodeUnsupported, "unsupported machine plugin request")
	}
	if err != nil {
		return nil, pluginStoreError(err)
	}
	if req.GetAvailable() == nil {
		m.refresh()
	}
	if proto.Size(reply) > protocol.MaxPluginStateBytes {
		return nil, protocol.Errorf(protocol.CodeTooLarge, "plugin reply exceeds the catalog size limit")
	}
	return pluginReply(reply), nil
}

var errPluginPreview = errors.New("plugin activation paused for confirmation")

func (m *Manager) change(ctx context.Context, choice pluginChoice, token string) (*pb.Envelope, error) {
	var pending pluginPending
	if token != "" {
		var err error
		pending, err = m.takeToken(token, choice)
		if err != nil {
			return nil, err
		}
	}
	var approval *pb.PluginApproval
	review := func(c pluginstore.Change, required bool) error {
		basis := pluginBasis{source: c.Source, commit: c.Commit, policy: c.SourcePolicy,
			manifest: c.ManifestHash, contents: c.PackageHash}
		if c.Before != nil {
			basis.before = c.Before.Revision
		}
		if token != "" {
			if !m.now().Before(pending.expires) {
				return protocol.Errorf(protocol.CodeExpired, "plugin confirmation expired")
			}
			if pending.basis != basis {
				return protocol.Errorf(protocol.CodePromptChanged, "plugin change no longer matches the preview")
			}
			return nil
		}
		if !required {
			return nil
		}
		var err error
		approval, err = m.issueToken(choice, basis, c)
		if err != nil {
			return err
		}
		return errPluginPreview
	}
	var err error
	if choice.operation == "install" {
		_, err = m.store.InstallWithReview(ctx, choice.id, choice.source, review)
	} else {
		_, err = m.store.UpgradeWithReview(ctx, choice.id, review)
	}
	if errors.Is(err, errPluginPreview) {
		return pluginReply(&pb.PluginReply{Result: &pb.PluginReply_Approval{Approval: approval}}), nil
	}
	if err != nil {
		return nil, pluginStoreError(err)
	}
	m.refresh()
	return pluginReply(&pb.PluginReply{}), nil
}

func (m *Manager) issueToken(choice pluginChoice, basis pluginBasis, c pluginstore.Change) (*pb.PluginApproval, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	now := m.now()
	for key, value := range m.pending {
		if !now.Before(value.expires) {
			delete(m.pending, key)
		}
	}
	if len(m.pending) >= maxPluginApprovals {
		return nil, protocol.Errorf(protocol.CodeRateLimited, "too many pending plugin confirmations")
	}
	approval := &pb.PluginApproval{Token: rand.Text(), ExpiresAtMs: now.Add(ApprovalTTL).UnixMilli(),
		Before: installedManifest(c.Before), After: pluginManifest(c.Manifest, c.Source, c.Commit),
		ManifestSha256: c.ManifestHash, PackageSha256: c.PackageHash}
	if proto.Size(approval) > protocol.MaxPluginStateBytes {
		return nil, protocol.Errorf(protocol.CodeTooLarge, "plugin approval exceeds the size limit")
	}
	m.pending[approval.Token] = pluginPending{choice: choice, basis: basis, expires: now.Add(ApprovalTTL)}
	return approval, nil
}

func (m *Manager) takeToken(token string, choice pluginChoice) (pluginPending, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	p, ok := m.pending[token]
	if !ok || !m.now().Before(p.expires) {
		delete(m.pending, token)
		return pluginPending{}, protocol.Errorf(protocol.CodeExpired, "plugin confirmation expired or already used")
	}
	if p.choice != choice {
		return pluginPending{}, protocol.Errorf(protocol.CodePromptChanged, "plugin confirmation belongs to another change")
	}
	delete(m.pending, token)
	return p, nil
}

func pluginReply(reply *pb.PluginReply) *pb.Envelope {
	return &pb.Envelope{Body: &pb.Envelope_PluginReply{PluginReply: reply}}
}

func pluginStoreError(err error) error {
	if protocol.CodeOf(err) != "" {
		return err
	}
	if errors.Is(err, fs.ErrNotExist) {
		return protocol.Errorf(protocol.CodeNotFound, "plugin, source or setting was not found")
	}
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
		return protocol.Errorf(protocol.CodeEnvOffline, "machine plugin operation timed out")
	}
	return protocol.Errorf(protocol.CodeRefused, "machine refused the plugin operation")
}
