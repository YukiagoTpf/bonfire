package daemon

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/agent"
	"github.com/YukiagoTpf/bonfire/internal/agent/agy"
	"github.com/YukiagoTpf/bonfire/internal/agent/claude"
	"github.com/YukiagoTpf/bonfire/internal/agent/codex"
	"github.com/YukiagoTpf/bonfire/internal/agent/pi"
	"github.com/YukiagoTpf/bonfire/internal/folders"
	"github.com/YukiagoTpf/bonfire/internal/host/herdr"
	"github.com/YukiagoTpf/bonfire/internal/protocol"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
	"github.com/YukiagoTpf/bonfire/internal/repogit"
)

const localRetries = 15

// stack is one environment's machinery: its herdr, its cards and dialogs,
// what clients may do there and its terminal streams. The hub's requests
// for the environment end up here, whether it runs in this process or, for
// WSL, in a bonfire inside the distribution (docs/protocol.md §11.4).
type stack struct {
	env      *Env
	ix       *Interactions
	dialogs  *ScreenDialogs
	asks     *AskCards
	actions  *Actions
	terms    *Terminals
	tunnels  *Tunnels
	live     *LiveTails
	usage    *Usage
	local    *LocalServer
	files    *Files
	emojis   *Emojis
	faces    *RepoFaces
	digests  *Digests
	ledger   *repogit.Tracker
	folders  folders.Browser
	herdrLog string
}

// buildStack sets up an environment on this computer: id names it to the
// hub, home holds its socket and state.
func buildStack(id, home string, cfg *Config, log *slog.Logger) (*stack, error) {
	sock := cfg.HerdrSocket
	var err error
	if sock == "" {
		if sock, err = herdr.DefaultSocketPath(); err != nil {
			return nil, err
		}
	}
	claudeDir, err := claude.ConfigDir()
	if err != nil {
		return nil, err
	}
	codexHome, err := codex.Home()
	if err != nil {
		return nil, err
	}
	piSessions, err := pi.SessionsDir()
	if err != nil {
		return nil, err
	}
	piDir, err := pi.AgentDir()
	if err != nil {
		return nil, err
	}
	agyBrain, err := agy.BrainDir()
	if err != nil {
		return nil, err
	}
	adapters := []agent.Adapter{
		&claude.Adapter{ConfigDir: claudeDir},
		&codex.Adapter{Home: codexHome},
		&pi.Adapter{SessionsDir: piSessions, Dir: piDir, WindowsKeys: pi.WindowsKeys()},
		&agy.Adapter{BrainDir: agyBrain},
	}

	exe, err := os.Executable()
	if err != nil {
		return nil, err
	}
	hookCmd := hookCommand(runtime.GOOS, exe) + " hook"

	hc := herdr.New(sock)
	s := &stack{env: NewEnv(id, NewHerdrHost(hc), adapters, log), files: NewFiles(home)}
	s.env.stallMinutes = cfg.Stall.Minutes
	s.ledger = repogit.NewTracker(filepath.Join(home, "ledger-git.json"), log)
	s.env.files = s.files
	s.env.KeepLaunches(filepath.Join(home, "launched-panes.json"))
	s.ix = NewInteractions(s.env, adapters, log)
	s.actions = NewActions(s.env, cfg, adapters, home, hookCmd, log)
	s.herdrLog = filepath.Join(home, herdrLogName)
	s.actions.starter = newHerdrStarter(cfg, hc, s.env, s.herdrLog)
	s.ix.knownLaunch = s.actions.knownLaunch
	s.dialogs = NewScreenDialogs(s.env, s.ix, s.actions, log)
	s.asks = NewAskCards(s.env, s.actions, log)
	s.actions.pendingCard = s.pendingCardForSession
	s.live = NewLiveTails(s.env, log)
	s.usage = NewUsage(s.env, s.live, adapters, log)
	s.tunnels = NewTunnels(cfg.Policy.DisablePortForward, log)
	if cfg.Avatars.PickingEmoji() {
		if bin, err := findClaude(); err != nil {
			log.Info("task emoji are off", "err", err)
		} else {
			picker := &ClaudeEmojiPicker{Path: bin, Dir: filepath.Join(home, "run", "emoji")}
			s.emojis = NewEmojis(picker, filepath.Join(home, "emoji.json"), log)
			s.emojis.onPick = s.env.Kick
			s.env.emojis = s.emojis
		}
	}
	if cfg.Digest.Digesting() {
		if bin, err := findClaude(); err != nil {
			log.Info("turn digests are off", "err", err)
		} else {
			asker := &ClaudeDigestAsker{Path: bin, Dir: filepath.Join(home, "run", "digest")}
			s.digests = NewDigests(asker, filepath.Join(home, "digest.json"), log)
			s.digests.onDigest = s.env.Kick
			s.env.digests = s.digests
		}
	}
	if cfg.Avatars.FindingRepoAvatars() {
		s.faces = NewRepoFaces(s.files, filepath.Join(home, "repo-faces.json"), log)
		s.faces.onFace = s.env.Kick
		s.env.faces = s.faces
	}
	herdrBin := cfg.HerdrPath
	if herdrBin == "" {
		if herdrBin, err = herdr.FindBinary(); err != nil {
			log.Warn("terminal streams are off", "err", err)
		}
	}
	s.terms = NewTerminals(s.env, hc, herdrBin, cfg.HerdrSocket, func(ctx context.Context, sid string) (string, error) {
		paneID, _, _, err := s.actions.resolvePane(ctx, sid, "", true)
		return paneID, err
	}, log)
	s.env.onReconcile = s.terms.wake
	// A daemon being replaced may hold the socket a moment longer.
	for try := 0; ; try++ {
		if s.local, err = ListenLocal(SocketPath(home), s.ix, log); err == nil {
			break
		}
		if try == localRetries {
			return nil, fmt.Errorf("daemon socket: %w", err)
		}
		log.Warn("daemon socket busy; retrying", "err", err)
		time.Sleep(time.Second)
	}
	s.local.warp = s.actions.Warp
	s.local.team = s.actions.Team
	s.local.tool = s.actions.PluginTool
	log.Info("environment ready", "env", id, "herdr", sock)
	return s, nil
}

