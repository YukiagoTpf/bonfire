package hub

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"fmt"
	"math/big"
	"slices"
	"strings"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/pairing"
	"github.com/YukiagoTpf/bonfire/internal/protocol"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

const (
	pairRequestTTL   = 5 * time.Minute
	pairCreateWindow = 10 * time.Minute
	pairCreatesPerIP = 5
	pairMaxPending   = 20
	pairWaitTimeout  = 25 * time.Second
)

type pairRequestStore struct {
	entries map[string]*pairRequestEntry
	created map[string][]time.Time
}

type pairRequestEntry struct {
	details *pb.PairRequest // immutable after creation
	hash    []byte
	pending context.Context // canceled on answer or expiry
	finish  context.CancelFunc
	timer   *time.Timer
	result  pairWaitResult
}

type pairWaitResult struct {
	State string `json:"state"`
	*pairing.Response
}

func (h *Hub) startPairRequestLocked(name, platform, os, ip, machineID, machineName string) (*pb.LocalPairingTicket, error) {
	name = strings.TrimSpace(logText(name))
	if platform != desktopPlatform || (os != "darwin" && os != "windows") || name == "" || len(name) > 128 {
		return nil, invalidf("invalid desktop sign-in request")
	}
	now := h.now()
	h.expirePairRequestsLocked(now)
	pending := 0
	for _, e := range h.pairRequests.entries {
		if e.result.State == "pending" {
			pending++
		}
	}
	created := h.pairRequests.created[ip]
	if len(created) >= pairCreatesPerIP || pending >= pairMaxPending {
		return nil, protocol.Errorf(protocol.CodeRateLimited, "too many sign-in requests")
	}

	code, err := rand.Int(rand.Reader, big.NewInt(10000))
	if err != nil {
		return nil, err
	}
	id, secret := NewSecret(), NewSecret()
	origin := pb.PairRequestOrigin_PAIR_REQUEST_ORIGIN_NETWORK
	if machineID != "" {
		origin = pb.PairRequestOrigin_PAIR_REQUEST_ORIGIN_MACHINE
	}
	expiry := now.Add(pairRequestTTL)
	details := &pb.PairRequest{
		RequestId: id, Name: name, Platform: platform, Os: os, Origin: origin,
		MachineId: machineID, MachineName: machineName, RemoteIp: ip,
		MatchCode: fmt.Sprintf("%04d", code.Int64()), CreatedAtMs: now.UnixMilli(), ExpiresAtMs: expiry.UnixMilli(),
	}
	pendingCtx, finish := context.WithCancel(context.Background())
	e := &pairRequestEntry{details: details, hash: hashSecret(secret), pending: pendingCtx, finish: finish, result: pairWaitResult{State: "pending"}}
	h.pairRequests.entries[id] = e
	h.pairRequests.created[ip] = append(created, now)
	e.timer = time.AfterFunc(pairRequestTTL, func() {
		h.mu.Lock()
		defer h.mu.Unlock()
		h.expirePairRequestsLocked(h.now())
	})
	h.publishPairRequestsLocked()
	if machineID != "" {
		go h.pushPairRequest(e)
	}
	return &pb.LocalPairingTicket{RequestId: id, Secret: secret, MatchCode: details.MatchCode, ExpiresAtMs: details.ExpiresAtMs}, nil
}

func (h *Hub) expirePairRequestsLocked(now time.Time) {
	changed := false
	for id, e := range h.pairRequests.entries {
		if now.UnixMilli() < e.details.ExpiresAtMs {
			continue
		}
		if e.result.State == "pending" {
			e.finish()
			changed = true
		}
		e.timer.Stop()
		delete(h.pairRequests.entries, id)
	}
	for ip, times := range h.pairRequests.created {
		first := 0
		for first < len(times) && !now.Before(times[first].Add(pairCreateWindow)) {
			first++
		}
		if first == len(times) {
			delete(h.pairRequests.created, ip)
		} else {
			h.pairRequests.created[ip] = times[first:]
		}
	}
	if changed {
		h.publishPairRequestsLocked()
	}
}

