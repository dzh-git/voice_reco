package main

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	sherpa "github.com/k2-fsa/sherpa-onnx-go/sherpa_onnx"
	"voicesnap/internal/config"
	"voicesnap/internal/engine"
	"voicesnap/internal/overlay"
)

type fakeRecorder struct {
	starts  int
	samples []float32
}

func (r *fakeRecorder) Start() error                 { r.starts++; return nil }
func (*fakeRecorder) Stop()                          {}
func (r *fakeRecorder) StopAndGetSamples() []float32 { return r.samples }
func (*fakeRecorder) HasVoiceActivity() bool         { return true }
func (*fakeRecorder) Close()                         {}

type fakeEngine struct{}

func (*fakeEngine) Recognize([]float32) (string, error) { return "中文测试内容。", nil }
func (*fakeEngine) Close()                              {}
func (*fakeEngine) HardwareInfo() string                { return "test" }

type fakeKeys struct {
	down   bool
	combo  bool
	escape bool
}

func (k *fakeKeys) IsKeyDown(vk int) bool {
	if vk == 0x1b {
		return k.escape
	}
	return k.down
}
func (k *fakeKeys) IsAnyOtherKeyPressed(int) bool { return k.combo }

type fakePaster struct {
	count    int
	sent     string
	fail     bool
	targetOK bool
}

func (p *fakePaster) TypeText(text string) error {
	p.count++
	p.sent = text
	if p.fail {
		return errors.New("test failure")
	}
	return nil
}

// Opt in with the bundled zh.wav and the local model beside the test binary.
// Never dispatch synthetic keystrokes to the user's foreground application.
func TestDailyJournalLocalModel(t *testing.T) {
	wav := os.Getenv("VOICESNAP_JOURNAL_WAV")
	if wav == "" {
		t.Skip("requires bundled test WAV and model")
	}
	a, _, _, p, _ := testApp(t)
	defer a.cancel()
	t.Setenv("VOICESNAP_PROVIDER", "cpu")
	eng, err := engine.New()
	if err != nil {
		t.Fatal(err)
	}
	defer eng.Close()
	a.eng = eng
	a.recordedAt = time.Date(2026, 12, 31, 12, 34, 56, 0, time.Local)
	wave := sherpa.ReadWave(wav)
	if wave == nil || wave.SampleRate != 16000 {
		t.Fatal("expected 16 kHz WAV")
	}
	a.recognizeAndPaste(true, wave.Samples)
	data, err := os.ReadFile(filepath.Join(os.Getenv("LOCALAPPDATA"), "VoiceSnap", "Daily", "2026-12-31.md"))
	if err != nil {
		t.Fatal(err)
	}
	if p.count != 1 || p.sent == "" || strings.Count(string(data), p.sent) != 1 || !strings.Contains(string(data), "12:34:56 · 已发送") {
		t.Fatal("journal did not capture exactly the text sent by the local model pipeline")
	}
	for _, v := range wave.Samples {
		if v != 0 {
			t.Fatal("audio was not wiped")
		}
	}
}
func (*fakePaster) Paste(string) error      { panic("clipboard path must not run") }
func (*fakePaster) CaptureTarget() uintptr  { return 1 }
func (p *fakePaster) IsTarget(uintptr) bool { return p.targetOK }
func (p *fakePaster) TypeTextAt(text string, target uintptr) error {
	if !p.IsTarget(target) {
		return errors.New("target changed")
	}
	return p.TypeText(text)
}

type fakeOverlay struct {
	mu     sync.Mutex
	status overlay.Status
}

