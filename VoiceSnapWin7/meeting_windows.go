package main

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"syscall"
	"time"
	"unsafe"
	"voicesnap/internal/audio"
	"voicesnap/internal/config"
	"voicesnap/internal/meeting"
)

type meetingState struct {
	live     *meeting.Session // tray thread only
	status   string           // under App.mu
	retry    time.Time
	reason   string
	starting bool
}

const (
	menuImport = 1020 + iota
	menuInbox
	menuWatch
	menuReviews
	menuRecord
	menuMic
	menuAuto
	menuFlush
)

func (a *App) autoSettings() (enabled, muted, suspended bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.cfg.AutoMeeting, a.cfg.MeetingMicPaused, a.bg.suspended || a.ctx.Err() != nil
}

// All starts/stops and retry decisions stay on the native message thread.
func (t *Tray) refreshAuto() {
	a := t.app
	m := &a.meet
	enabled, muted, suspended := a.autoSettings()
	if !enabled || suspended || m.starting || t.exiting {
		return
	}
	if m.live != nil {
		if !m.live.Failed() {
			t.updateTip(nimModify)
			return
		}
		t.stopMeeting()
		return
	}
	if time.Now().Before(m.retry) {
		return
	}
	mic, ok := a.recorder.(*audio.Recorder)
	if !ok {
		return
	}
	m.starting = true
	live, err := meeting.StartAutomatic(mic, muted)
	m.starting = false
	if err != nil {
		m.unavailable(err)
	} else {
		m.live = live
		m.reason = ""
	}
	t.updateTip(nimModify)
}

func (m *meetingState) unavailable(err error) {
	m.retry = time.Now().Add(30 * time.Second)
	m.reason = "自动会议记录暂停 · 检查音频设备和磁盘，稍后重试"
	if errors.Is(err, meeting.ErrCapacity) {
		m.reason = "自动会议记录暂停 · 请清理会议暂存或磁盘空间"
	}
}

func (t *Tray) meetingMenu(item func(uintptr, uintptr, string, string)) {
	a := t.app
	a.mu.Lock()
	watch, status, auto := a.cfg.MeetingInbox, a.meet.status, a.cfg.AutoMeeting
	a.mu.Unlock()
	autoFlag := uintptr(0)
	if auto {
		autoFlag = mfChecked
	} else if a.meet.live != nil {
		autoFlag = mfGrayed
	}
	item(menuAuto, autoFlag, "自动会议记录（麦克风和默认播放设备）", "Auto Meetings (Mic + Default Output)")
	item(menuImport, 0, "导入会议文件…", "Import Meeting File…")
	if a.meet.live != nil {
		if !auto {
			item(menuRecord, 0, "停止会议并转写", "Stop Meeting and Transcribe")
		} else if a.meet.live.Recording() {
			item(menuFlush, 0, "结束本场并转写，继续自动记录", "Finish This Meeting and Keep Auto On")
		} else {
			item(0, mfGrayed, "自动待命 · 等待电脑持续出声", "Listening for Sustained Playback")
		}
		item(0, mfGrayed, a.meet.live.Status(), a.meet.live.Status())
		if a.meet.live.Muted() {
			item(menuMic, 0, "恢复会议麦克风", "Resume Meeting Mic")
		} else {
			item(menuMic, 0, "暂停会议麦克风", "Pause Meeting Mic")
		}
	} else if auto {
		item(0, mfGrayed, a.meet.reason, a.meet.reason)
	} else {
		item(menuRecord, 0, "开始会议录音…", "Record Meeting…")
	}
	if status != "" {
		item(0, mfGrayed, status, status)
	}
	item(menuReviews, 0, "打开会议记录", "Open Meeting Notes")
	item(menuInbox, 0, "打开会议导入目录", "Open Meeting Inbox")
	flag := uintptr(0)
	if watch {
		flag = mfChecked
	}
	item(menuWatch, flag, "自动导入就绪的会议", "Watch Meeting Inbox")
}

func (t *Tray) stopMeeting() {
	a := t.app
	if a.meet.live == nil {
		return
	}
	err := a.meet.live.Stop()
	a.meet.live = nil
	auto, _, _ := a.autoSettings()
	if err != nil && auto {
		a.meet.unavailable(err)
	}
	t.updateTip(nimModify)
	a.notifyBackground()
	if err != nil && !auto {
		messageBox(t.hwnd, "会议保存失败。请检查磁盘空间及 MeetingCapture 中的临时文件。", appName, mbIconError)
	}
}

