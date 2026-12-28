package main

import (
	"context"
	"fmt"
	"runtime"
	"sync"
	"sync/atomic"
	"time"
	"voicesnap/internal/audio"
	"voicesnap/internal/config"
	"voicesnap/internal/engine"
	"voicesnap/internal/hotkey"
	"voicesnap/internal/input"
	"voicesnap/internal/journal"
	"voicesnap/internal/logger"
	"voicesnap/internal/overlay"
	"voicesnap/internal/sound"
	"voicesnap/internal/textproc"
)

const appVersion = "2.5.0-offline"
const appName = "VoiceSnap Offline"

type audioRecorder interface {
	Start() error
	Stop()
	StopAndGetSamples() []float32
	HasVoiceActivity() bool
	Close()
}
type targetInput interface {
	CaptureTarget() uintptr
	IsTarget(uintptr) bool
	TypeTextAt(string, uintptr) error
}

type App struct {
	ctx               context.Context
	cancel            context.CancelFunc
	wg                sync.WaitGroup
	cfg               *config.Config
	recorder          audioRecorder
	eng               engine.Engine
	hk                hotkey.Listener
	paster            input.Paster
	indicator         overlay.Overlay
	tray              *Tray
	bg                backgroundState
	meet              meetingState
	mu                sync.Mutex
	isRecording       bool
	isProcessing      bool
	isRecordingHotkey bool
	hotkeyActive      bool
	suppressHotkey    bool
	isCombination     bool
	hideGen           uint64
	recordedAt        time.Time
	skipJournal       bool
	target            uintptr
}

func RunApp() error {
	ctx, cancel := context.WithCancel(context.Background())
	a := &App{ctx: ctx, cancel: cancel}
	cfg, err := config.Load()
	if err != nil {
		logger.Error("config load failed")
		cfg = config.Default()
		// An unreadable config may contain a previous opt-out.
		cfg.DailyJournal = false
		cfg.AutoMeeting = false
		messageBox(0, "配置读取失败，已暂停每日记录和自动会议记录。可在托盘菜单重新开启。", appName, mbOK|mbIconError)
	}
	a.cfg = cfg
	if !EnsureModel() {
		cancel()
		return fmt.Errorf("local model missing")
	}
	recorder := audio.NewRecorder()
	recorder.SetPreferredDevice(cfg.DeviceName)
	a.recorder = recorder
	a.hk = hotkey.New()
	a.paster = input.NewPaster()
	a.indicator = overlay.New()
	a.indicator.OnDragged(func(x, y int) {
		a.mu.Lock()
		defer a.mu.Unlock()
		a.cfg.IndicatorX = x
		a.cfg.IndicatorY = y
		config.Save(a.cfg)
	})
	// No app mutex or device stop in the native audio callback.
	recorder.OnVolume(func(vol float64) { a.indicator.SetVolume(vol) })
	a.startBackground(recorder)
	a.wg.Add(2)
	go func() { defer a.wg.Done(); a.hotkeyLoop() }()
	go func() { defer a.wg.Done(); a.initEngine() }()
	a.tray = NewTray(a)
	a.tray.Run()
	a.tray.stopMeeting()
	a.cleanup()
	return nil
}
func (a *App) hotkeyLoop() {
	ticker := time.NewTicker(20 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-a.ctx.Done():
			return
		case <-ticker.C:
			a.pollHotkey()
		}
	}
}

// A pause also excludes the current utterance, even if re-enabled before
// recognition finishes. The next recording takes a fresh snapshot.
func (a *App) setDailyJournal(enabled bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.cfg.DailyJournal = enabled
	if !enabled && (a.isRecording || a.isProcessing) {
		a.skipJournal = true
	}
}

