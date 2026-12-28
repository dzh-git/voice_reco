package meeting

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sync/atomic"
	"time"
	"voicesnap/internal/audio"
	"voicesnap/internal/storage"
)

type packet struct {
	remote bool
	at     time.Duration
	data   []byte
}

type Session struct {
	dir                   string
	start                 time.Time
	mic                   *audio.Recorder
	closeOutput           func()
	packets               chan packet
	result                chan error
	muted, missed, failed atomic.Bool
	levels                [2]atomic.Int64
	automatic             bool
	active                atomic.Bool
	end                   time.Time // set by autoCapture before closing the segment channel
	flush                 chan struct{}
	aborted               bool
}

func (s *Session) Recording() bool { return !s.automatic || s.active.Load() }
func (s *Session) Failed() bool    { return s.failed.Load() }
func (s *Session) Flush() {
	select {
	case s.flush <- struct{}{}:
	default:
	}
}

func (s *Session) Muted() bool { return s.muted.Load() }
func (s *Session) ToggleMic()  { s.muted.Store(!s.Muted()) }

func (s *Session) Status() string {
	if s.failed.Load() {
		return "磁盘写入失败，请停止会议"
	}
	if s.missed.Load() {
		return "采集中有丢帧，请核对记录"
	}
	state := "麦克风"
	if s.Muted() {
		state += "已暂停"
	} else if time.Now().Unix()-s.levels[0].Load() < 3 {
		state += "有声"
	} else {
		state += "安静"
	}
	if time.Now().Unix()-s.levels[1].Load() < 3 {
		return state + " · 电脑输出有声"
	}
	return state + " · 电脑输出安静"
}

func (s *Session) push(remote bool, at time.Time, b []byte) {
	if len(b) == 0 || !remote && s.Muted() || s.failed.Load() {
		return
	}
	p := packet{remote, at.Sub(s.start), append([]byte(nil), b...)}
	select {
	case s.packets <- p:
	default:
		clear(p.data)
		s.missed.Store(true)
	}
}

func newSegment(start time.Time, automatic bool) (*Session, error) {
	root, err := Folder("MeetingCapture")
	if err != nil {
		return nil, err
	}
	dir, err := os.MkdirTemp(root, "live-")
	if err != nil {
		return nil, err
	}
	s := &Session{dir: dir, start: start, automatic: automatic, packets: make(chan packet, 256), result: make(chan error, 1)}
	tracks := [2]*os.File{}
	names := []string{"mic.wav", "remote.wav"}
	abort := func() {
		for i, f := range tracks {
			if f != nil {
				f.Close()
				os.Remove(filepath.Join(dir, names[i]))
			}
		}
		os.Remove(dir)
	}
	for i, name := range names {
		tracks[i], err = os.OpenFile(filepath.Join(dir, name), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if err != nil {
			abort()
			return nil, err
		}
	}
	go s.write(tracks)
	return s, nil
}

func Start(mic *audio.Recorder) (*Session, error) {
	s, err := newSegment(time.Now(), false)
	if err != nil {
		return nil, err
	}
	if err = s.attach(mic); err != nil {
		s.aborted = true
		close(s.packets)
		<-s.result
		for _, file := range []string{"mic.wav", "remote.wav", "ready.json"} {
			os.Remove(filepath.Join(s.dir, file))
		}
		os.Remove(s.dir)
		return nil, err
	}
	return s, nil
}

func (s *Session) attach(mic *audio.Recorder) error {
	s.mic = mic
	var err error
	// Start the mic first. Never publish an output-only job if device setup fails.
	if err = mic.SetMeeting(func(t time.Time, b []byte) { s.push(false, t, b) }, s.Recording); err != nil {
		return err
	}
	s.closeOutput, err = audio.OpenOutput(func(t time.Time, b []byte) { s.push(true, t, b) })
	if err != nil {
		mic.SetMeeting(nil, nil)
		return err
	}
	return nil
}

// Capture callbacks never touch the filesystem. Lay out both streams on
// the same monotonic clock, including periods without loopback callbacks.
func (s *Session) write(files [2]*os.File) {
	var pos [2]int64
	var err error
	for p := range s.packets {
		i := 0
		if p.remote {
			i = 1
		}
		if err == nil {
			at := p.at.Milliseconds()*32 - int64(len(p.data))
			if at > pos[i]+rate/8 {
				pos[i] = at
			}
			if pos[i]+int64(len(p.data)) > 4_000_000_000 {
				err = errors.New("会议超过单轨容量")
			} else {
				_, err = files[i].WriteAt(p.data, 44+pos[i])
				pos[i] += int64(len(p.data))
				if !quiet(p.data) {
					s.levels[i].Store(time.Now().Unix())
				}
			}
			if err != nil {
				s.failed.Store(true)
			}
		}
		clear(p.data)
	}
	m := Manifest{Version: 1, ID: filepath.Base(s.dir), Started: s.start, Ended: time.Now(), Incomplete: s.missed.Load()}
	if !s.end.IsZero() {
		m.Ended = s.end
	}
	for i, f := range files {
		if s.levels[i].Load() == 0 && !s.automatic {
			m.Incomplete = true
		}
		if pos[i] > 0 && (!s.automatic || s.levels[i].Load() != 0) {
			if _, e := f.WriteAt(waveHeader(int(pos[i])), 0); err == nil {
				err = e
			}
			if e := f.Sync(); err == nil {
				err = e
			}
			m.Tracks = append(m.Tracks, Track{Source: []string{"mic", "remote"}[i], Path: filepath.Base(f.Name())})
		}
		if e := f.Close(); err == nil {
			err = e
		}
	}
	if err == nil && len(m.Tracks) == 0 {
		err = errors.New("未收到音频")
	}
	if err == nil && !s.aborted {
		b, _ := json.Marshal(m)
		err = storage.WriteAtomic(filepath.Join(s.dir, "ready.json"), b, false)
	}
	s.result <- err
}

func (s *Session) Stop() error {
	s.mic.SetMeeting(nil, nil)
	s.closeOutput()
	close(s.packets)
	return <-s.result
}
