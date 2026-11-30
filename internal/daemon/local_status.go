package daemon

import (
	"context"
	"encoding/json"
	"io"
	"time"

	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
	"github.com/YukiagoTpf/bonfire/internal/version"
)

// LocalStatus identifies the process answering on the local socket.
type LocalStatus struct {
	Version string            `json:"version"`
	Build   int64             `json:"build"`
	HubID   string            `json:"hub_id,omitempty"`
	Machine string            `json:"machine_id,omitempty"`
	HubURL  string            `json:"hub_url,omitempty"`
	Pin     string            `json:"pin,omitempty"`
	Agents  *LocalAgentCounts `json:"agents,omitempty"`
}

type LocalAgentCounts struct {
	Working int `json:"working"`
	Waiting int `json:"waiting"`
}

func (e *Env) localAgentCounts() LocalAgentCounts {
	e.mu.Lock()
	defer e.mu.Unlock()
	var counts LocalAgentCounts
	if e.hostUp {
		for _, session := range e.sessions {
			if !session.live {
				continue
			}
			switch hostStatus(session.status) {
			case pb.HostStatus_HOST_STATUS_WORKING:
				counts.Working++
			case pb.HostStatus_HOST_STATUS_BLOCKED:
				counts.Waiting++
			}
		}
	}
	return counts
}

func localIdentity(creds *Credentials) LocalStatus {
	s := LocalStatus{Version: version.Version, Build: version.BuildNumber()}
	if creds != nil {
		s.HubID, s.Machine = creds.HubID, creds.MachineID
		s.HubURL, s.Pin = creds.DesktopPairingAddress()
	}
	return s
}

// ProbeLocalStatus distinguishes a missing socket, an unresponsive socket
// and an older daemon that answers but cannot report its build or pairing.
func ProbeLocalStatus(ctx context.Context, home string) (status LocalStatus, connected bool, err error) {
	ctx, cancel := context.WithTimeout(ctx, 700*time.Millisecond)
	defer cancel()
	c, err := dialLocal(ctx, SocketPath(home))
	if err != nil {
		return status, false, err
	}
	defer c.Close()
	deadline, _ := ctx.Deadline()
	if err := c.SetDeadline(deadline); err != nil {
		return status, true, err
	}
	if err := writeJSON(c, HookRequest{Kind: "status"}); err != nil {
		return status, true, err
	}
	err = json.NewDecoder(io.LimitReader(c, 16<<10)).Decode(&status)
	return status, true, err
}
