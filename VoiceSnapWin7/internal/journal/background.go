package journal

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
	"voicesnap/internal/storage"
)

// A single outstanding append per day. If interrupted after committing the
// document, the next FIFO attempt can acknowledge it without a second copy.
type receipt struct {
	ID               string
	End              time.Time
	Before, After    int64
	Title, Paragraph bool
}

func AppendBackground(start time.Time, duration time.Duration, text, id string) error {
	root, err := Root()
	if err != nil {
		return err
	}
	day := start.Format(time.DateOnly)
	path := filepath.Join(root, "Background", day+".md")
	state := filepath.Join(root, "BackgroundState", day+".json")
	var prev receipt
	if b, e := os.ReadFile(state); e == nil {
		if err := json.Unmarshal(b, &prev); err != nil {
			return err
		}
	} else if !os.IsNotExist(e) {
		return e
	}
	data, err := os.ReadFile(path)
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	n := int64(len(data))
	if n > 0 && prev.ID == id && n >= prev.After {
		return nil
	}
	gap := start.Sub(prev.End)
	r := receipt{ID: id, End: start.Add(duration), Before: n, Title: n == 0 || gap >= 10*time.Minute, Paragraph: gap >= 30*time.Second}
	if prev.ID == id && n == prev.Before {
		r = prev
	}
	var b strings.Builder
	if n == 0 {
		fmt.Fprintf(&b, "# %s 语音记录\r\n", day)
	}
	if r.Title {
		fmt.Fprintf(&b, "\r\n## %s\r\n\r\n", start.Format("15:04"))
	} else if r.Paragraph {
		b.WriteString("\r\n")
	}
	b.WriteString(strings.Join(strings.Fields(text), " "))
	b.WriteString("\r\n")
	r.After = n + int64(b.Len())
	saved, err := json.Marshal(r)
	if err != nil {
		return err
	}
	if err = storage.WriteAtomic(state, saved, true); err != nil {
		return err
	}
	return storage.WriteAtomic(path, append(data, b.String()...), true)
}
