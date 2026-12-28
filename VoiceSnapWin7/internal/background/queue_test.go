package background

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"voicesnap/internal/audio"
)

func TestQueueRestartFailureAndReplay(t *testing.T) {
	root := t.TempDir()
	t.Setenv("LOCALAPPDATA", root)
	start := time.Date(2026, 12, 31, 23, 59, 55, 0, time.FixedZone("east", 8*3600))
	q := &Queue{}
	clip := audio.Clip{Start: start, PCM: make([]byte, audio.BytesPerSecond)}
	clip.PCM[1] = 64
	if err := q.Add(clip); err != nil {
		t.Fatal(err)
	}
	q = &Queue{}
	if err := q.Restore(); err != nil {
		t.Fatal(err)
	}
	if n, d := q.Stats(); n != 1 || d != time.Second {
		t.Fatal(n, d)
	}
	if q.ProcessOne(func([]float32) (string, error) { return "", errors.New("busy") }) == nil {
		t.Fatal("recognition failure ignored")
	}
	folder := filepath.Join(root, "VoiceSnap", "Background")
	blocked := filepath.Join(folder, "2026-12-31.md")
	if err := os.MkdirAll(blocked, 0700); err != nil {
		t.Fatal(err)
	}
	recognize := func(x []float32) (string, error) {
		if len(x) != 16000 || x[0] != 0.5 {
			t.Fatal("wrong sample conversion")
		}
		return "<|zh|>今天的计划", nil
	}
	if q.ProcessOne(recognize) == nil {
		t.Fatal("discarded on failed journal write")
	}
	if err := os.Remove(blocked); err != nil {
		t.Fatal(err)
	}
	if err := q.ProcessOne(recognize); err != nil {
		t.Fatal(err)
	}
	if err := q.Add(clip); err != nil {
		t.Fatal(err)
	}
	if err := q.ProcessOne(recognize); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(blocked)
	if err != nil || strings.Count(string(data), "今天的计划") != 1 || !strings.Contains(string(data), "23:59") || strings.Contains(string(data), "<|zh|>") || strings.Contains(string(data), ".pcm") {
		t.Fatal("wrong capture date, text or duplicate after replay", err)
	}
	files, err := os.ReadDir(filepath.Join(root, "VoiceSnap", "Pending"))
	if err != nil || len(files) != 0 {
		t.Fatal("audio retained after success")
	}
}

func TestCapacityAndEmptyResult(t *testing.T) {
	t.Setenv("LOCALAPPDATA", t.TempDir())
	q := &Queue{limit: 4}
	clip := audio.Clip{Start: time.Now(), PCM: []byte{1, 2, 3, 4}}
	if err := q.Add(clip); err != nil {
		t.Fatal(err)
	}
	clip.Start = clip.Start.Add(time.Minute)
	if !errors.Is(q.Add(clip), ErrFull) {
		t.Fatal("exceeded queue cap")
	}
	if err := q.ProcessOne(func([]float32) (string, error) { return "<|zh|>", nil }); err != nil {
		t.Fatal(err)
	}
	if n, _ := q.Stats(); n != 0 {
		t.Fatal("empty decode stuck forever")
	}
	if err := q.Add(clip); err != nil {
		t.Fatal("did not recover space")
	}
}

func TestQueueRecoversIfEmptyDirectoryRemoved(t *testing.T) {
	root := t.TempDir()
	t.Setenv("LOCALAPPDATA", root)
	q := &Queue{}
	if err := q.Restore(); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(root, "VoiceSnap", "Pending")); err != nil {
		t.Fatal(err)
	}
	if err := q.Add(audio.Clip{Start: time.Now(), PCM: []byte{0, 32}}); err != nil {
		t.Fatal(err)
	}
}

func TestSchedule(t *testing.T) {
	for _, tc := range []struct {
		cpu           int
		idle, backlog time.Duration
		busy          bool
		want          Mode
	}{
		{20, 0, 0, false, Slow}, {30, 0, 0, false, Wait}, {55, time.Minute, 0, false, Continuous},
		{59, 0, 2 * time.Hour, false, Continuous}, {60, time.Hour, 3 * time.Hour, false, Wait},
		{10, time.Hour, 3 * time.Hour, true, Wait}, {-1, time.Hour, 0, false, Wait},
	} {
		if got := Schedule(tc.cpu, tc.idle, tc.backlog, tc.busy); got != tc.want {
			t.Errorf("%+v got %v", tc, got)
		}
	}
}
