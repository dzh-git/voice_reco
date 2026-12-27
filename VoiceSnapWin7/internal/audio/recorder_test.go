package audio

import (
	"os"
	"testing"
	"time"
)

func TestLocalAudioDeviceStartStop(t *testing.T) {
	if os.Getenv("VOICESNAP_AUDIO_TEST") != "1" {
		t.Skip("requires local microphone")
	}
	r := NewRecorder()
	defer r.Close()
	r.OnVolume(func(float64) {})
	for i := 0; i < 3; i++ {
		if err := r.Start(); err != nil {
			t.Fatal("local microphone unavailable")
		}
		time.Sleep(250 * time.Millisecond)
		r.Stop()
		if r.pcmBuf != nil {
			t.Fatal("audio retained after cancel")
		}
	}
}

func TestStopWipesPCMBackingMemory(t *testing.T) {
	backing := []byte{1, 2, 3, 4}
	r := &Recorder{pcmBuf: backing}
	r.Stop()
	for _, b := range backing {
		if b != 0 {
			t.Fatal("audio remained in recorder backing memory")
		}
	}
}
func TestSampleConversionWipesPCM(t *testing.T) {
	backing := []byte{0, 128, 255, 127}
	r := &Recorder{pcmBuf: backing}
	samples := r.StopAndGetSamples()
	if len(samples) != 2 || samples[0] != -1 || samples[1] < 0.99 {
		t.Fatal("invalid PCM conversion")
	}
	for _, b := range backing {
		if b != 0 {
			t.Fatal("converted PCM remained in memory")
		}
	}
}
