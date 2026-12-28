package meeting

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"voicesnap/internal/engine"
)

func TestAutoModel(t *testing.T) {
	path := os.Getenv("VOICESNAP_JOURNAL_WAV")
	if path == "" {
		t.Skip("requires model and local sample")
	}
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	offset, size, err := waveInfo(f)
	if err != nil {
		t.Fatal(err)
	}
	data := make([]byte, size)
	if _, err = f.ReadAt(data, offset); err != nil {
		t.Fatal(err)
	}
	s, c := simulatedAuto(t)
	defer c.finish()
	for _, remote := range []bool{false, true} {
		for pos := 0; pos < len(data); pos += frame {
			at := time.Duration(pos+frame) * time.Second / rate
			if remote {
				at += 50 * time.Second
			}
			if err := c.feed(packet{remote, at, append([]byte(nil), data[pos:min(len(data), pos+frame)]...)}); err != nil {
				t.Fatal(err)
			}
		}
	}
	if !s.Recording() {
		t.Fatal("sample never triggered")
	}
	if err := c.tick(12 * time.Minute); err != nil {
		t.Fatal(err)
	}
	bg, err := engine.NewBackground()
	if err != nil {
		t.Fatal(err)
	}
	defer bg.Close()
	q := Tasks{}
	j := q.Next(false)
	if j == nil {
		t.Fatal(q.Status)
	}
	for n := 0; n < 10 && q.active != nil; n++ {
		q.Advance(bg.Recognize)
	}
	b, err := os.ReadFile(j.Output)
	mic := strings.Index(string(b), "【本地麦克风】")
	remote := strings.Index(string(b), "【会议输出】")
	if err != nil || mic < 0 || remote <= mic || j.incomplete() {
		t.Fatal("missing speech or order", err, q.Status)
	}
}

func simulatedAuto(t *testing.T) (*Session, *autoCapture) {
	t.Helper()
	t.Setenv("LOCALAPPDATA", t.TempDir())
	s := &Session{start: time.Now(), automatic: true}
	return s, &autoCapture{session: s}
}
func feedSound(t *testing.T, c *autoCapture, remote bool, at time.Duration, seconds int) {
	t.Helper()
	b := make([]byte, rate*seconds)
	for i := 1; i < len(b); i += 2 {
		b[i] = 32
	}
	if err := c.feed(packet{remote, at, b}); err != nil {
		t.Fatal(err)
	}
}
func TestAutoPausesAndRestarts(t *testing.T) {
	s, c := simulatedAuto(t)
	feedSound(t, c, false, 2*time.Second, 1)
	feedSound(t, c, true, 5*time.Second, 1)
	if s.Recording() {
		t.Fatal("short notification started meeting")
	}
	feedSound(t, c, true, 12*time.Second, 2)
	if !s.Recording() {
		t.Fatal("did not start automatically")
	}
	if err := c.tick(8 * time.Minute); err != nil || !s.Recording() {
		t.Fatal("short pause ended meeting", err)
	}
	if err := c.tick(11 * time.Minute); err != nil || s.Recording() {
		t.Fatal("quiet meeting not finalized", err)
	}
	q := Tasks{}
	j := q.Next(false)
	if j == nil || len(j.Tracks) != 2 || j.Started.After(s.start.Add(1*time.Second)) || j.Ended.Sub(s.start) > 15*time.Second {
		t.Fatal("lost opening or retained silence", q.Status)
	}
	for _, tr := range j.Tracks {
		f, err := os.Stat(filepath.Join(j.dir, tr.Path))
		if err != nil || f.Size() > rate*16 {
			t.Fatal("unexpected trailing data", err)
		}
	}
	feedSound(t, c, true, 12*time.Minute, 3)
	if !s.Recording() {
		t.Fatal("did not rearm")
	}
	if err := c.finish(); err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(filepath.Dir(j.dir))
	if err != nil || len(entries) != 2 {
		t.Fatal("expected two meetings", err)
	}
}

func TestAutoDiscardsIsolatedMicAndOldAudio(t *testing.T) {
	s, c := simulatedAuto(t)
	feedSound(t, c, false, time.Second, 1)
	if err := c.tick(2 * time.Minute); err != nil {
		t.Fatal(err)
	}
	if s.Recording() || len(c.pending) != 0 {
		t.Fatal("standby kept expired mic")
	}
	if err := c.finish(); err != nil {
		t.Fatal(err)
	}
	if q := new(Tasks); q.Next(false) != nil {
		t.Fatal("spurious meeting")
	}
}