// runNative also tries to start herdr at daemon boot. A stdio environment
// only starts it on demand so following WSL cannot keep a distro awake.
func (s *stack) runNative(ctx context.Context) {
	s.run(ctx)
	if s.actions.starter != nil {
		go func() {
			if err := s.actions.starter.Ensure(ctx); err != nil && ctx.Err() == nil {
				s.env.log.Info("herdr is unavailable", "err", err)
			}
		}()
	}
}

// run follows herdr and serves hooks until ctx ends.
func (s *stack) run(ctx context.Context) {
	if s.actions.starter != nil {
		s.actions.starter.life = ctx
		go maintainHerdrLog(ctx, s.herdrLog)
	}
	go s.env.Run(ctx)
	go s.dialogs.Run(ctx)
	if s.asks != nil {
		go s.asks.Run(ctx)
	}
	go s.live.Run(ctx)
	go s.files.Run(ctx)
	if s.emojis != nil {
		go s.emojis.Run(ctx)
	}
	if s.digests != nil {
		go s.digests.Run(ctx)
	}
	if s.faces != nil {
		go s.faces.Run(ctx)
	}
	if s.usage != nil {
		go s.usage.Run(ctx)
	}
	if s.terms != nil {
		go s.terms.Run(ctx)
	}
	if s.local != nil {
		go s.local.Serve(ctx)
	}
}

// ID returns this stack's environment id.
func (s *stack) ID() string {
	if s.env == nil {
		return ""
	}
	return s.env.ID
}

// Info describes the environment for the hello.
func (s *stack) Info() *pb.EnvInfo {
	info := s.env.Info()
	info.Launchers = s.actions.ListLaunchers().GetLaunchers()
	return info
}

// Capabilities reports handshake capabilities provided by this stack.
func (s *stack) Capabilities() []string {
	caps := []string{protocol.CapAddProject, protocol.CapStall}
	if s.ledger != nil {
		caps = append(caps, protocol.CapLedger, protocol.CapLedgerSync)
	}
	if s.terms != nil {
		caps = append(caps, protocol.CapTerminal)
	}
	if s.tunnels != nil {
		caps = append(caps, protocol.CapTunnel)
	}
	return caps
}

// OwnsInteraction reports whether any pending card in this stack matches id.
func (s *stack) OwnsInteraction(id string) bool {
	if s.ix != nil && s.ix.Pending(id) {
		return true
	}
	if s.dialogs != nil && s.dialogs.Pending(id) {
		return true
	}
	if s.asks != nil && s.asks.Pending(id) {
		return true
	}
	return false
}

func (s *stack) pendingCardForSession(sid string) bool {
	return s.dialogs.pendingForSession(sid) || s.asks.pendingForSession(sid)
}

// Attach starts reporting to the hub (or the parent daemon), from the
// hub's cursors.
func (s *stack) Attach(ctx context.Context, up Uplink, cursors []*pb.ItemCursor) error {
	if err := s.env.Attach(ctx, up, cursors); err != nil {
		return err
	}
	s.ix.SetUplink(ctx, up)
	s.dialogs.SetUplink(ctx, up)
	if s.asks != nil {
		s.asks.SetUplink(ctx, up)
	}
	s.live.SetUplink(up)
	if s.usage != nil {
		s.usage.SetUplink(up)
	}
	if s.terms != nil {
		s.terms.SetUplink(up)
	}
	if s.tunnels != nil {
		s.tunnels.SetUplink(up)
	}
	return nil
}

