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
