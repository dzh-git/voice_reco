package main

import (
	"fmt"
	"time"

	"voicesnap/internal/audio"
	"voicesnap/internal/background"
	"voicesnap/internal/config"
	"voicesnap/internal/engine"
	"voicesnap/internal/logger"
	"voicesnap/internal/meeting"
)

// Status and preferences are protected by App.mu. Audio callbacks never
// take that lock. The queue owns its own synchronization.
type backgroundState struct {
	queue                       background.Queue
	captureChanged, workChanged chan struct{}
	suspended                   bool
	capture, work               string
	lost                        uint64
}

type backgroundRecorder interface {
	SetBackground(chan<- audio.Clip) error
	DroppedClips() uint64
}

func (a *App) startBackground(r backgroundRecorder) {
	a.bg.captureChanged = make(chan struct{}, 1)
	a.bg.workChanged = make(chan struct{}, 1)
	a.wg.Add(2)
	go func() { defer a.wg.Done(); a.captureLoop(r) }()
	go func() { defer a.wg.Done(); a.transcribeLoop() }()
}

func (a *App) notifyBackground() {
	for _, ch := range []chan struct{}{a.bg.captureChanged, a.bg.workChanged} {
		select {
		case ch <- struct{}{}:
		default:
		}
	}
}

func (a *App) toggleBackground() error {
	a.mu.Lock()
	a.cfg.BackgroundRecording = !a.cfg.BackgroundRecording
	err := config.Save(a.cfg)
	a.mu.Unlock()
	a.notifyBackground()
	return err
}

func (a *App) setSuspended(suspended bool) {
	a.mu.Lock()
	a.bg.suspended = suspended
	a.mu.Unlock()
	a.notifyBackground()
}

func (a *App) backgroundEnabled() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.cfg.BackgroundRecording && !a.bg.suspended && a.ctx.Err() == nil
}

func (a *App) backgroundMode(cpu int, idle time.Duration) background.Mode {
	a.mu.Lock()
	busy := !a.cfg.BackgroundRecording || a.bg.suspended || a.ctx.Err() != nil || a.eng == nil ||
		a.isRecording || a.isProcessing || a.hotkeyActive || a.isRecordingHotkey
	a.mu.Unlock()
	count, duration := a.bg.queue.Stats()
	if count == 0 {
		return background.Wait
	}
	return background.Schedule(cpu, idle, duration, busy)
}

func (a *App) backgroundStatus() (bool, string) {
	a.mu.Lock()
	enabled, capture, work, lost := a.cfg.BackgroundRecording, a.bg.capture, a.bg.work, a.bg.lost
	a.mu.Unlock()
	n, d := a.bg.queue.Stats()
	status := fmt.Sprintf("待转写 %d 段 · %s", n, d.Round(time.Second))
	if enabled {
		status = capture + " · " + status
		if work != "" {
			status += " · " + work
		}
	}
	if lost > 0 {
		status += fmt.Sprintf(" · 未保存 %d 段", lost)
	}
	return enabled, status
}

// A bounded channel keeps filesystem latency out of the mic callback.
// Flush the active clip, then drain completed clips before exit.
func (a *App) captureLoop(r backgroundRecorder) {
	clips := make(chan audio.Clip, 8)
	tick := time.NewTicker(5 * time.Second)
	defer tick.Stop()
	// Stop capture on a storage error and retain the bounded set of
	// in-flight clips in memory until writing succeeds or the app exits.
	var retry []audio.Clip
	drain := func() bool {
		for len(retry) > 0 {
			if err := a.bg.queue.Add(retry[0]); err != nil {
				return false
			}
			clear(retry[0].PCM)
			retry[0] = audio.Clip{}
			retry = retry[1:]
		}
		return true
	}
	update := func(state string) {
		lost := r.DroppedClips()
		a.mu.Lock()
		a.bg.capture, a.bg.lost = state, lost
		a.mu.Unlock()
	}
	refresh := func() {
		if !drain() {
			update("保存失败，暂停采集并重试")
			return
		}
		if !a.backgroundEnabled() {
			r.SetBackground(nil)
			update("已暂停")
			return
		}
		if err := a.bg.queue.Restore(); err != nil {
			r.SetBackground(nil)
			update("队列不可用，等待重试")
		} else if !a.bg.queue.RoomForClip() {
			r.SetBackground(nil)
			update("队列已满，暂停采集")
		} else if err := r.SetBackground(clips); err != nil {
			update("麦克风不可用，等待重试")
		} else {
			update("采集中")
		}
	}
	refresh()
	for {
		select {
		case <-a.ctx.Done():
			r.SetBackground(nil)
			close(clips)
			for c := range clips {
				retry = append(retry, c)
			}
			if !drain() {
				logger.Error("could not save pending clips on shutdown")
				for _, c := range retry {
					clear(c.PCM)
				}
			}
			return
		case <-a.bg.captureChanged:
			refresh()
		case <-tick.C:
			refresh()
		case c := <-clips:
			retry = append(retry, c)
			if !drain() {
				r.SetBackground(nil)
				update("保存失败，暂停采集并重试")
			} else if !a.bg.queue.RoomForClip() {
				refresh()
			}
		}
	}
}

