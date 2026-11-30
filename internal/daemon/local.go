package daemon

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net"
	"sync"
)

// LocalServer answers `bonfire hook` and other local commands on the
// daemon socket (docs/protocol.md §12): one JSON line in, one JSON line out.
type LocalServer struct {
	ix     *Interactions
	log    *slog.Logger
	ln     net.Listener
	status func() LocalStatus
	// `bonfire warp`; nil answers nothing.
	warp func(ctx context.Context, target string) WarpResponse
	// `bonfire team`; nil answers nothing.
	team func(ctx context.Context, req TeamLocalRequest) TeamLocalResponse
	tool func(ctx context.Context, req TeamLocalRequest) TeamLocalResponse
	// `bonfire update`; nil when not paired.
	update  func(ctx context.Context) (string, error)
	pairing func(context.Context, *LocalPairingRequest) LocalPairingResponse

	mu      sync.Mutex
	closing bool
}

// ListenLocal opens the daemon socket at path.
func ListenLocal(path string, ix *Interactions, log *slog.Logger) (*LocalServer, error) {
	ln, err := listenLocal(path)
	if err != nil {
		return nil, err
	}
	if log == nil {
		log = slog.Default()
	}
	return &LocalServer{ix: ix, log: log, ln: ln}, nil
}

// Serve accepts connections until ctx ends.
func (s *LocalServer) Serve(ctx context.Context) {
	go func() {
		<-ctx.Done()
		s.mu.Lock()
		s.closing = true
		s.mu.Unlock()
		s.ln.Close()
	}()
	var wg sync.WaitGroup
	defer wg.Wait()
	for {
		c, err := s.ln.Accept()
		if err != nil {
			if ctx.Err() == nil {
				s.log.Error("local accept failed", "err", err)
			}
			return
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			s.handle(ctx, c)
		}()
	}
}

func (s *LocalServer) handle(ctx context.Context, c net.Conn) {
	defer c.Close()
	r := bufio.NewReader(c)
	line, err := r.ReadBytes('\n')
	if err != nil {
		return
	}
	var req HookRequest
	if err := json.Unmarshal(line, &req); err != nil {
		writeJSON(c, HookResponse{})
		return
	}
	if req.Kind == "status" {
		var status LocalStatus
		if s.status != nil {
			status = s.status()
		}
		writeJSON(c, status)
		return
	}
	if req.Kind == "update" {
		resp := UpdateResponse{Error: "not paired with a hub"}
		if s.update != nil {
			msg, err := s.update(ctx)
			resp = UpdateResponse{Message: msg}
			if err != nil {
				resp.Error = err.Error()
			}
		}
		writeJSON(c, resp)
		return
	}
	if req.Kind == "team" {
		var t TeamLocalRequest
		json.Unmarshal(line, &t)
		resp := TeamLocalResponse{Error: "not available"}
		if s.team != nil {
			resp = s.team(ctx, t)
		}
		writeJSON(c, resp)
		return
	}
	if req.Kind == "warp" {
		var w WarpRequest
		json.Unmarshal(line, &w)
		resp := WarpResponse{Error: "not available"}
		if s.warp != nil {
			resp = s.warp(ctx, w.Target)
		}
		writeJSON(c, resp)
		return
	}
	// The peer closing its end (the hook process died) cancels the request.
	reqCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	go func() {
		io.Copy(io.Discard, r)
		cancel()
	}()
	if req.Kind == "request_pairing" {
		var input LocalPairingRequest
		resp := LocalPairingResponse{Error: "unsupported"}
		if len(line) <= 4096 && s.pairing != nil && json.Unmarshal(line, &input) == nil {
			resp = s.pairing(reqCtx, &input)
		}
		writeJSON(c, resp)
		return
	}
	if req.Kind == "plugin_tool" {
		var t TeamLocalRequest
		resp := TeamLocalResponse{Error: "plugin tools unavailable"}
		if s.tool != nil && len(line) <= 128<<10 && json.Unmarshal(line, &t) == nil {
			resp = s.tool(reqCtx, t)
		}
		writeJSON(c, resp)
		return
	}

	var resp HookResponse
	switch req.Kind {
	case "hook":
		resp = s.ix.HandleHook(reqCtx, &req)
	default:
		resp = HookResponse{}
	}
	s.mu.Lock()
	closing := s.closing
	s.mu.Unlock()
	if closing && ctx.Err() != nil {
		resp = HookResponse{Retry: true}
	}
	if reqCtx.Err() != nil && ctx.Err() == nil {
		return // the hook is gone; nobody to answer
	}
	writeJSON(c, resp)
}

func writeJSON(w io.Writer, v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	_, err = w.Write(append(b, '\n'))
	return err
}
