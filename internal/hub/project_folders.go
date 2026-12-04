package hub

import (
	"context"
	"net/url"
	"path"
	"strings"
	"unicode/utf8"

	"google.golang.org/protobuf/proto"

	"github.com/YukiagoTpf/bonfire/internal/protocol"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

// Directory comparisons must use the environment's paths even on a Linux hub.
type projectDir struct {
	machine, env, path string
}

func directoryPath(dir string) string {
	if !validProjectRoot(dir) {
		return ""
	}
	if windowsDrive(dir) {
		slash := strings.ToLower(strings.ReplaceAll(dir, `\`, "/"))
		return slash[:2] + strings.TrimSuffix(path.Clean(slash[2:]), "/")
	}
	if uncPath(dir) {
		slash := strings.ToLower(strings.ReplaceAll(dir[2:], `\`, "/"))
		server, rest, _ := strings.Cut(slash, "/")
		share, tail, _ := strings.Cut(rest, "/")
		if server == "" || share == "" {
			return ""
		}
		return "//" + server + "/" + share + strings.TrimSuffix(path.Clean("/"+tail), "/")
	}
	return path.Clean(dir)
}

func containsDir(root, dir string) bool {
	if root == "" || dir == "" || strings.HasPrefix(root, "//") != strings.HasPrefix(dir, "//") {
		return false
	}
	return root == dir || strings.HasPrefix(dir, strings.TrimSuffix(root, "/")+"/")
}

func projectFolderName(dir string) string {
	if windowsDrive(dir) || uncPath(dir) {
		dir = strings.ReplaceAll(dir, `\`, "/")
	}
	return clipTo(path.Base(dir), 128)
}

func locationKey(loc *pb.ProjectLocation) string {
	return "dir:" + loc.MachineId + ":" + loc.EnvId + ":" + loc.Dir
}

type directoryIndex[T any] map[projectDir]T

type projectDirs = directoryIndex[string]

func place(loc *pb.ProjectLocation) projectDir {
	return projectDir{loc.GetMachineId(), loc.GetEnvId(), directoryPath(loc.GetDir())}
}

func (dirs directoryIndex[T]) deepest(machine, env, dir string) T {
	p := projectDir{machine, env, directoryPath(dir)}
	for p.path != "" {
		if value, ok := dirs[p]; ok {
			return value
		}
		i := strings.LastIndexByte(p.path, '/')
		if i < 0 || p.path == "/" || (i < 2 && strings.HasPrefix(p.path, "//")) {
			break
		}
		p.path = p.path[:max(1, i)]
	}
	var zero T
	return zero
}

// The remote is display metadata. A missing or local Git identity has none.
func projectRemote(machine, key string) (string, error) {
	if key == "" {
		return "", nil
	}
	if len(key) > maxProjectPath+len("local::")+len(machine) || !utf8.ValidString(key) || strings.TrimSpace(key) != key || strings.ContainsAny(key, "\x00\r\n") {
		return "", invalidf("invalid repository key")
	}
	if strings.HasPrefix(key, "local:") {
		prefix := "local:" + machine + ":"
		if !strings.HasPrefix(key, prefix) || !validProjectRoot(strings.TrimPrefix(key, prefix)) {
			return "", invalidf("invalid local repository key")
		}
		return "", nil
	}
	if len(key) > 1024 {
		return "", invalidf("invalid remote repository key")
	}
	u, err := url.Parse("https://" + key)
	if err != nil || u.Hostname() == "" || u.User != nil || u.Path == "" || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || strings.ContainsAny(key, `\#`) {
		return "", invalidf("invalid remote repository key")
	}
	return key, nil
}

func (c *clientConn) projectFolderRequest(ctx context.Context, machine, env string, req *pb.Envelope) (*pb.Envelope, error) {
	if c.dev.Role != pb.DeviceRole_DEVICE_ROLE_OWNER {
		return nil, forbiddenf("only owners may browse or add project folders")
	}
	if !c.addProject.Load() {
		return nil, protocol.Errorf(protocol.CodeUnsupported, "add_project capability is required")
	}
	if !validID(machine) || !validID(env) {
		return nil, invalidf("invalid project environment")
	}
	h := c.hub
	h.mu.Lock()
	d := h.daemons[machine]
	online := h.envOnlineLocked(machine, env)
	capable := d != nil && d.link == nil && protocol.HasCap(d.caps, protocol.CapAddProject) && protocol.HasCap(h.envs[machine+"/"+env].GetCaps(), protocol.EnvCapFolders)
	h.mu.Unlock()
	if !online {
		return nil, protocol.Errorf(protocol.CodeEnvOffline, "the environment is offline")
	}
	if !capable {
		return nil, protocol.Errorf(protocol.CodeUnsupported, "the environment does not support project folders")
	}
	wire := &pb.Envelope{Body: req.Body}
	if add := req.GetAddProject(); add != nil {
		wire.Body = &pb.Envelope_CheckFolder{CheckFolder: &pb.CheckFolder{EnvId: env, Dir: add.Dir}}
	}
	ctx, cancel := context.WithTimeout(ctx, callTimeout)
	defer cancel()
	reply, err := d.callCtx(ctx, wire)
	if err != nil {
		return nil, err
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.daemons[machine] != d || !h.envOnlineLocked(machine, env) {
		return nil, protocol.Errorf(protocol.CodeEnvOffline, "the environment disconnected")
	}
	if req.GetBrowseFolders() != nil {
		list := reply.GetFolderList()
		if list == nil || len(list.Folders) > 200 {
			return nil, protocol.Errorf(protocol.CodeInternal, "invalid folder listing from machine")
		}
		for _, f := range list.Folders {
			if f == nil {
				return nil, protocol.Errorf(protocol.CodeInternal, "missing folder entry")
			}
			f.ProjectId = h.ledger.dirs[projectDir{machine, env, directoryPath(f.Path)}]
		}
		return &pb.Envelope{Body: &pb.Envelope_FolderList{FolderList: list}}, nil
	}
	if reply.GetFolderCheck() == nil {
		return nil, protocol.Errorf(protocol.CodeInternal, "machine sent no folder check")
	}
	p, err := h.addProjectLocked(machine, env, reply.GetFolderCheck())
	return wrap(&pb.Envelope{Body: &pb.Envelope_Project{Project: proto.CloneOf(p)}}, err)
}

func (h *Hub) addProjectLocked(machine, env string, check *pb.FolderCheck) (*pb.Project, error) {
	loc := &pb.ProjectLocation{MachineId: machine, EnvId: env, Dir: check.GetDir()}
	at := place(loc)
	if at.path == "" {
		return nil, invalidf("invalid checked folder")
	}
	if root := check.GetRepoRoot(); root != "" && !validProjectRoot(root) {
		return nil, invalidf("invalid checkout root")
	}
	remote, err := projectRemote(machine, check.GetRepoKey())
	if err != nil {
		return nil, err
	}
	if existing := h.ledger.projects[h.ledger.dirs[at]]; existing != nil {
		return existing, nil
	}
	p := &pb.Project{Id: ledgerID(), Name: projectFolderName(loc.Dir), Keys: []string{locationKey(loc)}, Locations: []*pb.ProjectLocation{loc}, Remote: remote, CreatedAtMs: h.now().UnixMilli()}
	h.ledger.dirs[at] = p.Id // Include the new root while assigning under h.mu.
	changes := []proto.Message{p}
	var attached []*pb.SessionSummary
	for _, s := range h.sessions {
		sum := s.sum
		if sum.Role == fireKeeperRole || s.teamHint == fireKeeperRole || sum.Ref.MachineId != machine || sum.Ref.EnvId != env || h.ledger.dirs.deepest(machine, env, sum.Cwd) != p.Id {
			continue
		}
		copy := proto.CloneOf(sum)
		copy.ProjectId = p.Id
		attached = append(attached, copy)
		changes = append(changes, copy)
	}
	if err := h.publishWithLocked(changes, nil, nil); err != nil {
		delete(h.ledger.dirs, at)
		return nil, err
	}
	h.ledger.retainProject(p)
	for _, s := range attached {
		h.sessions[sessionKey(s.Ref)].sum = s
	}
	return p, nil
}