func (*fakeOverlay) Show() {}
func (*fakeOverlay) Hide() {}
func (o *fakeOverlay) SetStatus(s overlay.Status, _ string) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.status = s
}
func (*fakeOverlay) SetVolume(float64)        {}
func (*fakeOverlay) SetPosition(int, int)     {}
func (*fakeOverlay) GetPosition() (int, int)  { return 0, 0 }
func (*fakeOverlay) OnDragged(func(int, int)) {}
func (*fakeOverlay) Close()                   {}
func testApp(t *testing.T) (*App, *fakeRecorder, *fakeKeys, *fakePaster, *fakeOverlay) {
	t.Helper()
	t.Setenv("LOCALAPPDATA", t.TempDir())
	ctx, cancel := context.WithCancel(context.Background())
	r, k, p, o := &fakeRecorder{samples: []float32{0.1, 0.2}}, &fakeKeys{}, &fakePaster{targetOK: true}, &fakeOverlay{}
	cfg := config.Default()
	cfg.SoundFeedback = false
	cfg.AutoHide = false
	return &App{ctx: ctx, cancel: cancel, cfg: cfg, recorder: r, hk: k, paster: p, eng: &fakeEngine{}, indicator: o}, r, k, p, o
}
func TestTapTwiceRecordsAndInputsOnce(t *testing.T) {
	a, r, k, p, o := testApp(t)
	k.down = true
	a.pollHotkey()
	a.pollHotkey()
	k.down = false
	a.pollHotkey()
	if !a.isRecording || r.starts != 1 {
		t.Fatal("first tap did not start")
	}
	k.down = true
	a.pollHotkey()
	a.pollHotkey()
	k.down = false
	a.pollHotkey()
	a.wg.Wait()
	defer a.cancel()
	if a.isRecording || a.isProcessing {
		t.Fatal("second tap did not stop")
	}
	if p.count != 1 || o.status != overlay.StatusDone {
		t.Fatal("result was not input exactly once")
	}
	for _, v := range r.samples {
		if v != 0 {
			t.Fatal("PCM not wiped")
		}
	}
}
func TestInputFailureDoesNotRetryOrReportSuccess(t *testing.T) {
	a, _, _, p, o := testApp(t)
	defer a.cancel()
	p.fail = true
	samples := []float32{0.5}
	a.recognizeAndPaste(true, samples)
	if p.count != 1 || o.status != overlay.StatusError || samples[0] != 0 {
		t.Fatal("input failure mishandled")
	}
}
func TestChangedTargetPreventsInput(t *testing.T) {
	a, _, _, p, o := testApp(t)
	defer a.cancel()
	p.targetOK = false
	a.recognizeAndPaste(true, []float32{0.5})
	if p.count != 0 || o.status != overlay.StatusError {
		t.Fatal("text entered changed window")
	}
}
func TestBusyAndCombinationsDoNotStartRecording(t *testing.T) {
	a, r, k, _, _ := testApp(t)
	defer a.cancel()
	a.isProcessing = true
	k.down = true
	a.pollHotkey()
	k.down = false
	a.pollHotkey()
	a.isProcessing = false
	k.combo = true
	k.down = true
	a.pollHotkey()
	k.down = false
	a.pollHotkey()
	if r.starts != 0 {
		t.Fatal("started during processing or shortcut combination")
	}
}

func TestBusyOriginPressRemainsSuppressedAfterCompletion(t *testing.T) {
	a, r, k, _, _ := testApp(t)
	defer a.cancel()
	a.isProcessing = true
	k.down = true
	a.pollHotkey()
	a.isProcessing = false
	a.pollHotkey()
	k.down = false
	a.pollHotkey()
	a.cancel()
	a.wg.Wait()
	if r.starts != 0 {
		t.Fatal("busy-origin held hotkey started an unexpected recording")
	}
}

func TestDailyJournalKeepsEveryResultIncludingInputFailures(t *testing.T) {
	a, _, _, p, _ := testApp(t)
	defer a.cancel()
	a.recordedAt = time.Date(2026, 12, 31, 23, 59, 59, 0, time.Local)
	for _, tc := range []struct{ targetOK, fail bool }{{true, false}, {true, false}, {false, false}, {true, true}} {
		p.targetOK, p.fail = tc.targetOK, tc.fail
		a.recognizeAndPaste(true, []float32{0.5})
	}
	path := filepath.Join(os.Getenv("LOCALAPPDATA"), "VoiceSnap", "Daily", "2026-12-31.md")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	s := string(data)
	if strings.Count(s, "中文测试内容。") != 4 || strings.Count(s, "已发送") != 2 ||
		!strings.Contains(s, "窗口已切换") || !strings.Contains(s, "输入失败") {
		t.Fatalf("missing, duplicate or incorrectly labeled entries: %s", s)
	}
}

