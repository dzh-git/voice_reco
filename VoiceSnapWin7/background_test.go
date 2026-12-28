package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	sherpa "github.com/k2-fsa/sherpa-onnx-go/sherpa_onnx"
	"voicesnap/internal/audio"
	"voicesnap/internal/background"
	"voicesnap/internal/engine"
	"voicesnap/internal/meeting"
)

func TestMeetingLocalModel(t *testing.T) {
	wav := os.Getenv("VOICESNAP_JOURNAL_WAV")
	if wav == "" {
		t.Skip("requires model and sample")
	}
	a, _, _, p, _ := testApp(t)
	defer a.cancel()
	if err := meeting.Submit(wav); err != nil {
		t.Fatal(err)
	}
	q := meeting.Tasks{}
	j := q.Next(false)
	if j == nil {
		t.Fatal(q.Status)
	}
	bg, err := engine.NewBackground()
	if err != nil {
		t.Fatal(err)
	}
	defer bg.Close()
	q.Advance(bg.Recognize)
	b, err := os.ReadFile(j.Output)
	if err != nil || !strings.Contains(string(b), "【混合音轨】") || p.count != 0 {
		t.Fatal("meeting recognition failed", err, q.Status)
	}
	if _, err := os.Stat(wav); err != nil {
		t.Fatal("lost source", err)
	}
	if q.Next(false) != nil {
		t.Fatal("duplicate job")
	}
}

type memoryMic struct {
	out     chan<- audio.Clip
	changed chan bool
}

