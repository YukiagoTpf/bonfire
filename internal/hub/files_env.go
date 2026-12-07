package hub

// A project belongs to a machine and a filesystem, not to one environment
// (docs/ledger.md §2): a herdr environment and the headless runtime beside
// it see the same folders. The hub works with the environment whose
// filesystem an environment shares ("files env"), and starts what clients
// and teams ask for in the runtime environment beside it.

import (
	"slices"
	"strings"

	"github.com/YukiagoTpf/bonfire/internal/protocol"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

// The hub records that it folded projects by filesystem under this marker.
const (
	filesMergeMarker = "project_files_env_merge"
	filesMergedV1    = "merged1"
)

// herdrHostKind is EnvInfo.host_kind of a terminal environment. An older
// daemon reports none; it has no runtime environment either.
const herdrHostKind = "herdr"

// pluginHostKind is EnvInfo.host_kind of a plugin's environment: it serves
// its own platform, not this machine's filesystem.
const pluginHostKind = "plugin"

// filesEnv is the environment whose filesystem env shares on a machine:
// itself, unless it names the herdr environment it runs beside. A daemon
// that does not report files_env_id has its "runtime" beside "native".
func filesEnv(envs map[string]*pb.Env, machine, env string) string {
	if env == "" {
		return env
	}
	e := envs[machine+"/"+env]
	if e == nil {
		return env
	}
	if f := e.GetFilesEnvId(); f != "" && f != env && envs[machine+"/"+f] != nil {
		return f
	}
	if env == "runtime" && envs[machine+"/native"] != nil {
		return "native"
	}
	return env
}

// filesEnvLocked is filesEnv for the hub's environments.
func (h *Hub) filesEnvLocked(machine, env string) string {
	return filesEnv(h.envs, machine, env)
}

// placeLocked is where a project location sits: its folder on the
// filesystem its environment shares.
func (h *Hub) placeLocked(loc *pb.ProjectLocation) projectDir {
	return projectDir{loc.GetMachineId(), h.filesEnvLocked(loc.GetMachineId(), loc.GetEnvId()), directoryPath(loc.GetDir())}
}

// deepestLocked is the project whose root contains dir on the filesystem
// env shares, "" when none does.
func (h *Hub) deepestLocked(machine, env, dir string) string {
	return h.ledger.dirs.deepest(machine, h.filesEnvLocked(machine, env), dir)
}

// canonicalLocation is loc with the environment whose filesystem it sits
// on, as new projects record it.
func (h *Hub) canonicalLocation(loc *pb.ProjectLocation) *pb.ProjectLocation {
	return &pb.ProjectLocation{MachineId: loc.GetMachineId(), EnvId: h.filesEnvLocked(loc.GetMachineId(), loc.GetEnvId()), Dir: loc.GetDir()}
}

func (h *Hub) retainProject(l *projectIndex, p *pb.Project) {
	l.projects[p.Id] = p
	for _, loc := range p.Locations {
		l.dirs[h.placeLocked(loc)] = p.Id
	}
}

func (h *Hub) forgetProject(l *projectIndex, p *pb.Project) {
	delete(l.projects, p.Id)
	for _, loc := range p.Locations {
		if at := h.placeLocked(loc); l.dirs[at] == p.Id {
			delete(l.dirs, at)
		}
	}
}

func (h *Hub) projectAtLocked(l *projectIndex, at projectDir) *pb.Project {
	return l.projects[l.dirs[at]]
}

// runtimeEnvLocked is the headless runtime environment sharing a machine's
// filesystem, "" when the machine has none. An environment the connected
// daemon no longer reports (it is offline, `[runtime]` was turned off) is
// none; one that is merely asleep still is.
func (h *Hub) runtimeEnvLocked(machine, files string) string {
	var ids []string
	for _, e := range h.envs {
		if e.MachineId == machine && e.GetHostKind() == runtimeHostKind && e.Status != pb.EnvStatus_ENV_STATUS_OFFLINE &&
			h.filesEnvLocked(machine, e.EnvId) == files {
			ids = append(ids, e.EnvId)
		}
	}
	slices.Sort(ids)
	if len(ids) == 0 {
		return ""
	}
	return ids[0]
}

// errNoRuntime: a machine without a headless runtime environment starts
// nothing for a client or a team, and never falls back to herdr.
func errNoRuntime() error {
	return protocol.Errorf(protocol.CodeUnsupported, "这台电脑没有开启无界面运行时环境，无法从这里启动。请在那台电脑上把 bonfire 升级到最新版，并确认 ~/.bonfire/config.toml 的 [runtime] 没有写 enabled = false，然后重启 bonfire。")
}

// routeStartLocked points a start at the runtime environment sharing its
// filesystem: what a client or a team starts runs headless, and herdr only
// hosts what the user opened in a terminal. An environment that is not a
// herdr one (a runtime, a plugin) is left alone, and so is a machine behind
// a hub link, whose own hub routes it.
func (h *Hub) routeStartLocked(m *pb.StartSession) error {
	e := h.envs[m.MachineId+"/"+m.EnvId]
	if e == nil || (e.GetHostKind() != herdrHostKind && e.GetHostKind() != "") {
		return nil
	}
	if d := h.daemons[m.MachineId]; d == nil || d.link != nil {
		return nil
	}
	if rt := h.runtimeEnvLocked(m.MachineId, h.filesEnvLocked(m.MachineId, m.EnvId)); rt != "" {
		m.EnvId = rt
		return nil
	}
	return errNoRuntime()
}

// routeListLocked is routeStartLocked for the launchers and models a
// client asks an environment about before it starts a session there: it
// gets those of the runtime environment the session will run in. Without
// a runtime environment the asked one answers.
func (h *Hub) routeListLocked(machine, env string) string {
	m := &pb.StartSession{MachineId: machine, EnvId: env}
	if h.routeStartLocked(m) != nil {
		return env
	}
	return m.EnvId
}

// sessionOnFilesLocked finds a session by id on any environment sharing
// the filesystem of env (the exact one first).
func (h *Hub) sessionOnFilesLocked(machine, env, id string) *session {
	if s := h.sessions[sessionKey(&pb.SessionRef{MachineId: machine, EnvId: env, SessionId: id})]; s != nil {
		return s
	}
	files := h.filesEnvLocked(machine, env)
	for _, e := range h.envs {
		if e.MachineId != machine || e.EnvId == env || h.filesEnvLocked(machine, e.EnvId) != files {
			continue
		}
		if s := h.sessions[sessionKey(&pb.SessionRef{MachineId: machine, EnvId: e.EnvId, SessionId: id})]; s != nil {
			return s
		}
	}
	return nil
}

// runningElsewhereLocked is the session a resume names when it still runs
// on another environment of the same filesystem. The hub answers with it
// rather than start a second agent on the same conversation in the runtime
// environment.
func (h *Hub) runningElsewhereLocked(m *pb.StartSession) *pb.SessionSummary {
	id := m.GetResumeAgentSessionId()
	if id == "" || !validID(id) {
		return nil
	}
	files := h.filesEnvLocked(m.MachineId, m.EnvId)
	for _, s := range h.sessions {
		ref := s.sum.GetRef()
		if ref.GetMachineId() != m.MachineId || ref.GetEnvId() == m.EnvId || !running(s.sum) ||
			h.filesEnvLocked(m.MachineId, ref.GetEnvId()) != files {
			continue
		}
		_, native, _ := strings.Cut(ref.GetSessionId(), ":")
		if ref.GetSessionId() == id || native == id {
			return s.sum
		}
	}
	return nil
}
