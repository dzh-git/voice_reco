// Package logger records error locations only, never caller data.
package logger

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"time"
)

var mu sync.Mutex
var logFile *os.File

func Init()                           {}
func Info(_ string, _ ...interface{}) {}

// Error discards formats and dynamic arguments, including native errors.
func Error(_ string, _ ...interface{}) {
	_, file, line, _ := runtime.Caller(1)
	mu.Lock()
	defer mu.Unlock()
	if logFile == nil {
		exe, err := os.Executable()
		if err != nil {
			return
		}
		path := filepath.Join(filepath.Dir(exe), "errors.log")
		flags := os.O_CREATE | os.O_WRONLY | os.O_APPEND
		if st, err := os.Stat(path); err == nil && st.Size() > 64*1024 {
			flags = os.O_CREATE | os.O_WRONLY | os.O_TRUNC
		}
		logFile, _ = os.OpenFile(path, flags, 0600)
	}
	if logFile != nil {
		fmt.Fprintf(logFile, "%s ERROR %s:%d\n", time.Now().UTC().Format(time.RFC3339), filepath.Base(file), line)
	}
}
func Close() {
	mu.Lock()
	defer mu.Unlock()
	if logFile != nil {
		logFile.Close()
		logFile = nil
	}
}