func TestDailyJournalFailureStillSendsOnceAndWarns(t *testing.T) {
	a, _, _, p, o := testApp(t)
	defer a.cancel()
	if err := os.WriteFile(filepath.Join(os.Getenv("LOCALAPPDATA"), "VoiceSnap"), []byte("blocked"), 0600); err != nil {
		t.Fatal(err)
	}
	a.recognizeAndPaste(true, []float32{0.2})
	if p.count != 1 || o.status != overlay.StatusError {
		t.Fatal("write failure was silent or interrupted input")
	}
}

type resultEngine struct {
	fakeEngine
	text string
	err  error
}

func (e resultEngine) Recognize([]float32) (string, error) { return e.text, e.err }

func TestDailyJournalPauseAndResume(t *testing.T) {
	a, _, _, p, _ := testApp(t)
	defer a.cancel()
	a.recordedAt = time.Date(2027, 1, 1, 0, 0, 1, 0, time.Local)
	if err := json.Unmarshal([]byte(`{"DailyJournal":false}`), a.cfg); err != nil {
		t.Fatal(err)
	}
	a.recognizeAndPaste(true, []float32{1})
	if _, err := os.Stat(filepath.Join(os.Getenv("LOCALAPPDATA"), "VoiceSnap")); !os.IsNotExist(err) || p.count != 1 {
		t.Fatal("paused journal must not touch files or prevent typing")
	}
	if err := json.Unmarshal([]byte(`{"DailyJournal":true}`), a.cfg); err != nil {
		t.Fatal(err)
	}
	a.eng = &resultEngine{text: "<|zh|>好"}
	a.recognizeAndPaste(true, []float32{1})
	path := filepath.Join(os.Getenv("LOCALAPPDATA"), "VoiceSnap", "Daily", "2027-01-01.md")
	data, err := os.ReadFile(path)
	if err != nil || !strings.Contains(string(data), "好") || strings.Contains(string(data), "<|zh|>") || strings.Contains(string(data), "中文测试内容") {
		t.Fatalf("expected only the new, processed one-character entry: %q, %v", data, err)
	}
}

func TestPauseDuringRecordingProtectsWholeUtterance(t *testing.T) {
	a, _, k, p, _ := testApp(t)
	defer a.cancel()
	tap := func() {
		k.down = true
		a.pollHotkey()
		k.down = false
		a.pollHotkey()
	}
	tap()
	a.setDailyJournal(false)
	a.setDailyJournal(true)
	tap()
	a.wg.Wait()
	if _, err := os.Stat(filepath.Join(os.Getenv("LOCALAPPDATA"), "VoiceSnap")); !os.IsNotExist(err) || p.count != 1 {
		t.Fatal("recording spanning pause was saved or not typed")
	}
	tap()
	tap()
	a.wg.Wait()
	files, err := os.ReadDir(filepath.Join(os.Getenv("LOCALAPPDATA"), "VoiceSnap", "Daily"))
	if err != nil || len(files) != 1 || p.count != 2 {
		t.Fatal("next recording did not resume")
	}
}

func TestDailyJournalSkipsCancelledSilentEmptyAndUnrecognized(t *testing.T) {
	a, _, k, _, _ := testApp(t)
	defer a.cancel()
	k.down = true
	a.pollHotkey()
	k.down = false
	a.pollHotkey()
	k.escape = true
	a.pollHotkey()
	a.wg.Wait()
	a.recognizeAndPaste(false, []float32{1})
	a.eng = &resultEngine{text: "<|zh|>嗯"}
	a.recognizeAndPaste(true, []float32{1})
	a.eng = &resultEngine{err: errors.New("recognition failure")}
	a.recognizeAndPaste(true, []float32{1})
	if _, err := os.Stat(filepath.Join(os.Getenv("LOCALAPPDATA"), "VoiceSnap")); !os.IsNotExist(err) {
		t.Fatal("no usable transcript should produce no file")
	}
}