func (t *Tray) handleMeeting(cmd uintptr) {
	a := t.app
	switch cmd {
	case menuAuto:
		a.mu.Lock()
		a.cfg.AutoMeeting = !a.cfg.AutoMeeting
		enabled := a.cfg.AutoMeeting
		err := config.Save(a.cfg)
		a.mu.Unlock()
		a.meet.retry = time.Time{}
		a.meet.reason = ""
		if enabled {
			t.refreshAuto()
		} else {
			t.stopMeeting()
			t.updateTip(nimModify)
		}
		if err != nil {
			messageBox(t.hwnd, "自动会议设置仅本次生效，重启后请检查设置。", appName, mbIconError)
		}
	case menuFlush:
		if a.meet.live != nil {
			a.meet.live.Flush()
		}
	case menuImport:
		path, err := pickMeeting(t.hwnd)
		if err == nil && path == "" {
			return
		}
		if err == nil {
			err = meeting.Submit(path)
		}
		if err != nil {
			messageBox(t.hwnd, "无法提交。请选择本机 TXT、SRT、VTT、WAV 或 ready.json。", appName, mbIconError)
			return
		}
		a.mu.Lock()
		a.meet.status = "已提交会议，等待导入"
		a.mu.Unlock()
		a.notifyBackground()
	case menuInbox, menuReviews:
		name := "Meetings"
		if cmd == menuInbox {
			name = "MeetingInbox"
		}
		dir, err := meeting.Folder(name)
		program := filepath.Join(os.Getenv("SystemRoot"), "explorer.exe")
		if err == nil && filepath.IsAbs(program) {
			c := exec.Command(program, dir)
			if c.Start() == nil {
				go c.Wait()
				return
			}
		}
		messageBox(t.hwnd, "无法打开会议目录", appName, mbIconError)
	case menuWatch:
		a.mu.Lock()
		a.cfg.MeetingInbox = !a.cfg.MeetingInbox
		err := config.Save(a.cfg)
		a.mu.Unlock()
		a.notifyBackground()
		if err != nil {
			messageBox(t.hwnd, "自动导入设置仅本次生效", appName, mbIconError)
		}
	case menuMic:
		if a.meet.live != nil {
			a.meet.live.ToggleMic()
			a.mu.Lock()
			var err error
			if a.cfg.AutoMeeting {
				a.cfg.MeetingMicPaused = a.meet.live.Muted()
				err = config.Save(a.cfg)
			}
			a.mu.Unlock()
			t.updateTip(nimModify)
			if err != nil {
				messageBox(t.hwnd, "麦克风设置仅本次生效。", appName, mbIconError)
			}
		}
	case menuRecord:
		if a.meet.live != nil {
			t.stopMeeting()
			return
		}
		if messageBox(t.hwnd, "将录制麦克风和 Windows 默认播放设备的全部声音，包括其他应用。会议软件静音不会暂停本地麦克风。请确认允许记录，并检查会议声音使用默认设备。建议使用耳机。\n\n开始录制？", appName, 0x124) != 6 {
			return
		}
		mic, ok := a.recorder.(*audio.Recorder)
		if !ok {
			return
		}
		live, err := meeting.Start(mic)
		if err != nil {
			messageBox(t.hwnd, "会议未启动，请检查麦克风、默认播放设备和本地目录权限。", appName, mbIconError)
			return
		}
		a.meet.live = live
		t.updateTip(nimModify)
	}
}

// OPENFILENAMEW for the native 64-bit Windows file picker.
type openFileName struct {
	Size                                 uint32
	Owner, Instance                      uintptr
	Filter, Custom                       *uint16
	MaxCustom, Index                     uint32
	File                                 *uint16
	MaxFile                              uint32
	FileTitle                            *uint16
	MaxTitle                             uint32
	InitialDir, Title                    *uint16
	Flags                                uint32
	FileOffset, FileExtension            uint16
	DefExt                               *uint16
	CustomData, Hook, Template, Reserved uintptr
	Reserved2, FlagsEx                   uint32
}

func pickMeeting(owner uintptr) (string, error) {
	dll := syscall.NewLazyDLL("comdlg32.dll")
	buf := make([]uint16, 32768)
	filter := syscall.StringToUTF16("会议文件 (*.txt, *.srt, *.vtt, *.wav, ready.json)")
	filter = append(filter, syscall.StringToUTF16("*.txt;*.srt;*.vtt;*.wav;ready.json")...)
	filter = append(filter, 0)
	of := openFileName{Owner: owner, Filter: &filter[0], File: &buf[0], MaxFile: uint32(len(buf)), Flags: 0x1000 | 0x800 | 0x8 | 0x4 | 0x2000000}
	of.Size = uint32(unsafe.Sizeof(of))
	ok, _, _ := dll.NewProc("GetOpenFileNameW").Call(uintptr(unsafe.Pointer(&of)))
	runtime.KeepAlive(of)
	if ok == 0 {
		code, _, _ := dll.NewProc("CommDlgExtendedError").Call()
		if code != 0 {
			return "", syscall.Errno(code)
		}
		return "", nil
	}
	return syscall.UTF16ToString(buf), nil
}
