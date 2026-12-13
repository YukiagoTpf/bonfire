package effects

import (
	"container/heap"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/protocol"
)

// Only completed records enter the eviction heap. Its order comes from
// the original start time, independent of when a reply was saved.
type completedReceipt struct {
	path    string
	started int64
	size    int64
}

type completedReceipts []completedReceipt

func (q completedReceipts) Len() int           { return len(q) }
func (q completedReceipts) Less(i, k int) bool { return q[i].started < q[k].started }
func (q completedReceipts) Swap(i, k int)      { q[i], q[k] = q[k], q[i] }
func (q *completedReceipts) Push(v any)        { *q = append(*q, v.(completedReceipt)) }
func (q *completedReceipts) Pop() any {
	n := len(*q) - 1
	r := (*q)[n]
	(*q)[n] = completedReceipt{}
	*q = (*q)[:n]
	return r
}

// Rebuild the index on first use and hourly. Skip corrupt and interrupted
// records so that a repeat still sees an uncertain outcome.
func (j *Journal) sweep(now time.Time) error {
	if now.Before(j.nextSweep) {
		return nil
	}
	if err := os.MkdirAll(j.dir, 0700); err != nil {
		return err
	}
	files, err := os.ReadDir(j.dir)
	if err != nil {
		return err
	}
	j.count, j.bytes = 0, 0
	j.completed = nil
	for _, f := range files {
		if f.IsDir() {
			continue
		}
		p := filepath.Join(j.dir, f.Name())
		if strings.HasPrefix(f.Name(), ".writing-") {
			if err := os.Remove(p); err != nil {
				return err
			}
			continue
		}
		if !strings.HasSuffix(f.Name(), ".json") {
			continue
		}
		info, err := f.Info()
		if err != nil {
			return err
		}
		j.count++
		j.bytes += info.Size()
		if j.running[p] != nil || !info.Mode().IsRegular() || info.Size() > maxReceipt {
			continue
		}
		data, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		var header struct {
			Version int
			Started int64
			Done    bool
		}
		if json.Unmarshal(data, &header) != nil || header.Version != 1 || !header.Done || header.Started <= 0 {
			continue
		}
		j.completed = append(j.completed, completedReceipt{p, header.Started, info.Size()})
	}
	heap.Init(&j.completed)
	cutoff := now.Add(-protocol.ReceiptLifetime).UnixMilli()
	for len(j.completed) > 0 && j.completed[0].started < cutoff {
		if err := j.removeOldest(); err != nil {
			return err
		}
	}
	j.nextSweep = now.Add(time.Hour)
	return nil
}

func (j *Journal) removeOldest() error {
	r := j.completed[0]
	if err := os.Remove(r.path); err != nil {
		return err
	}
	heap.Pop(&j.completed)
	j.count--
	j.bytes -= r.size
	return nil
}

func syncDirectory(path string) error {
	// Windows does not support flushing a directory opened with os.Open.
	if runtime.GOOS == "windows" {
		return nil
	}
	d, err := os.Open(path)
	if err != nil {
		return err
	}
	defer d.Close()
	return d.Sync()
}
