// Package journal writes one local Markdown transcript per recording day.
package journal

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Root uses the Windows user's LocalAppData, outside the portable build.
func Root() (string, error) {
	root, err := os.UserCacheDir()
	if err != nil {
		return "", err
	}
	if !filepath.IsAbs(root) || strings.HasPrefix(root, `\\`) {
		return "", os.ErrInvalid
	}
	return filepath.Join(root, "VoiceSnap"), nil
}

func Directory() (string, error) {
	return folder("Daily")
}

func BackgroundDirectory() (string, error) {
	return folder("Background")
}

func folder(name string) (string, error) {
	root, err := Root()
	if err != nil {
		return "", err
	}
	return filepath.Join(root, name), nil
}

func Path(start time.Time) (string, error) {
	dir, err := Directory()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, start.Format(time.DateOnly)+".md"), nil
}

// Append runs once per nonempty result on the single recognition worker.
func Append(start time.Time, text, status string) error {
	path, err := Path(start)
	if err != nil {
		return err
	}
	return appendEntry(path, start, text, status, "")
}

// The single FIFO worker cannot commit a later clip before removing this
// one. A trailing receipt prevents duplicate entries if removal is retried.
func AppendBackground(start time.Time, text, id string) error {
	dir, err := BackgroundDirectory()
	if err != nil {
		return err
	}
	return appendEntry(filepath.Join(dir, start.Format(time.DateOnly)+".md"), start, text, "后台录音", "<!-- "+id+" -->\r\n\r\n")
}

func appendEntry(path string, start time.Time, text, status, receipt string) (err error) {
	if err = os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	flags := os.O_CREATE | os.O_APPEND | os.O_WRONLY
	if receipt != "" {
		flags = os.O_CREATE | os.O_APPEND | os.O_RDWR
	}
	f, err := os.OpenFile(path, flags, 0600)
	if err != nil {
		return err
	}
	defer func() {
		if closeErr := f.Close(); err == nil {
			err = closeErr
		}
	}()
	info, err := f.Stat()
	if err != nil {
		return err
	}
	var entry strings.Builder
	if receipt != "" && info.Size() >= int64(len(receipt)) {
		tail := make([]byte, len(receipt))
		if _, err = f.ReadAt(tail, info.Size()-int64(len(tail))); err != nil {
			return err
		}
		if string(tail) == receipt {
			return f.Sync()
		}
	}
	if info.Size() == 0 {
		fmt.Fprintf(&entry, "# %s 语音记录\r\n\r\n", start.Format(time.DateOnly))
		entry.WriteString("> 复盘时想一想：今天做了哪些决定？什么问题反复出现？明天先做哪件事？\r\n\r\n")
	}
	fmt.Fprintf(&entry, "## %s · %s\r\n\r\n", start.Format(time.TimeOnly), status)
	// Indent literal speech so a Markdown viewer won't render links or HTML.
	text = strings.ReplaceAll(strings.ReplaceAll(text, "\r\n", "\n"), "\r", "\n")
	entry.WriteString("    " + strings.ReplaceAll(text, "\n", "\r\n    ") + "\r\n\r\n")
	entry.WriteString(receipt)
	if _, err = f.WriteString(entry.String()); err != nil {
		return err
	}
	return f.Sync()
}
