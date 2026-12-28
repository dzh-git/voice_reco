package meeting

import (
	"encoding/binary"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func put(t *testing.T, dir, name, s string) string {
	t.Helper()
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, []byte(s), 0600); err != nil {
		t.Fatal(err)
	}
	return p
}
func manifest(t *testing.T, dir, tracks string) string {
	return put(t, dir, "ready.json", `{"version":1,"started_at":"2026-10-08T09:00:00+08:00","id":"demo","tracks":[`+tracks+`]}`)
}
func TestTranscript(t *testing.T) {
	t.Setenv("LOCALAPPDATA", t.TempDir())
	d := t.TempDir()
	put(t, d, "meeting.vtt", "WEBVTT\n\n00:00:00.000 --> 00:00:02.000\n<v 甲>周四交付？\n\n00:00:05.000 --> 00:00:07.000\n<v 乙>好。\n\n00:12:00.000 --> 00:12:01.500\n<v 甲>改到周五。")
	p := manifest(t, d, `{"source":"transcript","path":"meeting.vtt"}`)
	j, err := Open(p)
	if err != nil {
		t.Fatal(err)
	}
	if done, err := j.Step(nil); !done || err != nil {
		t.Fatal(done, err)
	}
	data, err := os.ReadFile(j.Output)
	s := string(data)
	if err != nil || !strings.Contains(s, "甲") || !strings.Contains(s, "周五") || !strings.Contains(s, "09:12") || strings.Contains(s, "09:00:05") || strings.Contains(s, "-->") {
		t.Fatal(s, err)
	}
	if _, err := Open(p); !errors.Is(err, ErrDone) {
		t.Fatal("duplicate not recognized", err)
	}
}
func TestUnsafeInput(t *testing.T) {
	t.Setenv("LOCALAPPDATA", t.TempDir())
	d := t.TempDir()
	for _, name := range []string{"../x.wav", "C:/x.wav", "//share/x.wav", "a:b", "bad.wav"} {
		put(t, d, "bad.wav", "fake")
		if _, err := Open(manifest(t, d, `{"source":"mixed","path":"`+name+`"}`)); err == nil {
			t.Fatal(name)
		}
	}
}
func wav(t *testing.T, dir, name string, seconds int, b byte) string {
	pcm := make([]byte, 32000*seconds)
	for i := 1; i < len(pcm); i += 2 {
		pcm[i] = b
	}
	header := waveHeader(len(pcm))
	return put(t, dir, name, string(append(header, pcm...)))
}
func TestDualResume(t *testing.T) {
	t.Setenv("LOCALAPPDATA", t.TempDir())
	d := t.TempDir()
	mic := wav(t, d, "mic.wav", 2, 64)
	wav(t, d, "remote.wav", 2, 32)
	p := manifest(t, d, `{"source":"mic","path":"mic.wav","offset_ms":3000},{"source":"remote","path":"remote.wav"}`)
	decode := func(x []float32) (string, error) {
		if x[0] > 0.4 {
			return "我负责", nil
		}
		return "谁来做", nil
	}
	j, err := Open(p)
	if err != nil {
		t.Fatal(err)
	}
	if done, err := j.Step(decode); err != nil || done {
		t.Fatal(done, err)
	}
	j, err = Open(p)
	if err != nil {
		t.Fatal(err)
	}
	if done, err := j.Step(func([]float32) (string, error) { return "", os.ErrPermission }); err == nil || done {
		t.Fatal("failure swallowed")
	}
	for i := 0; i < 3; i++ {
		done, err := j.Step(decode)
		if err != nil {
			t.Fatal(err)
		}
		if done {
			break
		}
	}
	data, err := os.ReadFile(j.Output)
	s := string(data)
	if err != nil || strings.Count(s, "我负责") != 1 || strings.Index(s, "谁来做") < 0 || strings.Index(s, "我负责") < strings.Index(s, "谁来做") {
		t.Fatal(s, err)
	}
	if _, err = os.Stat(mic); err != nil {
		t.Fatal("import source deleted")
	}
	if !strings.HasSuffix(j.Output, filepath.Join("2026-10-08", "demo.md")) {
		t.Fatal(j.Output)
	}
}