// Detach stops reporting to the hub.
func (s *stack) Detach(ctx context.Context) {
	if s.terms != nil {
		s.terms.SetUplink(nil)
	}
	if s.tunnels != nil {
		s.tunnels.SetUplink(nil)
	}
	s.live.SetUplink(nil)
	if s.usage != nil {
		s.usage.SetUplink(nil)
	}
	if s.asks != nil {
		s.asks.SetUplink(ctx, nil)
	}
	s.dialogs.SetUplink(ctx, nil)
	s.ix.SetUplink(ctx, nil)
	s.env.Detach(ctx)
}

// HandleRequest carries out the hub's requests (docs/protocol.md §11).
func (s *stack) HandleRequest(ctx context.Context, req *pb.Envelope) (*pb.Envelope, error) {
	switch b := req.Body.(type) {
	case *pb.Envelope_BrowseFolders:
		r, err := s.folders.Browse(ctx, b.BrowseFolders, s.actions.cfg.Policy.AllowedDirs, s.env.folderSources)
		return wrap(&pb.Envelope{Body: &pb.Envelope_FolderList{FolderList: r}}, err)
	case *pb.Envelope_CheckFolder:
		s.env.mu.Lock()
		machine := folders.MachineID(s.env.uplink)
		s.env.mu.Unlock()
		r, err := s.folders.Check(ctx, b.CheckFolder.GetDir(), s.actions.cfg.Policy.AllowedDirs, machine)
		if err == nil {
			s.ledger.WatchCheckout(s.ID(), r.RepoRoot, r.RepoKey)
		}
		return wrap(&pb.Envelope{Body: &pb.Envelope_FolderCheck{FolderCheck: r}}, err)
	case *pb.Envelope_StartSession:
		r, err := s.actions.StartSession(ctx, b.StartSession)
		return wrap(&pb.Envelope{Body: &pb.Envelope_SessionSummary{SessionSummary: r}}, err)
	case *pb.Envelope_SendMessage:
		r, err := s.actions.SendMessage(ctx, b.SendMessage)
		return wrap(&pb.Envelope{Body: &pb.Envelope_SendResult{SendResult: r}}, err)
	case *pb.Envelope_SendKeys:
		return nil, s.actions.SendKeys(ctx, b.SendKeys)
	case *pb.Envelope_Rewind:
		r, err := s.actions.Rewind(ctx, b.Rewind)
		return wrap(&pb.Envelope{Body: &pb.Envelope_Rewound{Rewound: r}}, err)
	case *pb.Envelope_QueueAction:
		r, err := s.actions.QueueAction(ctx, b.QueueAction)
		return wrap(&pb.Envelope{Body: &pb.Envelope_QueueActionResult{QueueActionResult: r}}, err)
	case *pb.Envelope_StopBackgroundTask:
		return nil, s.actions.StopBackgroundTask(ctx, b.StopBackgroundTask)
	case *pb.Envelope_Interrupt:
		return nil, s.actions.Interrupt(ctx, b.Interrupt)
	case *pb.Envelope_SetSessionOptions:
		return nil, s.actions.SetSessionOptions(ctx, b.SetSessionOptions)
	case *pb.Envelope_Compact:
		return nil, s.actions.Compact(ctx, b.Compact)
	case *pb.Envelope_EndSession:
		return nil, s.actions.EndTeamSession(ctx, b.EndSession)
	case *pb.Envelope_FocusSession:
		return nil, s.actions.FocusSession(ctx, b.FocusSession)
	case *pb.Envelope_TunnelOpen:
		if s.tunnels == nil {
			return nil, protocol.Errorf(protocol.CodeUnsupported, "no port forwarding here")
		}
		return nil, s.tunnels.Open(ctx, b.TunnelOpen)
	case *pb.Envelope_ListModels:
		r, err := s.actions.ListModels(ctx, b.ListModels)
		return wrap(&pb.Envelope{Body: &pb.Envelope_ModelList{ModelList: r}}, err)
	case *pb.Envelope_ResolveInteraction:
		r := b.ResolveInteraction
		if s.ix.Pending(r.GetInteractionId()) {
			return nil, s.ix.Resolve(ctx, r.GetInteractionId(), r.GetResolution())
		}
		if handled, err := s.dialogs.Resolve(ctx, r.GetInteractionId(), r.GetResolution()); handled {
			return nil, err
		}
		if s.asks != nil {
			if handled, err := s.asks.Resolve(ctx, r.GetInteractionId(), r.GetResolution()); handled {
				return nil, err
			}
		}
		return nil, protocol.Errorf(protocol.CodeExpired, "interaction %s is gone", r.GetInteractionId())
	case *pb.Envelope_ReadScreen:
		r, err := s.actions.ReadScreen(ctx, b.ReadScreen)
		return wrap(&pb.Envelope{Body: &pb.Envelope_Screen{Screen: r}}, err)
	case *pb.Envelope_ListLaunchers:
		return &pb.Envelope{Body: &pb.Envelope_LauncherList{LauncherList: s.actions.ListLaunchers()}}, nil
	case *pb.Envelope_SourceItemsRequest:
		p, err := s.actions.SourceItems(b.SourceItemsRequest)
		return wrap(&pb.Envelope{Body: &pb.Envelope_SourceItemsPage{SourceItemsPage: p}}, err)
	case *pb.Envelope_PutFile:
		have, err := s.files.Put(b.PutFile)
		return wrap(&pb.Envelope{Body: &pb.Envelope_FileState{FileState: &pb.FileState{Have: have}}}, err)
	case *pb.Envelope_ListFiles:
		l, err := s.actions.ListFiles(ctx, b.ListFiles)
		return wrap(&pb.Envelope{Body: &pb.Envelope_FileList{FileList: l}}, err)
	case *pb.Envelope_ListChanges:
		l, err := s.actions.ListChanges(ctx, b.ListChanges)
		return wrap(&pb.Envelope{Body: &pb.Envelope_ChangeList{ChangeList: l}}, err)
	case *pb.Envelope_ListCommands:
		l, err := s.actions.ListCommands(b.ListCommands)
		return wrap(&pb.Envelope{Body: &pb.Envelope_CommandList{CommandList: l}}, err)
	case *pb.Envelope_FetchFile:
		att, err := s.actions.FetchFile(b.FetchFile)
		return wrap(&pb.Envelope{Body: &pb.Envelope_Attachment{Attachment: att}}, err)
	case *pb.Envelope_ReadBlob:
		p, err := s.files.Read(b.ReadBlob)
		return wrap(&pb.Envelope{Body: &pb.Envelope_BlobPart{BlobPart: p}}, err)
	case *pb.Envelope_SourceItemFull:
		it, err := s.actions.SourceItemFull(b.SourceItemFull)
		return wrap(&pb.Envelope{Body: &pb.Envelope_Item{Item: it}}, err)
	case *pb.Envelope_TerminalOpen:
		if s.terms == nil {
			return nil, protocol.Errorf(protocol.CodeUnsupported, "no terminal streams")
		}
		st, err := s.terms.Open(ctx, b.TerminalOpen)
		return wrap(&pb.Envelope{Body: &pb.Envelope_TerminalState{TerminalState: st}}, err)
	}
	return nil, protocol.Errorf(protocol.CodeUnsupported, "unsupported request")
}

