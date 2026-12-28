package meeting

import (
	"encoding/binary"
	"errors"
	"io"
	"os"
	"strings"
	"voicesnap/internal/audio"
	"voicesnap/internal/textproc"
)

const rate = audio.BytesPerSecond
const frame = rate / 20

var ErrAudio = errors.New("需要 16 kHz 单声道 PCM16 WAV")

func waveHeader(size int) []byte {
	b := make([]byte, 44)
	copy(b, "RIFF")
	copy(b[8:], "WAVEfmt ")
	copy(b[36:], "data")
	for i, n := range map[int]int{4: size + 36, 16: 16, 24: 16000, 28: rate, 40: size} {
		binary.LittleEndian.PutUint32(b[i:], uint32(n))
	}
	b[20], b[22], b[32], b[34] = 1, 1, 2, 16
	return b
}

func waveInfo(f *os.File) (int64, int64, error) {
	stat, err := f.Stat()
	if err != nil {
		return 0, 0, err
	}
	var b [16]byte
	if _, err = f.ReadAt(b[:12], 0); err != nil || string(b[:4]) != "RIFF" || string(b[8:12]) != "WAVE" {
		return 0, 0, ErrAudio
	}
	valid := false
	for pos := int64(12); pos+8 <= stat.Size(); {
		if _, err = f.ReadAt(b[:8], pos); err != nil {
			return 0, 0, err
		}
		size := int64(binary.LittleEndian.Uint32(b[4:8]))
		pos += 8
		if pos+size > stat.Size() {
			return 0, 0, ErrAudio
		}
		switch string(b[:4]) {
		case "fmt ":
			if size < 16 {
				return 0, 0, ErrAudio
			}
			if _, err = f.ReadAt(b[:], pos); err != nil {
				return 0, 0, err
			}
			valid = binary.LittleEndian.Uint16(b[:]) == 1 && binary.LittleEndian.Uint16(b[2:]) == 1 && binary.LittleEndian.Uint32(b[4:]) == 16000 && binary.LittleEndian.Uint16(b[14:]) == 16
		case "data":
			if valid && size > 0 && size%2 == 0 {
				return pos, size, nil
			}
			return 0, 0, ErrAudio
		}
		pos += size + size%2
	}
	return 0, 0, ErrAudio
}

func quiet(p []byte) bool {
	var energy int64
	samples := int64(len(p) / 2)
	for len(p) >= 2 {
		s := int64(int16(binary.LittleEndian.Uint16(p)))
		energy += s * s
		p = p[2:]
	}
	return samples == 0 || energy < 160*160*samples
}

// Return the decode boundary and the next starting byte, preserving one
// second for context only when forced to cut through continuous speech.
func window(p []byte, separate bool) (int, int) {
	n := min(len(p), 30*rate)
	gap, cut := 0, 0
	pause := 5 * rate
	if separate {
		pause = rate * 3 / 2
	}
	for i := 0; i+frame <= n; i += frame {
		if !quiet(p[i : i+frame]) {
			gap = 0
			continue
		}
		gap += frame
		if gap >= pause {
			return i + frame - gap + rate/2, i + frame
		}
		if gap >= rate/2 && i >= 20*rate {
			cut = i + frame - gap/2
		}
	}
	if n == len(p) {
		return n, n
	}
	if cut > 0 {
		return cut, cut
	}
	return n, n - rate
}

func joinOverlap(prev, s string) string {
	a, b := []rune(prev), []rune(s)
	for n := min(24, len(a), len(b)); n >= 4; n-- {
		if string(a[len(a)-n:]) == string(b[:n]) {
			return string(b[n:])
		}
	}
	return s
}

type Recognize func([]float32) (string, error)

func decode(p []byte, recognize Recognize) (string, error) {
	if recognize == nil {
		return "", errors.New("模型未就绪")
	}
	samples := audio.Samples(p)
	defer clear(samples)
	text, err := recognize(samples)
	if err != nil {
		return "", err
	}
	return textproc.PostProcess(text), nil
}

// DecodeClip splits the longer background capture independently of storage.
func DecodeClip(p []byte, recognize Recognize) (string, error) {
	var out strings.Builder
	prev := ""
	for len(p) > 0 {
		end, next := window(p, false)
		text, err := decode(p[:end], recognize)
		if err != nil {
			return "", err
		}
		if prev != "" {
			text = joinOverlap(prev, text)
		}
		out.WriteString(text)
		prev = ""
		if next < end {
			prev = text
		}
		p = p[next:]
	}
	return out.String(), nil
}

// Decode at most one bounded window per scheduler turn. Skip leading
// silence while keeping the original stream position for timeline merge.
func (j *Job) stepWave(f *os.File, t Track, recognize Recognize) (bool, error) {
	base, size, err := waveInfo(f)
	if err != nil {
		return false, err
	}
	offset := j.state.Offset
	if offset < 0 || offset >= size || offset%2 != 0 {
		return false, io.ErrUnexpectedEOF
	}
	p := make([]byte, min(size-offset, 31*rate))
	defer clear(p)
	if _, err = f.ReadAt(p, base+offset); err != nil {
		return false, err
	}
	skip := 0
	for skip < len(p) && quiet(p[skip:min(skip+frame, len(p))]) {
		skip = min(skip+frame, len(p))
	}
	if skip == len(p) {
		j.state.Offset += int64(skip)
		j.state.Previous = ""
		return j.state.Offset == size, nil
	}
	skip = max(0, skip-rate/4)
	offset += int64(skip)
	// Refill after a long quiet interval so speech doesn't start in a short tail.
	if skip > 0 && int64(len(p)-skip)+offset < size {
		p = p[:min(int64(len(p)), size-offset)]
		if _, err = f.ReadAt(p, base+offset); err != nil {
			return false, err
		}
	} else {
		p = p[skip:]
	}
	end, next := window(p, t.Source != "mixed")
	text, err := decode(p[:end], recognize)
	if err != nil {
		return false, err
	}
	if j.state.Previous != "" {
		text = joinOverlap(j.state.Previous, text)
	}
	if text != "" {
		j.state.Cues = append(j.state.Cues, Cue{t.Offset + offset*1000/rate, t.Offset + (offset+int64(end))*1000/rate, labels[t.Source], text})
	}
	j.state.Previous = ""
	if next < end {
		j.state.Previous = text
	}
	j.state.Offset = offset + int64(next)
	return j.state.Offset >= size, nil
}
