package logger

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSensitiveArgumentsNeverReachLogs(t *testing.T) {
	path := filepath.Join(t.TempDir(), "errors.log")
	var err error
	logFile, err = os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer Close()
	Info("TRANSCRIPT_SECRET_%s", "private speech")
	Error("TRANSCRIPT_SECRET_%s", "private speech")
	logFile.Sync()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "SECRET") || strings.Contains(string(data), "private speech") || !strings.Contains(string(data), "ERROR logger_test.go:") {
		t.Fatalf("unsafe or missing diagnostic")
	}
}