func TestRejectMidJobReplacement(t *testing.T) {
	t.Setenv("LOCALAPPDATA", t.TempDir())
	d := t.TempDir()
	wav(t, d, "mic.wav", 1, 45)
	wav(t, d, "remote.wav", 1, 30)
	p := manifest(t, d, `{"source":"mic","path":"mic.wav"},{"source":"remote","path":"remote.wav"}`)
	j, err := Open(p)
	if err != nil {
		t.Fatal(err)
	}
	decode := func([]float32) (string, error) { return "测试", nil }
	if _, err = j.Step(decode); err != nil {
		t.Fatal(err)
	}
	wav(t, d, "remote.wav", 2, 64)
	if _, err = j.Step(decode); !errors.Is(err, ErrChanged) {
		t.Fatal("mixed two versions", err)
	}
}
func TestPlainAndSRT(t *testing.T) {
	t.Setenv("LOCALAPPDATA", t.TempDir())
	d := t.TempDir()
	for _, tc := range []struct{ name, text string }{{"发言.txt", "甲：好。\n乙：谢谢。"}, {"字幕.srt", "1\r\n00:00:03,000 --> 00:00:06,100\r\n好。"}} {
		j, err := Open(put(t, d, tc.name, tc.text))
		if err != nil {
			t.Fatal(err)
		}
		if done, err := j.Step(nil); err != nil || !done {
			t.Fatal(err)
		}
		data, err := os.ReadFile(j.Output)
		if err != nil || !strings.Contains(string(data), "好。") || strings.Contains(string(data), "-->") {
			t.Fatal(err)
		}
	}
}
func TestNaturalAndHardCuts(t *testing.T) {
	x := make([]byte, 32*32000)
	for i := 0; i < len(x); i += 2 {
		binary.LittleEndian.PutUint16(x[i:], 12345)
	}
	end, next := window(x, false)
	if end != 960000 || next != 928000 {
		t.Fatal(end, next)
	}
	clear(x[22*32000 : 23*32000])
	end, next = window(x, false)
	if end < 22*32000 || end > 23*32000 || end != next {
		t.Fatal(end, next)
	}
	if joinOverlap("今天开会讨论", "开会讨论交付") != "交付" {
		t.Fatal("overlap")
	}
	if joinOverlap("好", "好") != "好" {
		t.Fatal("removed response")
	}
}

func TestCaptureTimelineAndCleanup(t *testing.T) {
	t.Setenv("LOCALAPPDATA", t.TempDir())
	d := filepath.Join(os.Getenv("LOCALAPPDATA"), "VoiceSnap", "MeetingCapture", "live-123")
	if err := os.MkdirAll(d, 0700); err != nil {
		t.Fatal(err)
	}
	files := [2]*os.File{}
	for i, name := range []string{"mic.wav", "remote.wav"} {
		f, err := os.Create(filepath.Join(d, name))
		if err != nil {
			t.Fatal(err)
		}
		files[i] = f
	}
	now := time.Now()
	s := &Session{dir: d, start: now.Add(-10 * time.Second), packets: make(chan packet, 8), result: make(chan error, 1)}
	go s.write(files)
	b := make([]byte, 32000)
	for i := 1; i < len(b); i += 2 {
		b[i] = 64
	}
	s.ToggleMic()
	s.push(false, now.Add(-9*time.Second), b)
	s.ToggleMic()
	s.push(false, now.Add(-1*time.Second), b)
	for i := 1; i < len(b); i += 2 {
		b[i] = 16
	}
	s.push(true, now.Add(-8*time.Second), b)
	close(s.packets)
	if err := <-s.result; err != nil {
		t.Fatal(err)
	}
	q := Tasks{}
	j := q.Next(false)
	if j == nil {
		t.Fatal(q.Status)
	}
	for i := 0; i < 6 && q.active != nil; i++ {
		q.Advance(func(samples []float32) (string, error) {
			for _, v := range samples {
				if v > 0.4 {
					return "周五交付", nil
				}
			}
			return "何时交付", nil
		})
	}
	data, err := os.ReadFile(j.Output)
	if err != nil || !strings.Contains(string(data), "会议输出】何时交付") || !strings.Contains(string(data), "本地麦克风】周五交付") || strings.Index(string(data), "何时") > strings.Index(string(data), "周五") {
		t.Fatal(string(data), err)
	}
	if _, err := os.Stat(d); !os.IsNotExist(err) {
		t.Fatal("live temp files remain")
	}
}