func (a *App) setWork(status string) {
	a.mu.Lock()
	a.bg.work = status
	a.mu.Unlock()
}

// Refresh CPU load every five seconds. Before each queued clip, also
// recheck foreground activity, the hotkey, and the enable switch.
func (a *App) transcribeLoop() {
	var tasks meeting.Tasks
	var model engine.Engine
	release := func() {
		if model != nil {
			model.Close()
			model = nil
		}
	}
	defer release()
	var meter background.Meter
	var sampled, next, releaseAt time.Time
	cpu := -1
	timer := time.NewTimer(0)
	defer timer.Stop()
	for {
		select {
		case <-a.ctx.Done():
			return
		case <-a.bg.workChanged:
			tasks.Wake()
		case <-timer.C:
		}
		a.mu.Lock()
		watch, suspended := a.cfg.MeetingInbox, a.bg.suspended
		a.mu.Unlock()
		job := tasks.Next(watch)
		a.mu.Lock()
		a.meet.status = tasks.Status
		a.mu.Unlock()
		if suspended || job == nil && !a.backgroundEnabled() {
			release()
			a.setWork("")
			meter = background.Meter{}
			sampled, next = time.Time{}, time.Time{}
			timer.Reset(20 * time.Second)
			continue
		}
		if job != nil && !job.NeedsAudio() {
			tasks.Advance(nil)
			timer.Reset(0)
			continue
		}
		if time.Since(sampled) >= 5*time.Second {
			cpu = meter.Sample()
			sampled = time.Now()
		}
		mode := a.workMode(cpu, job != nil)
		if mode == background.Wait || time.Now().Before(next) {
			if job != nil && tasks.Status == "会议等待处理" {
				tasks.Status = "会议等待空闲转写"
			}
			n, _ := a.bg.queue.Stats()
			if n == 0 {
				a.setWork("")
			} else if !time.Now().Before(next) {
				a.setWork("等待空闲")
			}
			if time.Now().After(releaseAt) {
				release()
			}
			timer.Reset(time.Second)
			continue
		}
		if model == nil {
			a.setWork("加载后台模型")
			var err error
			model, err = engine.NewBackground()
			if err != nil {
				logger.Error("background engine failed")
				a.setWork("模型失败，稍后重试")
				if job != nil {
					tasks.Status = "后台模型加载失败，稍后重试"
				}
				next = time.Now().Add(time.Minute)
				timer.Reset(time.Second)
				continue
			}
		}
		releaseAt = time.Now().Add(2 * time.Minute)
		mode = a.workMode(cpu, job != nil)
		if mode == background.Wait {
			timer.Reset(time.Second)
			continue
		}
		if job != nil {
			tasks.Advance(model.Recognize)
			if mode == background.Slow {
				next = time.Now().Add(5 * time.Second)
			}
			timer.Reset(0)
			continue
		}
		a.setWork("转写中")
		if err := a.bg.queue.ProcessOne(model.Recognize); err != nil {
			logger.Error("background transcription failed")
			a.setWork("转写或写入失败，稍后重试")
			next = time.Now().Add(30 * time.Second)
		} else if mode == background.Slow {
			a.setWork("低速转写")
			next = time.Now().Add(5 * time.Second)
		} else {
			a.setWork("")
		}
		timer.Reset(0)
	}
}

func (a *App) workMode(cpu int, meetingJob bool) background.Mode {
	if !meetingJob {
		return a.backgroundMode(cpu, background.Idle())
	}
	a.mu.Lock()
	busy := a.bg.suspended || a.ctx.Err() != nil || a.eng == nil || a.isRecording || a.isProcessing || a.hotkeyActive || a.isRecordingHotkey
	a.mu.Unlock()
	return background.Schedule(cpu, background.Idle(), 0, busy)
}
