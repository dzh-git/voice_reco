// Package meeting accepts local files only. The producer publishes ready.json
// last and keeps each meeting directory immutable until processing completes.
package meeting

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
	"voicesnap/internal/journal"
	"voicesnap/internal/storage"
)

type Track struct {
	Source string `json:"source"`
	Path   string `json:"path"`
	Offset int64  `json:"offset_ms,omitempty"`
}
type Manifest struct {
	Version    int       `json:"version"`
	ID         string    `json:"id"`
	Started    time.Time `json:"started_at"`
	Ended      time.Time `json:"ended_at,omitempty"`
	Tracks     []Track   `json:"tracks"`
	Incomplete bool      `json:"incomplete,omitempty"`
}
type progress struct {
	Signature string
	Index     int
	Offset    int64
	Previous  string
	Cues      []Cue
}
type Job struct {
	Manifest
	Output          string
	dir, checkpoint string
	state           progress
	sources         []os.FileInfo
}

var (
	ErrDone     = errors.New("该会议已导入")
	ErrManifest = errors.New("会议清单、来源或文件路径不符合约定")
	ErrChanged  = errors.New("源材料已变化，请以新 ID 重新导入")
	validID     = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,95}$`)
	labels      = map[string]string{"mic": "本地麦克风", "remote": "会议输出", "mixed": "混合音轨"}
)

func Folder(name string) (string, error) {
	root, err := journal.Root()
	if err != nil {
		return "", err
	}
	dir := filepath.Join(root, name)
	return dir, os.MkdirAll(dir, 0700)
}

func readJSON(path string, v any) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	d := json.NewDecoder(io.LimitReader(f, 1<<20))
	d.DisallowUnknownFields()
	if d.Decode(v) != nil || d.Decode(new(any)) != io.EOF {
		return ErrManifest
	}
	return nil
}

func regular(path string) (os.FileInfo, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, ErrManifest
	}
	return info, nil
}

func local(path string) bool {
	return filepath.IsAbs(path) && len(filepath.VolumeName(path)) == 2 && !strings.Contains(path[2:], ":")
}

func Open(path string) (*Job, error) { return openAt(path, time.Now()) }

func openAt(path string, date time.Time) (*Job, error) {
	if !local(path) {
		return nil, ErrManifest
	}
	path = filepath.Clean(path)
	if _, err := regular(path); err != nil {
		return nil, err
	}
	j := &Job{dir: filepath.Dir(path)}
	name := filepath.Base(path)
	if strings.EqualFold(name, "ready.json") {
		if err := readJSON(path, &j.Manifest); err != nil {
			return nil, err
		}
		if j.Version != 1 || !validID.MatchString(j.ID) || !filepath.IsLocal(j.ID+".md") || j.Started.IsZero() || (!j.Ended.IsZero() && j.Ended.Before(j.Started)) {
			return nil, ErrManifest
		}
		date = j.Started
	} else {
		source := "transcript"
		if strings.EqualFold(filepath.Ext(name), ".wav") {
			source = "mixed"
		}
		j.Manifest = Manifest{Version: 1, Tracks: []Track{{Source: source, Path: name}}}
	}
	if len(j.Tracks) < 1 || len(j.Tracks) > 2 {
		return nil, ErrManifest
	}
	if len(j.Tracks) == 2 {
		a, b := j.Tracks[0], j.Tracks[1]
		if !(a.Source == "mic" && b.Source == "remote" || a.Source == "remote" && b.Source == "mic") || strings.EqualFold(a.Path, b.Path) {
			return nil, ErrManifest
		}
	}
	h := sha256.New()
	raw, _ := json.Marshal(j.Manifest)
	h.Write(raw)
	for _, t := range j.Tracks {
		if !filepath.IsLocal(t.Path) || filepath.Base(t.Path) != t.Path || strings.ContainsAny(t.Path, "/:\\") || strings.HasSuffix(t.Path, ".") || strings.TrimSpace(t.Path) != t.Path || t.Offset < 0 || t.Offset > 7*86400000 {
			return nil, ErrManifest
		}
		ext := strings.ToLower(filepath.Ext(t.Path))
		if t.Source == "transcript" {
			if ext != ".txt" && ext != ".srt" && ext != ".vtt" {
				return nil, ErrManifest
			}
		} else if labels[t.Source] == "" || ext != ".wav" {
			return nil, ErrManifest
		}
		file := filepath.Join(j.dir, t.Path)
		info, err := regular(file)
		if err != nil {
			return nil, err
		}
		j.sources = append(j.sources, info)
		fmt.Fprintf(h, "|%s|%d|%d", file, info.Size(), info.ModTime().UnixNano())
		if t.Source != "transcript" {
			f, err := os.Open(file)
			if err != nil {
				return nil, err
			}
			_, _, err = waveInfo(f)
			f.Close()
			if err != nil {
				return nil, err
			}
		}
	}
	sig := fmt.Sprintf("%x", h.Sum(nil))
	if j.ID == "" {
		j.ID = "import-" + sig[:20]
	}
	root, err := journal.Root()
	if err != nil {
		return nil, err
	}
	day := date.Format(time.DateOnly)
	j.Output = filepath.Join(root, "Meetings", day, j.ID+".md")
	j.checkpoint = filepath.Join(root, "MeetingState", day, j.ID+".json")
	j.state.Signature = sig
	if _, err = regular(j.Output); err == nil {
		return nil, ErrDone
	} else if !os.IsNotExist(err) {
		return nil, err
	}
	data, err := os.ReadFile(j.checkpoint)
	if err == nil {
		if json.Unmarshal(data, &j.state) != nil || j.state.Signature != sig || j.state.Index < 0 || j.state.Index > len(j.Tracks) {
			return nil, ErrChanged
		}
	} else if !os.IsNotExist(err) {
		return nil, err
	}
	return j, nil
}

func (j *Job) NeedsAudio() bool {
	return j.state.Index < len(j.Tracks) && j.Tracks[j.state.Index].Source != "transcript"
}

// Step checkpoints at most one ASR window, so manual dictation doesn't
// queue behind a whole meeting. Reopen the job after a failed write.
func (j *Job) Step(recognize Recognize) (bool, error) {
	for i, t := range j.Tracks {
		info, err := regular(filepath.Join(j.dir, t.Path))
		if err != nil {
			return false, err
		}
		saved := j.sources[i]
		if info.Size() != saved.Size() || !info.ModTime().Equal(saved.ModTime()) {
			return false, ErrChanged
		}
	}
	if j.state.Index < len(j.Tracks) {
		t := j.Tracks[j.state.Index]
		path := filepath.Join(j.dir, t.Path)
		f, err := os.Open(path)
		if err != nil {
			return false, err
		}
		defer f.Close()
		finished := true
		if t.Source == "transcript" {
			j.state.Cues, err = parseText(f, strings.ToLower(filepath.Ext(path)), t.Offset)
		} else {
			finished, err = j.stepWave(f, t, recognize)
		}
		if err != nil {
			return false, err
		}
		if finished {
			j.state.Index++
			j.state.Offset = 0
			j.state.Previous = ""
		}
		data, err := json.Marshal(j.state)
		if err != nil {
			return false, err
		}
		if err = storage.WriteAtomic(j.checkpoint, data, true); err != nil {
			return false, err
		}
		if j.state.Index < len(j.Tracks) {
			return false, nil
		}
	}
	if err := storage.WriteAtomic(j.Output, []byte(j.render()), false); err != nil {
		return false, err
	}
	os.Remove(j.checkpoint)
	return true, nil
}
