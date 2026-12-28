package meeting

import (
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"time"
	"unsafe"

	"voicesnap/internal/audio"
)

const (
	leadIn       = time.Minute
	meetingGap   = 10 * time.Minute
	maxSession   = 2 * time.Hour
	triggerBytes = 2 * rate
)

// Keep the devices open across meetings. Only the writer goroutine owns
// pending and segment, so publishing a WAV never blocks either audio callback.
type autoCapture struct {
	session, segment      *Session
	pending               []packet
	bytes, remote, recent int
	first, last           time.Duration
	continuing            bool
}

var ErrCapacity = errors.New("会议暂存空间不足")
var diskFreeSpace = syscall.NewLazyDLL("kernel32.dll").NewProc("GetDiskFreeSpaceExW")

func captureSpace() error {
	root, err := Folder("MeetingCapture")
	if err != nil {
		return err
	}
	path, err := syscall.UTF16PtrFromString(root)
	if err != nil {
		return err
	}
	var available uint64
	ok, _, callErr := diskFreeSpace.Call(uintptr(unsafe.Pointer(path)), uintptr(unsafe.Pointer(&available)), 0, 0)
	if ok == 0 {
		return callErr
	}
	if available < 1<<30 {
		return ErrCapacity
	}
	dirs, err := os.ReadDir(root)
	if err != nil {
		return err
	}
	var used int64
	for _, dir := range dirs {
		if !dir.IsDir() || dir.Type()&os.ModeSymlink != 0 {
			continue
		}
		for _, name := range []string{"mic.wav", "remote.wav"} {
			info, err := os.Lstat(filepath.Join(root, dir.Name(), name))
			if os.IsNotExist(err) {
				continue
			}
			if err != nil {
				return err
			}
			used += info.Size()
		}
	}
	if used >= 5_000_000_000 {
		return ErrCapacity
	}
	return nil
}

func StartAutomatic(mic *audio.Recorder, muted bool) (*Session, error) {
	if err := captureSpace(); err != nil {
		return nil, err
	}
	s := &Session{automatic: true, start: time.Now(), packets: make(chan packet, 256), result: make(chan error, 1), flush: make(chan struct{}, 1)}
	s.muted.Store(muted)
	if err := s.attach(mic); err != nil {
		return nil, err
	}
	go s.runAuto()
	return s, nil
}

func (s *Session) runAuto() {
	c := autoCapture{session: s}
	tick := time.NewTicker(2 * time.Second)
	defer tick.Stop()
	space := time.NewTicker(time.Minute)
	defer space.Stop()
	var err error
	for err == nil {
		select {
		case p, ok := <-s.packets:
			if !ok {
				s.result <- c.finish()
				return
			}
			err = c.feed(p)
		case <-tick.C:
			err = c.tick(time.Since(s.start))
		case <-space.C:
			err = captureSpace()
		case <-s.flush:
			err = c.finish()
		}
	}
	s.failed.Store(true)
	_ = c.finish()
	for p := range s.packets {
		clear(p.data)
	}
	s.result <- err
}

func (c *autoCapture) expire(now time.Duration) {
	// Count only the last ten seconds for the trigger. Older mic frames
	// still belong to the one-minute lookback.
	for c.recent < len(c.pending) && now-c.pending[c.recent].at > 10*time.Second {
		p := c.pending[c.recent]
		if p.remote && !quiet(p.data) {
			c.remote -= len(p.data)
		}
		c.recent++
	}
	for len(c.pending) > 0 && (now-c.pending[0].at > leadIn || c.bytes > 2*rate*61) {
		p := c.pending[0]
		if c.recent > 0 {
			c.recent--
		} else if p.remote && !quiet(p.data) {
			c.remote -= len(p.data)
		}
		c.bytes -= len(p.data)
		clear(p.data)
		c.pending[0] = packet{}
		c.pending = c.pending[1:]
	}
}

func (c *autoCapture) tick(now time.Duration) error {
	c.expire(now)
	if c.segment == nil {
		return nil
	}
	if c.segment.Failed() {
		return errors.New("会议录音写入失败")
	}
	if now-c.last >= meetingGap {
		return c.finish()
	}
	if now-c.first >= maxSession {
		last := c.last
		if err := c.finish(); err != nil {
			return err
		}
		c.last = last
		c.continuing = true
	}
	return nil
}

func (c *autoCapture) feed(p packet) error {
	if err := c.tick(p.at); err != nil {
		clear(p.data)
		return err
	}
	sound := !quiet(p.data)
	if sound {
		i := 0
		if p.remote {
			i = 1
		}
		c.session.levels[i].Store(c.session.start.Add(p.at).Unix())
	}
	if c.segment == nil {
		if c.continuing && p.at-c.last >= meetingGap {
			c.continuing = false
		}
		c.pending = append(c.pending, p)
		c.bytes += len(p.data)
		if p.remote && sound {
			c.remote += len(p.data)
		}
		c.expire(p.at)
		if !sound || !c.continuing && c.remote < triggerBytes {
			return nil
		}
		// Keep the opening question even if it preceded the first remote reply.
		c.first = p.at
		for _, held := range c.pending {
			if !quiet(held.data) {
				c.first = min(c.first, held.at-time.Duration(len(held.data))*time.Second/rate)
			}
		}
		c.first = max(0, c.first)
		seg, err := newSegment(c.session.start.Add(c.first), true)
		if err != nil {
			return err
		}
		c.segment = seg
		c.continuing = false
		c.session.active.Store(true)
		for _, held := range c.pending {
			if held.at <= c.first {
				clear(held.data)
				continue
			}
			if !quiet(held.data) {
				c.last = max(c.last, held.at)
			}
			c.send(held)
		}
		c.pending = nil
		c.bytes, c.remote, c.recent = 0, 0, 0
		return nil
	}
	if sound {
		c.last = max(c.last, p.at)
	}
	// Drop long silent tails. WriteAt reconstructs the gap on the next word.
	if !sound && p.at-c.last > time.Second {
		clear(p.data)
		return nil
	}
	c.send(p)
	return nil
}

func (c *autoCapture) send(p packet) {
	p.at -= c.first
	c.segment.packets <- p
}

func (c *autoCapture) finish() error {
	for _, p := range c.pending {
		clear(p.data)
	}
	s, seg, last := c.session, c.segment, c.last
	*c = autoCapture{session: s}
	s.active.Store(false)
	if seg == nil {
		return nil
	}
	seg.end = s.start.Add(last)
	seg.missed.Store(s.missed.Swap(false))
	close(seg.packets)
	return <-seg.result
}
