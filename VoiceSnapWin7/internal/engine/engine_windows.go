//go:build windows

package engine

import (
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"syscall"
	"voicesnap/internal/logger"

	_ "github.com/k2-fsa/sherpa-onnx-go-windows"
	sherpa "github.com/k2-fsa/sherpa-onnx-go/sherpa_onnx"
)

type sherpaEngine struct {
	mu         sync.Mutex
	recognizer *sherpa.OfflineRecognizer
	hwInfo     string
}

func newPlatformEngine() (Engine, error) {
	return newRecognizer(4, true)
}

// Isolate manual dictation from non-preemptible background decoding.
func NewBackground() (Engine, error) {
	if !ModelExists() {
		return nil, fmt.Errorf("local model missing")
	}
	return newRecognizer(1, false)
}

func newRecognizer(threads int, allowCUDA bool) (Engine, error) {
	modelPath := ModelPath()
	tokensPath := TokensPath()

	provider := "cpu"
	if allowCUDA && os.Getenv("VOICESNAP_PROVIDER") != "cpu" && cudaAvailable() {
		fp32 := filepath.Join(ModelDir(), "model.onnx")
		if st, err := os.Stat(fp32); err == nil && st.Size() > 0 {
			provider = "cuda"
			modelPath = fp32
		}
	}
	config := sherpa.OfflineRecognizerConfig{}
	config.FeatConfig.SampleRate = 16000
	config.FeatConfig.FeatureDim = 80
	config.ModelConfig.SenseVoice.Model = modelPath
	config.ModelConfig.SenseVoice.Language = "zh"
	config.ModelConfig.SenseVoice.UseInverseTextNormalization = 1
	config.ModelConfig.Tokens = tokensPath
	config.ModelConfig.NumThreads = threads
	config.ModelConfig.Provider = provider
	config.DecodingMethod = "greedy_search"

	recognizer := sherpa.NewOfflineRecognizer(&config)
	if recognizer == nil && provider == "cuda" {
		provider = "cpu"
		config.ModelConfig.Provider = provider
		config.ModelConfig.SenseVoice.Model = ModelPath()
		recognizer = sherpa.NewOfflineRecognizer(&config)
	}
	if recognizer != nil {
		info := "SenseVoice · " + provider
		if provider == "cuda" {
			info = "SenseVoice · CUDA requested (native CPU fallback possible)"
		}
		logger.Info("Engine initialized: %s", info)
		return &sherpaEngine{
			recognizer: recognizer,
			hwInfo:     info,
		}, nil
	}

	return nil, fmt.Errorf("failed to initialize sherpa-onnx CPU engine")
}

func (e *sherpaEngine) Recognize(samples []float32) (string, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.recognizer == nil {
		return "", fmt.Errorf("recognizer closed")
	}
	stream := sherpa.NewOfflineStream(e.recognizer)
	if stream == nil {
		return "", fmt.Errorf("cannot create recognition stream")
	}
	defer sherpa.DeleteOfflineStream(stream)

	stream.AcceptWaveform(16000, samples)

	e.recognizer.Decode(stream)
	result := stream.GetResult()
	if result == nil {
		return "", fmt.Errorf("recognition returned no result")
	}

	return result.Text, nil
}

func (e *sherpaEngine) HardwareInfo() string {
	return e.hwInfo
}

func (e *sherpaEngine) Close() {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.recognizer != nil {
		sherpa.DeleteOfflineRecognizer(e.recognizer)
		e.recognizer = nil
	}
}

// Probe local driver and dependent CUDA DLLs before requesting CUDA. No network
// discovery or package installation occurs. Keep provider loaded for ORT's life.
var cudaDLL *syscall.DLL

func cudaAvailable() bool {
	driver, err := syscall.LoadDLL("nvcuda.dll")
	if err != nil {
		return false
	}
	defer driver.Release()
	init, err := driver.FindProc("cuInit")
	if err != nil {
		return false
	}
	ret, _, _ := init.Call(0)
	if ret != 0 {
		return false
	}
	exe, err := os.Executable()
	if err != nil {
		return false
	}
	cudaDLL, err = syscall.LoadDLL(filepath.Join(filepath.Dir(exe), "onnxruntime_providers_cuda.dll"))
	return err == nil
}
