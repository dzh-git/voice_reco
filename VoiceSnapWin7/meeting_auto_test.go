package main

import (
	"os"
	"path/filepath"
	"testing"
	"time"
	"voicesnap/internal/audio"
)

func TestAutoMeetingTrayDefaultAndPause(t *testing.T) {
	a, _, _, _, _ := testApp(t)
	defer a.cancel()
	tr := NewTray(a)
	checked := false
	tr.meetingMenu(func(id, flags uintptr, cn, en string) {
		if id == menuAuto {
			checked = flags == mfChecked
		}
	})
	if !checked {
		t.Fatal("automatic recording not checked")
	}
	a.setSuspended(true)
	if enabled, _, suspended := a.autoSettings(); !enabled || !suspended {
		t.Fatal("wrong state while sleeping")
	}
	a.setSuspended(false)
	a.cfg.AutoMeeting = false
	if enabled, _, suspended := a.autoSettings(); enabled || suspended {
		t.Fatal("manual opt-out lost")
	}
}

// Open the two real endpoints briefly, shorter than the trigger. No recording
// should be created. Exercise the same entry points as start and wake.
func TestAutoMeetingLocalDevices(t *testing.T) {
	if os.Getenv("VOICESNAP_AUDIO_TEST") != "1" {
		t.Skip("requires both audio devices")
	}
	a, _, _, _, _ := testApp(t)
	defer a.cancel()
	r := audio.NewRecorder()
	defer r.Close()
	a.recorder = r
	tr := NewTray(a)
	defer tr.stopMeeting()
	for i := 0; i < 2; i++ {
		a.setSuspended(false)
		tr.refreshAuto()
		if a.meet.live == nil {
			t.Fatal(a.meet.reason)
		}
		time.Sleep(250 * time.Millisecond)
		if a.meet.live.Recording() {
			t.Fatal("early trigger")
		}
		a.setSuspended(true)
		tr.stopMeeting()
		tr.refreshAuto()
		if a.meet.live != nil {
			t.Fatal("restarted during sleep")
		}
	}
	entries, err := os.ReadDir(filepath.Join(os.Getenv("LOCALAPPDATA"), "VoiceSnap", "MeetingCapture"))
	if err != nil || len(entries) != 0 {
		t.Fatal("unexpected recordings", err)
	}
}