func TestMeetingInboxWithoutBackground(t *testing.T) {
	a, _, _, p, _ := testApp(t)
	a.cfg.BackgroundRecording = false
	a.cfg.MeetingInbox = true
	d := filepath.Join(os.Getenv("LOCALAPPDATA"), "VoiceSnap", "MeetingInbox", "demo")
	if err := os.MkdirAll(d, 0700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"meeting.vtt", "ready.json"} {
		b, err := os.ReadFile(filepath.Join("..", "examples", "meeting", "demo", name))
		if err != nil {
			t.Fatal(err)
		}
		if err = os.WriteFile(filepath.Join(d, name), b, 0600); err != nil {
			t.Fatal(err)
		}
	}
	a.startBackground(&memoryMic{changed: make(chan bool, 2)})
	defer a.cleanup()
	out := filepath.Join(os.Getenv("LOCALAPPDATA"), "VoiceSnap", "Meetings", "2026-12-27", "demo-meeting-001.md")
	deadline := time.Now().Add(5 * time.Second)
	for {
		b, err := os.ReadFile(out)
		if err == nil {
			s := string(b)
			for _, line := range []string{"【同事】蓝色样机什么时候交付？", "【本人】我负责周四交付。", "【同事】改到周五。", "【本人】好，周五交付。"} {
				_, rest, ok := strings.Cut(s, line)
				if !ok {
					t.Fatal("missing or misordered cue", string(b))
				}
				s = rest
			}
			if p.count != 0 || strings.Contains(string(b), "## ") {
				t.Fatal("unexpected input or extra heading")
			}
			return
		}
		if time.Now().After(deadline) {
			t.Fatal(err)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func (*memoryMic) DroppedClips() uint64 { return 0 }
func (m *memoryMic) SetBackground(ch chan<- audio.Clip) error {
	if ch != m.out {
		if ch == nil {
			m.out <- audio.Clip{Start: time.Now(), PCM: []byte{0, 40}}
		}
		m.out = ch
		m.changed <- (ch != nil)
	}
	return nil
}

func TestCapturePauseResumeAndExitDrain(t *testing.T) {
	a, _, _, _, _ := testApp(t)
	mic := &memoryMic{changed: make(chan bool, 8)}
	a.cfg.BackgroundRecording = true
	a.startBackground(mic)
	defer a.cleanup()
	expect := func(enabled bool) {
		t.Helper()
		select {
		case got := <-mic.changed:
			if got != enabled {
				t.Fatal("unexpected capture state")
			}
		case <-time.After(2 * time.Second):
			t.Fatal("worker did not respond")
		}
	}
	expect(true)
	a.setSuspended(true)
	expect(false)
	a.setSuspended(false)
	expect(true)
	a.cancel()
	a.wg.Wait()
	expect(false)
	if n, _ := a.bg.queue.Stats(); n != 2 {
		t.Fatalf("lost final audio, got %d", n)
	}
}

func TestCaptureRetriesTransientWriteFailure(t *testing.T) {
	a, _, _, _, _ := testApp(t)
	mic := &memoryMic{changed: make(chan bool, 8)}
	a.cfg.BackgroundRecording = true
	block := filepath.Join(os.Getenv("LOCALAPPDATA"), "VoiceSnap", "Pending", "capture.partial")
	if err := os.MkdirAll(block, 0700); err != nil {
		t.Fatal(err)
	}
	a.startBackground(mic)
	defer a.cleanup()
	select {
	case <-mic.changed:
	case <-time.After(2 * time.Second):
		t.Fatal("not started")
	}
	a.setSuspended(true)
	deadline := time.Now().Add(2 * time.Second)
	for {
		_, status := a.backgroundStatus()
		if strings.Contains(status, "保存失败") {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("failure not reported", status)
		}
		time.Sleep(10 * time.Millisecond)
	}
	if err := os.Remove(block); err != nil {
		t.Fatal(err)
	}
	a.setSuspended(false)
	for {
		if n, _ := a.bg.queue.Stats(); n == 1 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("failed clip was not retried")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestBackgroundDoesNotSendOrBlockManual(t *testing.T) {
	a, _, _, p, _ := testApp(t)
	defer a.cancel()
	if a.backgroundMode(0, time.Hour) != background.Wait {
		t.Fatal("not opted in")
	}
	a.cfg.BackgroundRecording = true
	clip := audio.Clip{Start: time.Now(), PCM: []byte{0, 32}}
	if err := a.bg.queue.Add(clip); err != nil {
		t.Fatal(err)
	}
	for _, busy := range []string{"recording", "processing", "suspended", "hotkey"} {
		a.isRecording = busy == "recording"
		a.isProcessing = busy == "processing"
		a.bg.suspended = busy == "suspended"
		a.hotkeyActive = busy == "hotkey"
		if a.backgroundMode(0, time.Hour) != background.Wait {
			t.Fatal(busy)
		}
	}
	a.hotkeyActive = false
	if a.backgroundMode(15, 0) != background.Slow {
		t.Fatal("no opportunistic processing")
	}
	if err := a.bg.queue.ProcessOne(a.eng.Recognize); err != nil {
		t.Fatal(err)
	}
	if p.count != 0 || a.isProcessing || a.isRecording {
		t.Fatal("background altered manual state")
	}
	if _, err := os.Stat(filepath.Join(os.Getenv("LOCALAPPDATA"), "VoiceSnap", "Daily")); !os.IsNotExist(err) {
		t.Fatal("background leaked into Daily")
	}
}

func TestBackgroundLocalModel(t *testing.T) {
	wav := os.Getenv("VOICESNAP_JOURNAL_WAV")
	if wav == "" {
		t.Skip("requires model and sample")
	}
	a, _, _, p, _ := testApp(t)
	defer a.cancel()
	t.Setenv("VOICESNAP_PROVIDER", "cpu")
	manual, err := engine.New()
	if err != nil {
		t.Fatal(err)
	}
	defer manual.Close()
	a.eng = manual
	bg, err := engine.NewBackground()
	if err != nil {
		t.Fatal(err)
	}
	defer bg.Close()
	w := sherpa.ReadWave(wav)
	if w == nil || w.SampleRate != 16000 {
		t.Fatal("invalid sample")
	}
	pcm := samplePCM(w.Samples)
	start := time.Date(2026, 12, 31, 20, 45, 32, 0, time.Local)
	if err := a.bg.queue.Add(audio.Clip{Start: start, PCM: pcm}); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- a.bg.queue.ProcessOne(bg.Recognize) }()
	a.recognizeAndPaste(true, w.Samples)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(os.Getenv("LOCALAPPDATA"), "VoiceSnap", "Background", "2026-12-31.md"))
	if err != nil || !strings.Contains(string(data), "20:45") || !strings.Contains(string(data), p.sent) || p.sent == "" || p.count != 1 {
		t.Fatal("simultaneous manual/background inference failed", err)
	}
}

func TestBackgroundAutoLocalModel(t *testing.T) {
	wav := os.Getenv("VOICESNAP_JOURNAL_WAV")
	if wav == "" {
		t.Skip("requires model, sample and low Windows CPU load")
	}
	a, _, _, p, _ := testApp(t)
	defer a.cancel()
	w := sherpa.ReadWave(wav)
	if w == nil || w.SampleRate != 16000 {
		t.Fatal("invalid sample")
	}
	pcm := samplePCM(w.Samples)
	start := time.Date(2026, 12, 31, 20, 45, 32, 0, time.Local)
	old := &background.Queue{}
	if err := old.Add(audio.Clip{Start: start, PCM: pcm}); err != nil {
		t.Fatal(err)
	}
	a.ctx, a.cancel = context.WithTimeout(a.ctx, 45*time.Second)
	a.cfg.BackgroundRecording = true
	mic := &memoryMic{changed: make(chan bool, 8)}
	a.startBackground(mic)
	defer a.cleanup()
	select {
	case <-mic.changed:
	case <-a.ctx.Done():
		t.Fatal("capture did not start")
	}
	for {
		if n, _ := a.bg.queue.Stats(); n == 0 {
			break
		}
		select {
		case <-a.ctx.Done():
			_, s := a.backgroundStatus()
			t.Fatal("automatic job timed out", s)
		case <-time.After(100 * time.Millisecond):
		}
	}
	data, err := os.ReadFile(filepath.Join(os.Getenv("LOCALAPPDATA"), "VoiceSnap", "Background", "2026-12-31.md"))
	if err != nil || !strings.Contains(string(data), "20:45") || p.count != 0 {
		t.Fatal("automatic transcription failed", err)
	}
}

func samplePCM(samples []float32) []byte {
	pcm := make([]byte, len(samples)*2)
	for i, x := range samples {
		v := int16(x * 32767)
		pcm[2*i] = byte(v)
		pcm[2*i+1] = byte(v >> 8)
	}
	return pcm
}