func (h *Hub) pairRequestsUpdateLocked() *pb.Envelope {
	var pending []*pb.PairRequest
	for _, e := range h.pairRequests.entries {
		if e.result.State == "pending" {
			pending = append(pending, e.details)
		}
	}
	slices.SortFunc(pending, func(a, b *pb.PairRequest) int {
		if a.CreatedAtMs < b.CreatedAtMs {
			return -1
		}
		if a.CreatedAtMs > b.CreatedAtMs {
			return 1
		}
		return strings.Compare(a.RequestId, b.RequestId)
	})
	return &pb.Envelope{Body: &pb.Envelope_PairRequestsUpdate{PairRequestsUpdate: &pb.PairRequestsUpdate{Pending: pending}}}
}

func (h *Hub) publishPairRequestsLocked() {
	update := h.pairRequestsUpdateLocked()
	for c := range h.clients {
		if c.pairRequestsReady {
			c.push(update)
		}
	}
}

func (h *Hub) getPairRequest(id string) (*pb.PairRequest, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.expirePairRequestsLocked(h.now())
	if e := h.pairRequests.entries[id]; e != nil && e.result.State == "pending" {
		return e.details, nil
	}
	return nil, protocol.Errorf(protocol.CodeNotFound, "sign-in request not found")
}

func (h *Hub) answerPairRequest(r *pb.AnswerPairRequest) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.expirePairRequestsLocked(h.now())
	e := h.pairRequests.entries[r.GetRequestId()]
	if e == nil || e.result.State != "pending" {
		return protocol.Errorf(protocol.CodeNotFound, "sign-in request not found")
	}
	result := pairWaitResult{State: "denied"}
	if r.GetApprove() {
		role := pb.DeviceRole_DEVICE_ROLE_OWNER
		if r.GetLimited() {
			role = pb.DeviceRole_DEVICE_ROLE_LIMITED
		}
		dev, token, err := h.store.pairDevice(role, e.details.Name, desktopPlatform)
		if err != nil {
			return err
		}
		resp := h.pairResponse(dev, token)
		result = pairWaitResult{State: "approved", Response: &resp}
	}
	e.result = result
	e.finish()
	h.publishPairRequestsLocked()
	return nil
}

func (h *Hub) pairWait(ctx context.Context, id, secret string) (pairWaitResult, <-chan struct{}, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if ctx.Err() != nil {
		return pairWaitResult{}, nil, false
	}
	h.expirePairRequestsLocked(h.now())
	e := h.pairRequests.entries[id]
	if e == nil {
		return pairWaitResult{}, nil, false
	}
	if subtle.ConstantTimeCompare(e.hash, hashSecret(secret)) != 1 {
		return pairWaitResult{}, nil, true
	}
	if e.result.State == "pending" {
		return e.result, e.pending.Done(), false
	}
	e.timer.Stop()
	delete(h.pairRequests.entries, id)
	return e.result, nil, false
}

func (d *daemonConn) requestLocalPairing(r *pb.RequestLocalPairing) (*pb.LocalPairingTicket, error) {
	if !d.hello.Load() {
		return nil, protocol.Errorf(protocol.CodeUnauthenticated, "say hello first")
	}
	h := d.hub
	h.mu.Lock()
	defer h.mu.Unlock()
	if d.dev.Role != pb.DeviceRole_DEVICE_ROLE_MACHINE || h.daemons[d.dev.ID] != d || d.link != nil {
		return nil, forbiddenf("only a connected local machine may request desktop sign-in")
	}
	var ip string
	if m, ok := d.t.(*meter); ok {
		ip = m.ip
	}
	return h.startPairRequestLocked(r.GetName(), r.GetPlatform(), r.GetOs(), ip, d.dev.ID, h.machines[d.dev.ID].GetName())
}
