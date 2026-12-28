package audio

import (
	"github.com/gen2brain/malgo"
	"time"
)

// An active meeting owns the non-dictation mic frames. This leaves the
// background setting intact without writing the same speech to two journals.
func (r *Recorder) SetMeeting(sink func(time.Time, []byte), active func() bool) error {
	r.lifecycle.Lock()
	defer r.lifecycle.Unlock()
	if sink != nil {
		if err := r.ensureDevice(); err != nil {
			return err
		}
	}
	r.mu.Lock()
	r.flushLocked()
	r.meeting = sink
	r.meetingActive = active
	stop := sink == nil && !r.isRecording && r.background == nil
	r.mu.Unlock()
	if stop {
		r.stopDevice()
	}
	return nil
}

// Default shared playback endpoint only. Process-specific capture belongs
// in an approved adapter and must not silently fall back to this source.
func OpenOutput(sink func(time.Time, []byte)) (func(), error) {
	ctx, err := malgo.InitContext([]malgo.Backend{malgo.BackendWasapi}, malgo.ContextConfig{}, nil)
	if err != nil {
		return nil, err
	}
	release := func() { ctx.Uninit(); ctx.Free() }
	cfg := malgo.DefaultDeviceConfig(malgo.Loopback)
	cfg.Capture.Format = malgo.FormatS16
	cfg.Capture.Channels = 1
	cfg.SampleRate = sampleRate
	cfg.PeriodSizeInMilliseconds = 50
	d, err := malgo.InitDevice(ctx.Context, cfg, malgo.DeviceCallbacks{
		Data: func(_, input []byte, _ uint32) { sink(time.Now(), input) },
	})
	if err != nil {
		release()
		return nil, err
	}
	closeDevice := func() { d.Uninit(); release() }
	if err = d.Start(); err != nil {
		closeDevice()
		return nil, err
	}
	return closeDevice, nil
}
