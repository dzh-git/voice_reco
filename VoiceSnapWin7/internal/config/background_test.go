package config

import (
	"bytes"
	"encoding/json"
	"testing"
)

func TestBackgroundOptIn(t *testing.T) {
	cfg := Default()
	if err := json.Unmarshal([]byte(`{"HotkeyVK":161}`), cfg); err != nil {
		t.Fatal(err)
	}
	data, _ := json.Marshal(cfg)
	if bytes.Contains(data, []byte(`"BackgroundRecording":true`)) {
		t.Fatal("old config enabled capture")
	}
	if err := json.Unmarshal([]byte(`{"BackgroundRecording":true}`), cfg); err != nil {
		t.Fatal(err)
	}
	data, _ = json.Marshal(cfg)
	if !bytes.Contains(data, []byte(`"BackgroundRecording":true`)) || !cfg.DailyJournal || cfg.HotkeyVK != 161 {
		t.Fatal("background preference was lost or affected manual settings")
	}
}

func TestAutomaticMeetingsDefaultAndOptOut(t *testing.T) {
	for _, tc := range []struct {
		input   string
		enabled bool
	}{
		{"{}", true}, {`{"DailyJournal":false,"HotkeyVK":161}`, true},
		{`{"AutoMeeting":false,"MeetingMicPaused":true}`, false},
	} {
		cfg := Default()
		if err := json.Unmarshal([]byte(tc.input), cfg); err != nil {
			t.Fatal(err)
		}
		data, err := json.Marshal(cfg)
		if err != nil {
			t.Fatal(err)
		}
		var result map[string]any
		if err := json.Unmarshal(data, &result); err != nil || result["AutoMeeting"] != tc.enabled || result["BackgroundRecording"] != false || result["MeetingInbox"] != false {
			t.Fatal(tc.input, string(data))
		}
		if !tc.enabled && result["MeetingMicPaused"] != true {
			t.Fatal("mute lost")
		}
	}
}
