package protocol

import (
	"bytes"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

const MaxPluginStateBytes = 1 << 20
const MaxPluginSecretBytes = 64 << 10
const HubPluginApprovalWait = 2 * time.Minute
const HubPluginCallTimeout = 30 * time.Second

var pluginIDPattern = regexp.MustCompile("^[a-z0-9][a-z0-9-]{0,31}$")
var pluginSettingPattern = regexp.MustCompile("^[A-Za-z_][A-Za-z0-9_]{0,63}$")
var pluginTokenPattern = regexp.MustCompile("^[A-Z2-7]{26}$")

func ValidPluginID(id string) bool { return pluginIDPattern.MatchString(id) }

func ValidPluginRequest(req *pb.PluginRequest) bool {
	if req.GetHub() == (req.GetMachineId() != "") || len(req.GetMachineId()) > 128 {
		return false
	}
	validToken := func(token string) bool { return token == "" || pluginTokenPattern.MatchString(token) }
	switch a := req.GetAction().(type) {
	case *pb.PluginRequest_State:
		return a.State != nil
	case *pb.PluginRequest_Available:
		return ValidPluginID(a.Available.GetSource())
	case *pb.PluginRequest_Install:
		return ValidPluginID(a.Install.GetPluginId()) && ValidPluginID(a.Install.GetSource()) &&
			validToken(a.Install.GetConfirmationToken())
	case *pb.PluginRequest_Upgrade:
		return ValidPluginID(a.Upgrade.GetPluginId()) && validToken(a.Upgrade.GetConfirmationToken())
	case *pb.PluginRequest_Remove:
		return ValidPluginID(a.Remove.GetPluginId())
	case *pb.PluginRequest_SetConfig:
		return ValidPluginID(a.SetConfig.GetPluginId()) && pluginSettingPattern.MatchString(a.SetConfig.GetName()) &&
			len(a.SetConfig.GetValue()) <= 16<<10
	case *pb.PluginRequest_SetSecret:
		v := a.SetSecret.GetValue()
		return ValidPluginID(a.SetSecret.GetPluginId()) && pluginSettingPattern.MatchString(a.SetSecret.GetName()) &&
			len(v) > 0 && len(v) <= MaxPluginSecretBytes && utf8.Valid(v) && bytes.IndexByte(v, 0) < 0
	case *pb.PluginRequest_AddSource:
		s := a.AddSource.GetSource()
		if !ValidPluginID(s.GetName()) || len(s.GetKind()) > 16 || len(s.GetTrust()) > 16 || len(s.GetRef()) > 255 ||
			len(s.GetUrl()) > 4096 || len(s.GetPath()) > 4096 || len(s.GetCommits()) > 256 {
			return false
		}
		for _, c := range s.GetCommits() {
			if len(c) != 40 && len(c) != 64 {
				return false
			}
		}
		return true
	case *pb.PluginRequest_RemoveSource:
		return ValidPluginID(a.RemoveSource.GetSource())
	}
	return false
}

func ValidHubToolCall(plugin, command string, args []string) bool {
	if !ValidPluginID(plugin) || !ValidPluginID(command) || len(args) > 64 {
		return false
	}
	size := 0
	for _, arg := range args {
		size += len(arg)
		if size > 16<<10 || !utf8.ValidString(arg) || strings.ContainsRune(arg, 0) {
			return false
		}
	}
	return true
}

func PluginRole(role pb.SessionRole) string {
	switch role {
	case pb.SessionRole_SESSION_ROLE_FIRE_KEEPER:
		return "fire_keeper"
	case pb.SessionRole_SESSION_ROLE_KEEPER:
		return "keeper"
	case pb.SessionRole_SESSION_ROLE_LEADER:
		return "leader"
	case pb.SessionRole_SESSION_ROLE_WORKER:
		return "worker"
	case pb.SessionRole_SESSION_ROLE_UNSPECIFIED:
		return "solo"
	default:
		return ""
	}
}
