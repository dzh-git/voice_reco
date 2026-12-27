package journal

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestLocalDaysAndAppend(t *testing.T) {
	root := t.TempDir()
	t.Setenv("LOCALAPPDATA", root)
	start := time.Date(2026, 12, 31, 23, 59, 58, 0, time.FixedZone("local", 8*3600))
	for i, text := range []string{"第一次", "第二次\n# 换行", "第三次"} {
		if err := Append(start.Add(time.Duration(i)*time.Second), text, "已发送"); err != nil {
			t.Fatal(err)
		}
	}
	for date, want := range map[string][]string{
		"2026-12-31": {"23:59:58", "第一次", "23:59:59", "第二次\r\n    # 换行"},
		"2027-01-01": {"00:00:00", "第三次"},
	} {
		data, err := os.ReadFile(filepath.Join(root, "VoiceSnap", "Daily", date+".md"))
		if err != nil {
			t.Fatal(err)
		}
		s := string(data)
		if strings.Count(s, date) != 1 || strings.Count(s, "已发送") != len(want)/2 {
			t.Fatalf("wrong day or repeated header: %q", s)
		}
		for _, part := range want {
			_, tail, ok := strings.Cut(s, part)
			if !ok {
				t.Fatalf("missing or misordered %q in %q", part, data)
			}
			s = tail
		}
	}
}

func TestMissingUserDirectoryDoesNotFallBackToProgramFolder(t *testing.T) {
	t.Setenv("LOCALAPPDATA", "")
	if Append(time.Now(), "私密内容", "已发送") == nil {
		t.Fatal("unexpected fallback")
	}
}
