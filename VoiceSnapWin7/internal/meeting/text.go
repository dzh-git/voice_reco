package meeting

import (
	"errors"
	"fmt"
	"io"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

type Cue struct {
	Start, End    int64
	Speaker, Text string
}

var (
	stamp   = regexp.MustCompile(`^(?:(\d+):)?(\d{2}):(\d{2})[.,](\d{3})$`)
	voice   = regexp.MustCompile(`^<v\s+([^>]+)>`)
	tag     = regexp.MustCompile(`</?(?:v|b|i|u|c)(?:\.[^>]*)?>`)
	errText = errors.New("请检查 UTF-8 文本或字幕时间格式")
	escape  = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", "[", "\\[")
)

func millis(s string) (int64, error) {
	m := stamp.FindStringSubmatch(s)
	if m == nil {
		return 0, errText
	}
	var v [4]int64
	for i, x := range m[1:] {
		if x != "" {
			n, err := strconv.ParseInt(x, 10, 32)
			if err != nil {
				return 0, errText
			}
			v[i] = n
		}
	}
	if v[0] > 999 || v[1] > 59 || v[2] > 59 {
		return 0, errText
	}
	return ((v[0]*60+v[1])*60+v[2])*1000 + v[3], nil
}

func parseText(r io.Reader, ext string, offset int64) ([]Cue, error) {
	const limit = 16 << 20
	b, err := io.ReadAll(io.LimitReader(r, limit+1))
	if err != nil {
		return nil, err
	}
	if len(b) > limit || !utf8.Valid(b) || strings.IndexByte(string(b), 0) >= 0 {
		return nil, errText
	}
	lines := strings.Split(strings.ReplaceAll(strings.TrimPrefix(string(b), "\ufeff"), "\r", ""), "\n")
	var cues []Cue
	for i := 0; i < len(lines); i++ {
		s := strings.TrimSpace(lines[i])
		if s == "" {
			continue
		}
		if ext == ".txt" {
			cues = append(cues, Cue{offset, offset, "", s})
			continue
		}
		if !strings.Contains(s, "-->") {
			continue
		}
		fields := strings.Fields(s)
		if len(fields) < 3 || fields[1] != "-->" {
			return nil, errText
		}
		a, err := millis(fields[0])
		if err != nil {
			return nil, err
		}
		b, err := millis(fields[2])
		if err != nil || b < a {
			return nil, errText
		}
		var parts []string
		for i++; i < len(lines) && strings.TrimSpace(lines[i]) != ""; i++ {
			parts = append(parts, strings.TrimSpace(lines[i]))
		}
		text := strings.Join(parts, " ")
		speaker := ""
		if v := voice.FindStringSubmatch(text); v != nil {
			speaker = v[1]
			text = strings.TrimPrefix(text, v[0])
		}
		text = strings.TrimSpace(tag.ReplaceAllString(text, ""))
		if text != "" {
			cues = append(cues, Cue{offset + a, offset + b, speaker, text})
		}
	}
	if len(cues) == 0 {
		return nil, errText
	}
	return cues, nil
}

func clock(start time.Time, ms int64) string {
	if start.IsZero() {
		return fmt.Sprintf("+%02d:%02d", ms/3600000, ms/60000%60)
	}
	t := start.Add(time.Duration(ms) * time.Millisecond)
	if t.Format(time.DateOnly) != start.Format(time.DateOnly) {
		return t.Format("01-02 15:04")
	}
	return t.Format("15:04")
}

func (j *Job) incomplete() bool {
	if j.Incomplete || len(j.state.Cues) == 0 {
		return true
	}
	if len(j.Tracks) < 2 {
		return false
	}
	var mic, remote bool
	for _, c := range j.state.Cues {
		mic = mic || c.Speaker == labels["mic"]
		remote = remote || c.Speaker == labels["remote"]
	}
	return !mic || !remote
}

func (j *Job) render() string {
	cues := j.state.Cues
	sort.SliceStable(cues, func(i, k int) bool { return cues[i].Start < cues[k].Start })
	var b strings.Builder
	fmt.Fprint(&b, "# 会议记录")
	if !j.Started.IsZero() {
		fmt.Fprintf(&b, " · %s", j.Started.Format("2006-01-02 15:04"))
	}
	last := int64(0)
	for _, c := range cues {
		last = max(last, c.End)
	}
	if !j.Ended.IsZero() {
		fmt.Fprintf(&b, " — %s", clock(j.Started, j.Ended.Sub(j.Started).Milliseconds()))
	} else if last > 0 {
		fmt.Fprintf(&b, " · 末段 %s", clock(j.Started, last))
	}
	b.WriteString("\r\n\r\n")
	if j.Started.IsZero() {
		b.WriteString("> 未提供会议时间，按导入日期存放。\r\n\r\n")
	}
	if j.incomplete() {
		b.WriteString("> 记录可能不完整，存在音频缺失或某一路无转写。\r\n\r\n")
	} else if len(j.Tracks) == 1 && (j.Tracks[0].Source == "mic" || j.Tracks[0].Source == "remote") {
		fmt.Fprintf(&b, "> 仅提供%s，未提供另一条音轨。\r\n\r\n", labels[j.Tracks[0].Source])
	}
	if len(cues) == 0 {
		b.WriteString("未识别出文字。\r\n")
	}
	var prev Cue
	var latestEnd int64
	for i, c := range cues {
		gap := c.Start - latestEnd
		latestEnd = max(latestEnd, c.End)
		if i == 0 || c.Speaker != prev.Speaker || c.Speaker == "" && (c.End == c.Start || gap > 3000) || gap > 30000 {
			if i > 0 {
				b.WriteString("\r\n\r\n")
				if gap >= 600000 {
					fmt.Fprintf(&b, "## %s\r\n\r\n", clock(j.Started, c.Start))
				}
			}
			if c.Speaker != "" {
				fmt.Fprintf(&b, "【%s】", escape.Replace(c.Speaker))
			}
		} else {
			b.WriteString(" ")
		}
		b.WriteString(escape.Replace(c.Text))
		prev = c
	}
	b.WriteString("\r\n")
	return b.String()
}