func TestAutoDoesNotAccumulateScatteredNotifications(t *testing.T) {
	s, c := simulatedAuto(t)
	for n := 1; n <= 3; n++ {
		feedSound(t, c, true, time.Duration(n)*15*time.Second, 1)
	}
	if s.Recording() {
		t.Fatal("notifications triggered meeting")
	}
	if err := c.finish(); err != nil {
		t.Fatal(err)
	}
}

func TestAutoRollingBufferBoundAndLateStart(t *testing.T) {
	s, c := simulatedAuto(t)
	defer c.finish()
	minutes := 3
	if os.Getenv("VOICESNAP_SOAK_TEST") == "1" {
		minutes = 24 * 60
	}
	peak := 0
	for n := 1; n <= minutes*1200; n++ {
		at := time.Duration(n) * 50 * time.Millisecond
		// One second of computer notifications and a separate mic monologue
		// each minute, neither sufficient to start a meeting.
		for i := 0; i < 2; i++ {
			b := make([]byte, frame)
			if (i == 1 && n%1200 < 20) || (i == 0 && n%1200 >= 200 && n%1200 < 260) {
				for k := 1; k < len(b); k += 2 {
					b[k] = 24
				}
			}
			if err := c.feed(packet{i == 1, at, b}); err != nil {
				t.Fatal(err)
			}
		}
		peak = max(peak, c.bytes)
		if s.Recording() || c.bytes > 2*rate*61 {
			t.Fatal("unbounded or premature", n, c.bytes)
		}
	}
	if _, err := os.Stat(filepath.Join(os.Getenv("LOCALAPPDATA"), "VoiceSnap", "MeetingCapture")); !os.IsNotExist(err) {
		t.Fatal("wrote files in standby")
	}
	end := time.Duration(minutes)*time.Minute + 3*time.Second
	feedSound(t, c, true, end, 3)
	if !s.Recording() {
		t.Fatal("trigger lost after standby")
	}
	if err := c.finish(); err != nil {
		t.Fatal(err)
	}
	q := Tasks{}
	j := q.Next(false)
	if j == nil || len(j.Tracks) != 2 || j.Started.Before(s.start.Add(end-leadIn-time.Second)) {
		t.Fatal("lookback exceeded or lost local voice", q.Status)
	}
	t.Logf("%d simulated minutes, peak standby PCM %d bytes", minutes, peak)
}

func TestAutomaticWorkerStopPublishesAndPreservesMute(t *testing.T) {
	t.Setenv("LOCALAPPDATA", t.TempDir())
	if err := captureSpace(); err != nil {
		t.Fatal(err)
	}
	s := &Session{start: time.Now().Add(-5 * time.Second), automatic: true, packets: make(chan packet, 16), result: make(chan error, 1)}
	s.ToggleMic()
	go s.runAuto()
	b := make([]byte, rate*3)
	for i := 1; i < len(b); i += 2 {
		b[i] = 16
	}
	s.push(false, time.Now(), b)
	s.push(true, time.Now(), b)
	close(s.packets)
	if err := <-s.result; err != nil {
		t.Fatal(err)
	}
	q := Tasks{}
	j := q.Next(false)
	if j == nil || len(j.Tracks) != 1 || j.Tracks[0].Source != "remote" {
		t.Fatal(q.Status)
	}
	q.Advance(func([]float32) (string, error) { return "对方发言", nil })
	if _, err := os.Stat(j.dir); !os.IsNotExist(err) {
		t.Fatal("audio retained after muted meeting")
	}
}

func TestAutoLongSessionAndMute(t *testing.T) {
	s, c := simulatedAuto(t)
	s.ToggleMic()
	feedSound(t, c, true, 4*time.Second, 3)
	for at := 5 * time.Minute; at < 2*time.Hour; at += 5 * time.Minute {
		feedSound(t, c, true, at, 1)
	}
	feedSound(t, c, true, 2*time.Hour+10*time.Second, 1)
	if !s.Recording() || !s.Muted() {
		t.Fatal("rotation dropped stream or unmuted mic")
	}
	if err := c.finish(); err != nil {
		t.Fatal(err)
	}
	q := Tasks{}
	j := q.Next(false)
	if j == nil || len(j.Tracks) != 1 || j.Tracks[0].Source != "remote" {
		t.Fatal(q.Status)
	}
	entries, _ := os.ReadDir(filepath.Dir(j.dir))
	if len(entries) != 2 {
		t.Fatal("long session never rotated")
	}
}