func (a *App) pollHotkey() {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.ctx.Err() != nil || a.eng == nil || a.isRecordingHotkey {
		return
	}
	if a.isRecording && a.hk.IsKeyDown(0x1B) {
		a.stopLocked(true)
		return
	}
	down := a.hk.IsKeyDown(a.cfg.HotkeyVK)
	if a.isProcessing || a.suppressHotkey {
		a.suppressHotkey = down
		a.hotkeyActive = false
		return
	}
	if down {
		if !a.hotkeyActive {
			a.isCombination = false
		}
		a.hotkeyActive = true
		if a.hk.IsAnyOtherKeyPressed(a.cfg.HotkeyVK) {
			a.isCombination = true
		}
		return
	}
	if !a.hotkeyActive {
		return
	}
	a.hotkeyActive = false
	if a.isCombination || a.isProcessing {
		return
	}
	if a.isRecording {
		a.stopLocked(false)
	} else {
		a.startLocked()
	}
}
func (a *App) startLocked() {
	if a.isProcessing || a.isRecording || a.ctx.Err() != nil {
		return
	}
	if p, ok := a.paster.(targetInput); ok {
		a.target = p.CaptureTarget()
	}
	if err := a.recorder.Start(); err != nil {
		logger.Error("recording start failed")
		a.indicator.SetStatus(overlay.StatusError, "麦克风不可用")
		a.indicator.Show()
		a.delayedHide(2000)
		return
	}
	a.isRecording = true
	a.recordedAt = time.Now()
	a.skipJournal = !a.cfg.DailyJournal
	gen := atomic.AddUint64(&a.hideGen, 1)
	a.positionIndicatorAt(a.cfg.IndicatorX, a.cfg.IndicatorY)
	a.indicator.SetStatus(overlay.StatusRecording, "0:00")
	a.indicator.Show()
	if a.cfg.SoundFeedback {
		sound.PlayStart()
	}
	start := a.recordedAt
	a.wg.Add(1)
	go func() {
		defer a.wg.Done()
		ticker := time.NewTicker(time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-a.ctx.Done():
				return
			case <-ticker.C:
				a.mu.Lock()
				if !a.isRecording || atomic.LoadUint64(&a.hideGen) != gen {
					a.mu.Unlock()
					return
				}
				elapsed := int(time.Since(start).Seconds())
				a.indicator.SetStatus(overlay.StatusRecording, fmt.Sprintf("%d:%02d", elapsed/60, elapsed%60))
				// Bound in-memory recording to five minutes even if the hotkey is forgotten.
				if elapsed >= 300 {
					a.stopLocked(false)
				}
				a.mu.Unlock()
			}
		}
	}()
}
func (a *App) stopLocked(cancel bool) {
	if !a.isRecording {
		return
	}
	a.isRecording = false
	a.isProcessing = true
	a.wg.Add(1)
	go func() {
		defer a.wg.Done()
		defer func() { a.mu.Lock(); a.isProcessing = false; a.mu.Unlock() }()
		if cancel {
			a.recorder.Stop()
			a.indicator.SetStatus(overlay.StatusCancelled, "已取消")
			a.mu.Lock()
			enabled := a.cfg.SoundFeedback
			a.mu.Unlock()
			if enabled {
				sound.PlayCancel()
			}
			a.delayedHideIf(true, 1000)
			return
		}
		hasVoice := a.recorder.HasVoiceActivity()
		samples := a.recorder.StopAndGetSamples()
		a.indicator.SetStatus(overlay.StatusProcessing, "识别中")
		a.recognizeAndPaste(hasVoice, samples)
	}()
}
func wipeSamples(samples []float32) {
	for i := range samples {
		samples[i] = 0
	}
	runtime.KeepAlive(samples)
}
func (a *App) recognizeAndPaste(hasVoice bool, samples []float32) {
	defer wipeSamples(samples)
	a.mu.Lock()
	feedback, vk, autoHide, target, eng := a.cfg.SoundFeedback, a.cfg.HotkeyVK, a.cfg.AutoHide, a.target, a.eng
	start := a.recordedAt
	a.mu.Unlock()
	if start.IsZero() {
		start = time.Now()
	}
	if a.ctx.Err() != nil {
		return
	}
	if !hasVoice || len(samples) == 0 {
		a.indicator.SetStatus(overlay.StatusNoVoice, "无语音")
		a.delayedHideIf(autoHide, 1500)
		return
	}
	text, err := eng.Recognize(samples)
	if err != nil {
		logger.Error("recognition failed")
		a.inputError(autoHide, "识别失败")
		return
	}
	// Go strings cannot be reliably overwritten. Drop references on every exit.
	defer func() { text = "" }()
	text = textproc.PostProcess(text)
	if text == "" {
		a.indicator.SetStatus(overlay.StatusNoContent, "无内容")
		a.delayedHideIf(autoHide, 1500)
		return
	}
	inputFailure := a.sendText(text, vk, target)
	a.mu.Lock()
	save := a.cfg.DailyJournal && !a.skipJournal
	a.mu.Unlock()
	label := "完成"
	if save {
		status := "已发送"
		if inputFailure != "" {
			status = inputFailure
		}
		if err := journal.Append(start, text, status); err != nil {
			logger.Error("daily journal write failed")
			if inputFailure != "" {
				a.inputError(autoHide, "输入和记录均失败")
			} else {
				a.inputError(autoHide, "已发送，未存档")
			}
			return
		}
		label = "已发送，已记录"
	}
	if inputFailure != "" {
		a.inputError(autoHide, inputFailure)
		return
	}
	a.indicator.SetStatus(overlay.StatusDone, label)
	if feedback {
		sound.PlayDone()
	}
	a.delayedHideIf(autoHide, 1500)
}

