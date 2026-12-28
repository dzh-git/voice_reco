package audio

import "time"

const (
	BytesPerSecond = sampleRate * channels * bitsPerSample / 8
	MaxClipBytes   = 120 * BytesPerSecond
	preRoll        = 3 * BytesPerSecond / 2
	endSilence     = BytesPerSecond * 6
)

type Clip struct {
	Start time.Time
	PCM   []byte
}

// SetBackground also acts as a watchdog when called periodically with the
// same channel. Don't close the shared device during manual dictation.
func (r *Recorder) SetBackground(out chan<- Clip) error {
	r.lifecycle.Lock()
	defer r.lifecycle.Unlock()
	r.mu.Lock()
	manual := r.isRecording || r.meeting != nil
	stale := time.Since(r.lastFrame) > 10*time.Second
	if r.background != out || stale {
		r.flushLocked()
		r.background = out
	}
	r.mu.Unlock()
	if manual {
		return nil
	}
	if out == nil || stale {
		r.stopDevice()
	}
	if out == nil {
		return nil
	}
	return r.ensureDevice()
}

func (r *Recorder) DroppedClips() uint64 {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.dropped
}

// Idle PCM is bounded to 1.5 seconds. Start is zero until the first
// above-threshold frame. Only copy from malgo's borrowed callback buffer.
func (r *Recorder) feedLocked(now time.Time, pcm []byte, loud bool) {
	s := &r.segment
	for len(pcm) > 0 {
		if s.Start.IsZero() {
			if !loud {
				if len(pcm) >= preRoll {
					s.PCM = append(s.PCM[:0], pcm[len(pcm)-preRoll:]...)
				} else {
					if n := len(s.PCM) + len(pcm) - preRoll; n > 0 {
						s.PCM = s.PCM[:copy(s.PCM, s.PCM[n:])]
					}
					s.PCM = append(s.PCM, pcm...)
				}
				return
			}
			s.Start = now.Add(-time.Duration(len(s.PCM)+len(pcm)) * time.Second / BytesPerSecond)
		}
		n := min(MaxClipBytes-len(s.PCM), len(pcm))
		s.PCM = append(s.PCM, pcm[:n]...)
		pcm = pcm[n:]
		if loud {
			r.quiet = 0
		} else {
			r.quiet += n
		}
		if r.quiet >= endSilence || len(s.PCM) == MaxClipBytes {
			r.flushLocked()
		}
	}
}

// Transfer ownership to the writer. Never wait for disk or ASR here.
func (r *Recorder) flushLocked() {
	s := r.segment
	if r.quiet > BytesPerSecond/2 {
		keep := len(s.PCM) - r.quiet + BytesPerSecond/2
		clear(s.PCM[keep:])
		s.PCM = s.PCM[:keep]
	}
	r.segment = Clip{}
	r.quiet = 0
	if !s.Start.IsZero() {
		select {
		case r.background <- s:
			return
		default:
			r.dropped++
		}
	}
	clear(s.PCM)
}
