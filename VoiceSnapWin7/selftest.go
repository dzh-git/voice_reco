package main

import (
	"fmt"
	sherpa "github.com/k2-fsa/sherpa-onnx-go/sherpa_onnx"
	"time"
	"voicesnap/internal/engine"
)

// selfTest never logs or prints recognized text, even for a user-provided WAV.
func selfTest(path string) int {
	eng, err := engine.New()
	if err != nil {
		fmt.Println("FAIL: local model initialization")
		return 1
	}
	defer eng.Close()
	wave := sherpa.ReadWave(path)
	if wave == nil || wave.SampleRate != 16000 {
		fmt.Println("FAIL: requires 16 kHz mono WAV")
		return 1
	}
	defer wipeSamples(wave.Samples)
	start := time.Now()
	text, err := eng.Recognize(wave.Samples)
	if err != nil || text == "" {
		fmt.Println("FAIL: local recognition")
		return 1
	}
	text = ""
	fmt.Printf("PASS: local recognition; backend=%s; elapsed=%s; transcript not retained\n", eng.HardwareInfo(), time.Since(start).Round(time.Millisecond))
	return 0
}
