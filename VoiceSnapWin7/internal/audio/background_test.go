package audio

import (
	"os"
	"testing"
	"time"
)

func TestBackgroundSilenceBoundariesAndManualIsolation(t *testing.T) {
	out := make(chan Clip, 4)
	r := &Recorder{background: out}
	silence := make([]byte, 1600)
	speech := make([]byte, 1600)
	for i := 1; i < len(speech); i += 2 {
		speech[i] = 32
	}
	for range 700 {
		r.onData(silence)
	}
	if len(out) != 0 || len(r.pcmBuf) != 0 {
		t.Fatal("silence retained as speech")
	}
	r.onData(speech)
	for range 65 {
		r.onData(silence)
	}
	if len(out) != 0 {
		t.Fatal("three second thinking pause split the sentence")
	}
	r.onData(speech)
	for range 121 {
		r.onData(silence)
	}
	if len(out) != 1 {
		t.Fatal("missing short utterance")
	}
	first := <-out
	if len(first.PCM) > 6*BytesPerSecond || first.Start.IsZero() {
		t.Fatal("unbounded pre-roll or missing timestamp")
	}
	for range 2401 {
		r.onData(speech)
	}
	if len(out) != 1 || len((<-out).PCM) != 120*BytesPerSecond {
		t.Fatal("120 second bound failed")
	}
	r.beginManual()
	if len(out) != 1 {
		t.Fatal("did not seal pre-hotkey speech")
	}
	<-out
	r.onData(speech)
	if !r.HasVoiceActivity() || len(r.StopAndGetSamples()) != 800 {
		t.Fatal("manual input lost")
	}
	r.beginManual()
	r.onData(speech)
	r.Stop()
	if err := r.SetBackground(nil); err != nil || len(out) != 0 {
		t.Fatal("manual or cancelled speech leaked")
	}
}

func TestBackgroundFlushOnDisableAndOverflow(t *testing.T) {
	out := make(chan Clip, 1)
	r := &Recorder{background: out}
	for range 2 {
		r.background = out
		r.onData([]byte{0, 64})
		if err := r.SetBackground(nil); err != nil {
			t.Fatal(err)
		}
	}
	if len(out) != 1 || r.DroppedClips() != 1 {
		t.Fatal("flush or loss indicator failed")
	}
}

func TestMeetingRoutesOnlyNonManualFrames(t *testing.T) {
	var n int
	r := &Recorder{meeting: func(time.Time, []byte) { n++ }, background: make(chan Clip, 2)}
	r.onData([]byte{0, 64})
	r.beginManual()
	r.onData([]byte{0, 64})
	r.Stop()
	r.onData([]byte{0, 64})
	if n != 2 || len(r.background) != 0 || len(r.segment.PCM) != 0 {
		t.Fatal("overlapping capture")
	}
}

func TestStandbyAndBackgroundShareMic(t *testing.T) {
	active := false
	n := 0
	out := make(chan Clip, 2)
	r := &Recorder{meeting: func(time.Time, []byte) { n++ }, meetingActive: func() bool { return active }, background: out}
	r.onData([]byte{0, 64})
	if len(r.segment.PCM) == 0 {
		t.Fatal("standby took over background")
	}
	active = true
	r.onData([]byte{0, 64})
	if len(out) != 1 || len((<-out).PCM) != 2 || len(r.segment.PCM) != 0 {
		t.Fatal("active meeting did not seal background")
	}
	r.beginManual()
	r.onData([]byte{0, 64})
	r.Stop()
	active = false
	r.onData([]byte{0, 64})
	if n != 3 || len(r.segment.PCM) != 2 {
		t.Fatal("manual leaked or background did not resume")
	}
}

func TestLocalOutputDevice(t *testing.T) {
	if os.Getenv("VOICESNAP_AUDIO_TEST") != "1" {
		t.Skip("requires default playback device")
	}
	stop, err := OpenOutput(func(time.Time, []byte) {})
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(200 * time.Millisecond)
	stop()
}

func TestLocalSharedDevice(t *testing.T) {
	if os.Getenv("VOICESNAP_AUDIO_TEST") != "1" {
		t.Skip("requires microphone")
	}
	r := NewRecorder()
	defer r.Close()
	out := make(chan Clip, 8)
	if err := r.SetBackground(out); err != nil {
		t.Fatal(err)
	}
	device := r.device
	time.Sleep(300 * time.Millisecond)
	if err := r.Start(); err != nil {
		t.Fatal(err)
	}
	time.Sleep(300 * time.Millisecond)
	if len(r.StopAndGetSamples()) == 0 || device == nil || r.device != device {
		t.Fatal("shared capture failed")
	}
	if err := r.SetBackground(nil); err != nil || r.device != nil {
		t.Fatal("microphone still open")
	}
}

// Feed a day of 50 ms callbacks without opening a device or saving audio.
// Each minute contains 10 s of sound bracketed by silence.
func TestBackgroundSimulatedDay(t *testing.T) {
	if os.Getenv("VOICESNAP_SOAK_TEST") != "1" {
		t.Skip("opt-in long input test")
	}
	out := make(chan Clip, 1)
	r := &Recorder{background: out}
	quiet, loud := make([]byte, 1600), make([]byte, 1600)
	for i := 1; i < len(loud); i += 2 {
		loud[i] = 16
	}
	peak := 0
	for minute := 0; minute < 24*60; minute++ {
		for frame := 0; frame < 1200; frame++ {
			input := quiet
			if frame >= 400 && frame < 600 {
				input = loud
			}
			r.onData(input)
			peak = max(peak, len(r.segment.PCM))
		}
		if len(out) != 1 || len(r.pcmBuf) != 0 || len(r.segment.PCM) > 48000 || r.DroppedClips() != 0 {
			t.Fatalf("unexpected buffering at minute %d", minute)
		}
		c := <-out
		if len(c.PCM) != 384000 {
			t.Fatalf("got %d bytes at minute %d", len(c.PCM), minute)
		}
		clear(c.PCM)
	}
	t.Logf("24h synthetic callbacks, 1440 segments, peak active PCM %d bytes, zero drops", peak)
}