// sendText returns a fixed failure label, never application or transcript data.
func (a *App) sendText(text string, vk int, target uintptr) string {
	if !a.waitForHotkeyRelease(vk) {
		return "未松键，未发送"
	}
	if a.ctx.Err() != nil {
		return "退出时未发送"
	}
	if p, ok := a.paster.(targetInput); ok && !p.IsTarget(target) {
		return "窗口已切换，未发送"
	}
	var inputErr error
	if p, ok := a.paster.(targetInput); ok {
		inputErr = p.TypeTextAt(text, target)
	} else {
		inputErr = a.paster.TypeText(text)
	}
	if inputErr != nil {
		logger.Error("Unicode input failed")
		return "输入失败"
	}
	return ""
}
func (a *App) inputError(autoHide bool, label string) {
	a.indicator.SetStatus(overlay.StatusError, label)
	a.delayedHideIf(autoHide, 2500)
}
func (a *App) waitForHotkeyRelease(vk int) bool {
	deadline := time.NewTimer(2 * time.Second)
	defer deadline.Stop()
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	for {
		if !a.hk.IsKeyDown(vk) {
			return true
		}
		select {
		case <-a.ctx.Done():
			return false
		case <-deadline.C:
			return false
		case <-ticker.C:
		}
	}
}
func (a *App) delayedHide(ms int) { a.delayedHideIf(a.cfg.AutoHide, ms) }
func (a *App) delayedHideIf(enabled bool, ms int) {
	if !enabled {
		return
	}
	gen := atomic.LoadUint64(&a.hideGen)
	// Caller is either the polling worker or a tracked processing worker.
	a.wg.Add(1)
	go func() {
		defer a.wg.Done()
		timer := time.NewTimer(time.Duration(ms) * time.Millisecond)
		defer timer.Stop()
		select {
		case <-a.ctx.Done():
			return
		case <-timer.C:
		}
		if atomic.LoadUint64(&a.hideGen) == gen {
			a.indicator.Hide()
		}
	}()
}
func (a *App) initEngine() {
	eng, err := engine.New()
	if err != nil {
		logger.Error("engine initialization failed")
		a.indicator.SetStatus(overlay.StatusError, "模型加载失败")
		a.indicator.Show()
		return
	}
	a.mu.Lock()
	if a.ctx.Err() != nil {
		a.mu.Unlock()
		eng.Close()
		return
	}
	a.eng = eng
	a.positionIndicatorAt(a.cfg.IndicatorX, a.cfg.IndicatorY)
	a.indicator.SetStatus(overlay.StatusReady, "按一下"+hotkey.GetKeyName(a.cfg.HotkeyVK)+"录音")
	a.indicator.Show()
	a.delayedHide(2500)
	a.mu.Unlock()
}
func (a *App) positionIndicatorAt(x, y int) {
	if x == 0 && y == 0 {
		x, y = getScreenCenter()
	}
	a.indicator.SetPosition(x, y)
}
func (a *App) cleanup() {
	a.mu.Lock()
	a.cancel()
	a.mu.Unlock()
	a.wg.Wait()
	if a.recorder != nil {
		a.recorder.Close()
	}
	if a.eng != nil {
		a.eng.Close()
	}
	if a.indicator != nil {
		a.indicator.Close()
	}
}
