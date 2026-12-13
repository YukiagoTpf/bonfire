// Package effects persists daemon RPC receipts across reconnects and restarts.
package effects

import (
	"container/heap"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"

	"google.golang.org/protobuf/proto"

	"github.com/YukiagoTpf/bonfire/internal/protocol"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

const (
	maxEntries = 32768
	maxReceipt = 2 << 20
	maxBytes   = 128 << 20
)

type record struct {
	Version int
	Started int64
	Done    bool
	Reply   []byte
}

type Journal struct {
	dir       string
	mu        sync.Mutex
	running   map[string]chan struct{}
	completed completedReceipts
	count     int
	bytes     int64
	nextSweep time.Time
}

func New(home, name string) *Journal {
	if home == "" {
		return nil
	}
	return &Journal{dir: filepath.Join(home, name), running: make(map[string]chan struct{})}
}

func (j *Journal) path(key string) string {
	return filepath.Join(j.dir, fmt.Sprintf("%x.json", sha256.Sum256([]byte(key))))
}

func (j *Journal) write(path string, r record, old int) error {
	data, err := json.Marshal(r)
	if err != nil {
		return err
	}
	if len(data) > maxReceipt {
		return errors.New("receipt too large")
	}
	entries := 0
	if old == 0 {
		entries = 1
	}
	cutoff := time.Now().Add(-protocol.EffectReplayWindow).UnixMilli()
	growth := int64(len(data) - old)
	for j.count+entries > maxEntries || j.bytes+growth > maxBytes {
		if len(j.completed) == 0 || j.completed[0].started >= cutoff {
			return errors.New("receipt capacity exceeded")
		}
		if err := j.removeOldest(); err != nil {
			return err
		}
	}
	f, err := os.CreateTemp(j.dir, ".writing-")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if _, err = f.Write(data); err == nil {
		err = f.Sync()
	}
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	if err = os.Rename(f.Name(), path); err != nil {
		return err
	}
	j.bytes += growth
	j.count += entries
	if r.Done {
		heap.Push(&j.completed, completedReceipt{path, r.Started, int64(len(data))})
	}
	return syncDirectory(j.dir)
}

func uncertain() error {
	return &protocol.Error{Msg: &pb.Error{Code: protocol.CodeRefused, Message: "the daemon cannot confirm the previous operation; check before retrying", InFlight: true, Detail: &pb.Error_Refusal{Refusal: &pb.SendRefusal{Delivery: pb.Delivery_DELIVERY_UNKNOWN}}}}
}

func load(path string) (*pb.Envelope, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	var r record
	if err != nil || len(data) > maxReceipt || json.Unmarshal(data, &r) != nil || r.Version != 1 || !r.Done {
		return nil, uncertain()
	}
	var reply pb.Envelope
	if proto.Unmarshal(r.Reply, &reply) != nil {
		return nil, uncertain()
	}
	if reply.Error != nil {
		return nil, &protocol.Error{Msg: reply.Error}
	}
	return &reply, nil
}

// Do serializes duplicate ids only. An interrupted write leaves a marker:
// the external program may have acted before we could save the reply.
func (j *Journal) Do(ctx context.Context, key string, legacy bool, run func() (*pb.Envelope, error)) (*pb.Envelope, error) {
	if key == "" || j == nil {
		return run()
	}
	path := j.path(key)
	for {
		j.mu.Lock()
		wait := j.running[path]
		if wait == nil {
			break
		}
		j.mu.Unlock()
		select {
		case <-wait:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	now := time.Now()
	if err := j.sweep(now); err != nil {
		j.mu.Unlock()
		return nil, protocol.Errorf(protocol.CodeInternal, "cannot read daemon receipts")
	}
	if reply, err := load(path); err != nil || reply != nil {
		j.mu.Unlock()
		return reply, err
	}
	r := record{Version: 1, Started: now.UnixMilli()}
	if j.write(path, r, 0) != nil {
		j.mu.Unlock()
		return nil, protocol.Errorf(protocol.CodeInternal, "cannot reserve daemon receipt")
	}
	wait := make(chan struct{})
	j.running[path] = wait
	j.mu.Unlock()
	reply, err := run()
	j.mu.Lock()
	defer j.mu.Unlock()
	defer close(wait)
	defer delete(j.running, path)
	marker, _ := json.Marshal(r)
	var pe *protocol.Error
	if err != nil && !errors.As(err, &pe) {
		pe = protocol.Errorf(protocol.CodeInternal, "daemon operation failed")
	}
	if legacy && cleanRefusal(pe) {
		if os.Remove(path) != nil {
			return nil, uncertain()
		}
		j.count--
		j.bytes -= int64(len(marker))
		if syncDirectory(j.dir) != nil {
			return nil, uncertain()
		}
		return reply, err
	}
	wire := &pb.Envelope{Body: reply.GetBody()}
	if pe != nil {
		wire.Error = pe.Msg
	}
	var encodeErr error
	r.Reply, encodeErr = proto.Marshal(wire)
	r.Done = true
	if encodeErr != nil || j.write(path, r, len(marker)) != nil {
		return nil, uncertain()
	}
	return reply, err
}

func cleanRefusal(pe *protocol.Error) bool {
	if pe == nil || pe.Msg.InFlight || pe.Msg.GetRefusal().GetDelivery() == pb.Delivery_DELIVERY_UNKNOWN {
		return false
	}
	switch pe.Code() {
	case protocol.CodeRefused, protocol.CodeUnsupported, protocol.CodeForbidden, protocol.CodeInvalid, protocol.CodeNotFound, protocol.CodeEnvOffline, protocol.CodeHostUnavailable:
		return true
	}
	return false
}

// Send preserves retryable refusals for legacy client_msg_id requests.
func (j *Journal) Send(ctx context.Context, session, id string, run func() (*pb.SendResult, error)) (*pb.SendResult, error) {
	if id == "" {
		return run()
	}
	reply, err := j.Do(ctx, session+"\x00"+id, true, func() (*pb.Envelope, error) {
		res, err := run()
		return &pb.Envelope{Body: &pb.Envelope_SendResult{SendResult: res}}, err
	})
	return reply.GetSendResult(), err
}

// PreviousError supplies draft evidence for an explicit retry_of.
func (j *Journal) PreviousError(session, id string) error {
	if j == nil || id == "" {
		return nil
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	_, err := load(j.path(session + "\x00" + id))
	return err
}
