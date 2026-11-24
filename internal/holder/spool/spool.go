// Package spool stores every holder output record on disk before it is sent to
// a daemon.
package spool

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"sort"
	"sync"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/holder/protocol"
	"github.com/YukiagoTpf/bonfire/internal/holder/security"
)

const DefaultCompactThreshold int64 = 8 << 20

type entry struct {
	seq    uint64
	offset int64
	length int
}

type Store struct {
	mu               sync.Mutex
	path             string
	file             *os.File
	entries          []entry
	nextSeq          uint64
	ackedSeq         uint64
	ackedBytes       int64
	compactThreshold int64
	notify           chan struct{}
}

func OpenNew(path string, compactThreshold int64) (*Store, error) {
	if compactThreshold <= 0 {
		compactThreshold = DefaultCompactThreshold
	}
	file, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	if err := security.RestrictFile(path); err != nil {
		file.Close()
		_ = os.Remove(path)
		return nil, err
	}
	return &Store{
		path:             path,
		file:             file,
		compactThreshold: compactThreshold,
		notify:           make(chan struct{}, 1),
	}, nil
}

func (s *Store) Append(record protocol.Record) (protocol.Record, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.file == nil {
		return protocol.Record{}, errors.New("holder spool is closed")
	}
	s.nextSeq++
	record.Type = "record"
	record.Seq = s.nextSeq
	if record.At.IsZero() {
		record.At = time.Now().UTC()
	}
	encoded, err := json.Marshal(record)
	if err != nil {
		return protocol.Record{}, err
	}
	encoded = append(encoded, '\n')
	offset, err := s.file.Seek(0, io.SeekEnd)
	if err != nil {
		return protocol.Record{}, err
	}
	if _, err := s.file.Write(encoded); err != nil {
		return protocol.Record{}, err
	}
	if err := s.file.Sync(); err != nil {
		return protocol.Record{}, err
	}
	s.entries = append(s.entries, entry{seq: record.Seq, offset: offset, length: len(encoded)})
	select {
	case s.notify <- struct{}{}:
	default:
	}
	return record, nil
}

// ReadAfter returns whole records up to maxBytes. A single record larger than
// maxBytes is returned by itself.
func (s *Store) ReadAfter(seq uint64, maxBytes int) ([]protocol.Record, error) {
	if maxBytes <= 0 {
		maxBytes = 256 << 10
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.file == nil {
		return nil, errors.New("holder spool is closed")
	}

	start := sort.Search(len(s.entries), func(i int) bool { return s.entries[i].seq > seq })
	if start == len(s.entries) {
		return nil, nil
	}
	records := make([]protocol.Record, 0, 8)
	used := 0
	for _, item := range s.entries[start:] {
		if len(records) > 0 && used+item.length > maxBytes {
			break
		}
		buf := make([]byte, item.length)
		if _, err := s.file.ReadAt(buf, item.offset); err != nil {
			return nil, err
		}
		var record protocol.Record
		if err := json.Unmarshal(bytes.TrimSpace(buf), &record); err != nil {
			return nil, err
		}
		records = append(records, record)
		used += item.length
	}
	return records, nil
}

func (s *Store) Ack(seq uint64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if seq <= s.ackedSeq {
		return nil
	}
	if seq > s.nextSeq {
		return fmt.Errorf("ack %d is ahead of newest sequence %d", seq, s.nextSeq)
	}
	previousAck := s.ackedSeq
	s.ackedSeq = seq
	for _, item := range s.entries {
		if item.seq > seq {
			break
		}
		if item.seq > previousAck {
			s.ackedBytes += int64(item.length)
		}
	}
	if s.ackedBytes < s.compactThreshold {
		return nil
	}
	return s.compactLocked(seq)
}

func (s *Store) compactLocked(seq uint64) error {
	first := sort.Search(len(s.entries), func(i int) bool { return s.entries[i].seq > seq })
	if first == 0 {
		return nil
	}
	tmpPath := s.path + ".compact"
	tmp, err := os.OpenFile(tmpPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	cleanup := func(cause error) error {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
		return cause
	}
	if err := security.RestrictFile(tmpPath); err != nil {
		return cleanup(err)
	}
	remaining := make([]entry, 0, len(s.entries)-first)
	var offset int64
	for _, old := range s.entries[first:] {
		buf := make([]byte, old.length)
		if _, err := s.file.ReadAt(buf, old.offset); err != nil {
			return cleanup(err)
		}
		if _, err := tmp.Write(buf); err != nil {
			return cleanup(err)
		}
		remaining = append(remaining, entry{seq: old.seq, offset: offset, length: old.length})
		offset += int64(old.length)
	}
	if err := tmp.Sync(); err != nil {
		return cleanup(err)
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	if err := s.file.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	if err := os.Rename(tmpPath, s.path); err != nil {
		return err
	}
	s.file, err = os.OpenFile(s.path, os.O_RDWR, 0o600)
	if err != nil {
		return err
	}
	s.entries = remaining
	s.ackedBytes = 0
	return nil
}

func (s *Store) Bounds() (oldest, newest, acked uint64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	newest = s.nextSeq
	acked = s.ackedSeq
	if len(s.entries) == 0 {
		oldest = newest + 1
	} else {
		oldest = s.entries[0].seq
	}
	return oldest, newest, acked
}

func (s *Store) Notify() <-chan struct{} { return s.notify }

func (s *Store) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.file == nil {
		return nil
	}
	err := s.file.Close()
	s.file = nil
	return err
}

func (s *Store) Remove() error {
	if err := s.Close(); err != nil {
		return err
	}
	err := os.Remove(s.path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}
