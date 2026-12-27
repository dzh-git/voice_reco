// Package background handles deferred local speech recognition. It has no
// keyboard, window, or clipboard access.
package background

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
	"voicesnap/internal/audio"
	"voicesnap/internal/journal"
	"voicesnap/internal/textproc"
)

const (
	stamp    = "20060102-150405.000000000-0700"
	capacity = 5_000_000_000
)

var ErrFull = errors.New("pending audio limit reached")

type job struct {
	path  string
	start time.Time
	size  int64
}

// One disk writer and one FIFO consumer. Never hold mu during recognition.
type Queue struct {
	mu           sync.Mutex
	dir          string
	jobs         []job
	bytes, limit int64
}

func (q *Queue) Stats() (int, time.Duration) {
	q.mu.Lock()
	defer q.mu.Unlock()
	return len(q.jobs), time.Duration(q.bytes) * time.Second / audio.BytesPerSecond
}

func (q *Queue) RoomForClip() bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.bytes+audio.MaxClipBytes <= q.limit
}

func (q *Queue) Restore() error {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.dir != "" {
		return nil
	}
	root, err := journal.Root()
	if err != nil {
		return err
	}
	dir := filepath.Join(root, "Pending")
	if err = os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	var jobs []job
	var total int64
	// ReadDir returns capture-date filenames in lexical order. Only accept
	// our exact timestamp pattern, bounded PCM sizes and ordinary files.
	for _, e := range entries {
		name := e.Name()
		if !strings.HasSuffix(name, ".pcm") || !e.Type().IsRegular() {
			continue
		}
		start, err := time.Parse(stamp, strings.TrimSuffix(name, ".pcm"))
		if err != nil || start.Format(stamp)+".pcm" != name {
			continue
		}
		info, err := e.Info()
		if err != nil {
			return err
		}
		if !validSize(info.Size()) {
			continue
		}
		jobs = append(jobs, job{filepath.Join(dir, name), start, info.Size()})
		total += info.Size()
	}
	q.dir, q.jobs, q.bytes = dir, jobs, total
	if q.limit == 0 {
		q.limit = capacity
	}
	return nil
}

func validSize(size int64) bool { return size > 0 && size <= audio.MaxClipBytes && size%2 == 0 }

func (q *Queue) Add(c audio.Clip) error {
	size := int64(len(c.PCM))
	if !validSize(size) || c.Start.IsZero() {
		return os.ErrInvalid
	}
	if err := q.Restore(); err != nil {
		return err
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.bytes+size > q.limit {
		return ErrFull
	}
	if err := os.MkdirAll(q.dir, 0700); err != nil {
		return err
	}
	path := filepath.Join(q.dir, c.Start.Format(stamp)+".pcm")
	if _, err := os.Lstat(path); !os.IsNotExist(err) {
		if err != nil {
			return err
		}
		return os.ErrExist
	}
	// Only finalized segments are discoverable after a crash. A single
	// staging file bounds leftovers even after multiple interrupted writes.
	tmp := filepath.Join(q.dir, "capture.partial")
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	_, err = f.Write(c.PCM)
	if err == nil {
		err = f.Sync()
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err == nil {
		err = os.Rename(tmp, path)
	}
	if err != nil {
		os.Remove(tmp)
		return err
	}
	q.jobs = append(q.jobs, job{path, c.Start, size})
	q.bytes += size
	return nil
}

// ProcessOne is called by a single worker. A non-nil error leaves the job
// available for retry. A successful empty decode is silence, not an error.
func (q *Queue) ProcessOne(recognize func([]float32) (string, error)) error {
	q.mu.Lock()
	if len(q.jobs) == 0 {
		q.mu.Unlock()
		return nil
	}
	j := q.jobs[0]
	q.mu.Unlock()
	info, err := os.Lstat(j.path)
	if err == nil {
		if !info.Mode().IsRegular() || info.Size() != j.size {
			return os.ErrInvalid
		}
		pcm, err := os.ReadFile(j.path)
		if err != nil {
			return err
		}
		samples := audio.Samples(pcm)
		clear(pcm)
		text, err := recognize(samples)
		clear(samples)
		if err != nil {
			return err
		}
		if text = textproc.PostProcess(text); text != "" {
			if err = journal.AppendBackground(j.start, text, filepath.Base(j.path)); err != nil {
				return err
			}
		}
		if err = os.Remove(j.path); err != nil && !os.IsNotExist(err) {
			return err
		}
	} else if !os.IsNotExist(err) {
		return err
	}
	q.mu.Lock()
	q.jobs = q.jobs[1:]
	q.bytes -= j.size
	q.mu.Unlock()
	return nil
}