func TestInboxOptInAndRetry(t *testing.T) {
	t.Setenv("LOCALAPPDATA", t.TempDir())
	d := filepath.Join(os.Getenv("LOCALAPPDATA"), "VoiceSnap", "MeetingInbox", "demo")
	if err := os.MkdirAll(d, 0700); err != nil {
		t.Fatal(err)
	}
	file := put(t, d, "demo.txt", "甲：确认周五")
	q := Tasks{}
	if q.Next(true) != nil {
		t.Fatal("unpublished input processed")
	}
	manifest(t, d, `{"source":"transcript","path":"demo.txt"}`)
	q.Wake()
	if q.Next(false) != nil {
		t.Fatal("watch enabled by default")
	}
	q.Wake()
	j := q.Next(true)
	if j == nil {
		t.Fatal(q.Status)
	}
	q.Advance(nil)
	if _, err := os.Stat(j.Output); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(file); err != nil {
		t.Fatal("removed original")
	}
	if q.Next(true) != nil {
		t.Fatal("duplicate import")
	}
}

func TestBadFileDoesNotBlockNextJob(t *testing.T) {
	t.Setenv("LOCALAPPDATA", t.TempDir())
	d := t.TempDir()
	if err := Submit(put(t, d, "bad.srt", "not a subtitle")); err != nil {
		t.Fatal(err)
	}
	q := Tasks{}
	if q.Next(false) == nil {
		t.Fatal(q.Status)
	}
	q.Advance(nil)
	q.Wake()
	if q.Next(false) != nil {
		t.Fatal("broken input must wait before retrying")
	}
	if err := Submit(put(t, d, "ok.txt", "周五交付")); err != nil {
		t.Fatal(err)
	}
	q.Wake()
	j := q.Next(false)
	if j == nil || j.Tracks[0].Path != "ok.txt" {
		t.Fatal("blocked by broken input")
	}
}

func TestSilentTailAndIncompleteRetention(t *testing.T) {
	t.Setenv("LOCALAPPDATA", t.TempDir())
	d := filepath.Join(os.Getenv("LOCALAPPDATA"), "VoiceSnap", "MeetingCapture", "live-101")
	if err := os.MkdirAll(d, 0700); err != nil {
		t.Fatal(err)
	}
	audio := put(t, d, "mic.wav", string(append(waveHeader(32002), make([]byte, 32002)...)))
	put(t, d, "ready.json", `{"version":1,"started_at":"2026-10-08T09:00:00+08:00","id":"live-101","tracks":[{"source":"mic","path":"mic.wav"}]}`)
	q := Tasks{}
	if q.Next(false) == nil {
		t.Fatal(q.Status)
	}
	q.Advance(func([]float32) (string, error) { t.Fatal("silent tail reached model"); return "", nil })
	if _, err := os.Stat(audio); err != nil {
		t.Fatal("removed empty capture", err)
	}
	if q.Next(false) != nil {
		t.Fatal("retried archived incomplete meeting")
	}
}