// wrap returns the reply, or only the error if there is one.
func wrap(env *pb.Envelope, err error) (*pb.Envelope, error) {
	if err != nil {
		return nil, err
	}
	return env, nil
}

// HandleEvent applies the hub's events.
func (s *stack) HandleEvent(ctx context.Context, ev *pb.Envelope) {
	if ack := ev.GetItemsAck(); ack != nil {
		s.env.HandleItemsAck(ctx, ack)
		return
	}
	if w := ev.GetWatchLive(); w != nil {
		s.live.Watch(w)
		return
	}
	if s.tunnels != nil {
		switch b := ev.Body.(type) {
		case *pb.Envelope_TunnelData:
			s.tunnels.Data(b.TunnelData)
			return
		case *pb.Envelope_TunnelAck:
			s.tunnels.Ack(b.TunnelAck)
			return
		case *pb.Envelope_TunnelClose:
			s.tunnels.Close(b.TunnelClose)
			return
		}
	}
	if s.terms == nil {
		return
	}
	switch b := ev.Body.(type) {
	case *pb.Envelope_TerminalInput:
		s.terms.Input(b.TerminalInput)
	case *pb.Envelope_TerminalResize:
		s.terms.Resize(b.TerminalResize)
	case *pb.Envelope_TerminalScroll:
		s.terms.Scroll(b.TerminalScroll)
	case *pb.Envelope_TerminalClose:
		s.terms.requestClose(b.TerminalClose.GetSession().GetSessionId())
	case *pb.Envelope_TerminalKeepalive:
		s.terms.Keepalive(b.TerminalKeepalive.GetSessions())
	}
}
