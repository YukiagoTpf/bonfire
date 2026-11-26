// Package spool stores every holder output record on disk before it is sent to
// a daemon.
package spool

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"sort"
	"sync"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/holder/protocol"
	"github.com/YukiagoTpf/bonfire/internal/holder/security"
)

const (
	DefaultCompactThreshold int64 = 8 << 20
	ackSyncInterval               = time.Second
)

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
	lastSync         time.Time
	compactThreshold int64
	notify           chan struct{}
	readOnly         bool
	writeRecord      func(*os.File, []byte) (int, error)
	syncFile         func(*os.File) error
	renameFile       func(string, string) error
	now              func() time.Time
}

func OpenNew(path string, compactThreshold int64) (*Store, error) {
	if compactThreshold <= 0 {
		compactThreshold = DefaultCompactThreshold
	}
	file, err := openSpoolFile(path, os.O_CREATE|os.O_EXCL|os.O_RDWR, 0o600)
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
		writeRecord:      func(file *os.File, data []byte) (int, error) { return file.Write(data) },
		syncFile:         func(file *os.File) error { return file.Sync() },
		renameFile:       renameSpoolFile,
		now:              time.Now,
	}, nil
}

// OpenExisting opens a retained spool for offline replay. It never modifies
// the file; a partial final record left by a process or power failure is
// ignored because only newline-terminated records were complete writes.
func OpenExisting(path string) (*Store, error) {
	file, err := openSpoolFile(path, os.O_RDONLY, 0o600)
	if err != nil {
		return nil, err
	}
	entries, nextSeq, err := indexExisting(file)
	if err != nil {
		file.Close()
		return nil, err
	}
	ackedSeq := uint64(0)
	if len(entries) > 0 {
		ackedSeq = entries[0].seq - 1
	}
	return &Store{
		path:     path,
		file:     file,
		entries:  entries,
		nextSeq:  nextSeq,
		ackedSeq: ackedSeq,
		notify:   make(chan struct{}),
		readOnly: true,
		writeRecord: func(*os.File, []byte) (int, error) {
			return 0, errors.New("holder spool is read-only")
		},
		syncFile:   func(file *os.File) error { return file.Sync() },
		renameFile: renameSpoolFile,
		now:        time.Now,
	}, nil
}

func indexExisting(file *os.File) ([]entry, uint64, error) {
	reader := bufio.NewReader(file)
	var entries []entry
	var offset int64
	var lastSeq uint64
	for {
		line, err := reader.ReadBytes('\n')
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, 0, err
		}
		var record protocol.Record
		if unmarshalErr := json.Unmarshal(bytes.TrimSpace(line), &record); unmarshalErr != nil {
			return nil, 0, fmt.Errorf("record at offset %d: %w", offset, unmarshalErr)
		}
		if record.Type != "record" || record.Seq == 0 || (lastSeq > 0 && record.Seq != lastSeq+1) {
			return nil, 0, fmt.Errorf("record at offset %d has invalid sequence %d", offset, record.Seq)
		}
		entries = append(entries, entry{seq: record.Seq, offset: offset, length: len(line)})
		lastSeq = record.Seq
		offset += int64(len(line))
	}
	return entries, lastSeq, nil
}

func (s *Store) Append(record protocol.Record) (protocol.Record, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.file == nil {
		return protocol.Record{}, errors.New("holder spool is closed")
	}
	if s.readOnly {
		return protocol.Record{}, errors.New("holder spool is read-only")
	}
	record.Type = "record"
	record.Seq = s.nextSeq + 1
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
	n, writeErr := s.writeRecord(s.file, encoded)
	if writeErr != nil || n != len(encoded) {
		if writeErr == nil {
			writeErr = io.ErrShortWrite
		}
		if truncateErr := s.file.Truncate(offset); truncateErr != nil {
			return protocol.Record{}, errors.Join(writeErr, truncateErr)
		}
		return protocol.Record{}, writeErr
	}
	// The OS page cache is sufficient while the agent is alive. Ack and Close
	// sync batches so output throughput is not serialized on every chunk.
	s.nextSeq = record.Seq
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
	if s.readOnly {
		return errors.New("holder spool is read-only")
	}
	if s.file == nil {
		return errors.New("holder spool is closed")
	}
	if seq > s.nextSeq {
		return fmt.Errorf("ack %d is ahead of newest sequence %d", seq, s.nextSeq)
	}
	if seq <= s.ackedSeq {
		s.retryCompactionLocked()
		return nil
	}
	// Daemons should acknowledge batches, not individual frames. Even if they
	// ack every frame, keep the expensive durability barrier to at most once a
	// second while the store lock excludes compaction and replacement.
	now := s.now()
	if s.lastSync.IsZero() || now.Sub(s.lastSync) >= ackSyncInterval {
		if err := s.syncFile(s.file); err != nil {
			return err
		}
		s.lastSync = now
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
	s.retryCompactionLocked()
	return nil
}

func (s *Store) retryCompactionLocked() {
	if s.ackedBytes < s.compactThreshold {
		return
	}
	if err := s.compactLocked(s.ackedSeq); err != nil {
		slog.Warn("cannot compact holder spool; will retry after another acknowledgement", "path", s.path, "err", err)
	}
}

func (s *Store) compactLocked(seq uint64) error {
	first := sort.Search(len(s.entries), func(i int) bool { return s.entries[i].seq > seq })
	if first == 0 {
		return nil
	}
	tmpPath := s.path + ".compact"
	tmp, err := openSpoolFile(tmpPath, os.O_CREATE|os.O_RDWR|os.O_TRUNC, 0o600)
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
	if err := s.renameFile(tmpPath, s.path); err != nil {
		return cleanup(err)
	}
	old := s.file
	s.file = tmp
	s.entries = remaining
	s.ackedBytes = 0
	return old.Close()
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
	var syncErr error
	if !s.readOnly {
		syncErr = s.syncFile(s.file)
	}
	err := s.file.Close()
	s.file = nil
	return errors.Join(syncErr, err)
}

// OwnsPath reports whether the path still names the file this store opened.
// Cleanup uses the file identity, not the reusable session path, so an old
// holder cannot remove a replacement holder's spool.
func (s *Store) OwnsPath() (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.file == nil {
		return false, errors.New("holder spool is closed")
	}
	opened, err := s.file.Stat()
	if err != nil {
		return false, err
	}
	current, err := os.Stat(s.path)
	if err != nil {
		return false, err
	}
	return os.SameFile(opened, current), nil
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
