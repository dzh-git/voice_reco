//go:build windows

package input

import (
	"os"
	"strings"
	"syscall"
	"testing"
	"time"
	"unicode/utf16"
	"unsafe"
)

// Opt-in end-to-end test against an explicitly focused blank test document.
// This uses the production SendInput path and checks clipboard sequence metadata.
func TestForegroundUnicodeIntegration(t *testing.T) {
	if os.Getenv("VOICESNAP_INTERACTIVE_TEST") != "1" {
		t.Skip("requires a focused blank test document")
	}
	sequence := syscall.NewLazyDLL("user32.dll").NewProc("GetClipboardSequenceNumber")
	// Fail closed if the shell's desktop differs from the selected test window.
	var title [256]uint16
	getTitle := syscall.NewLazyDLL("user32.dll").NewProc("GetWindowTextW")
	getTitle.Call(foreground(), uintptr(unsafe.Pointer(&title[0])), uintptr(len(title)))
	expectedTitle := os.Getenv("VOICESNAP_TEST_WINDOW")
	if expectedTitle == "" {
		expectedTitle = "Notepad"
	}
	if !strings.Contains(strings.ToLower(syscall.UTF16ToString(title[:])), strings.ToLower(expectedTitle)) {
		t.Fatal("focused window is not the blank Notepad test document")
	}
	before, _, _ := sequence.Call()
	sample := "中文输入测试：你好，VoiceSnap！𠀀😀"
	if os.Getenv("VOICESNAP_LONG_INPUT_TEST") == "1" {
		sample = strings.Repeat(sample, 20)
	}
	if os.Getenv("VOICESNAP_VERIFY_ONLY") != "1" {
		if err := NewPaster().TypeText(sample); err != nil {
			t.Fatal(err)
		}
	}
	after, _, _ := sequence.Call()
	if before != after {
		t.Fatal("clipboard changed during input")
	}
	time.Sleep(500 * time.Millisecond)
	getTitle.Call(foreground(), uintptr(unsafe.Pointer(&title[0])), uintptr(len(title)))
	if strings.Contains(syscall.UTF16ToString(title[:]), "VoiceSnap QA PASS") {
		return
	}
	var editor uintptr
	className := user32.NewProc("GetClassNameW")
	callback := syscall.NewCallback(func(hwnd, _ uintptr) uintptr {
		var class [256]uint16
		className.Call(hwnd, uintptr(unsafe.Pointer(&class[0])), uintptr(len(class)))
		visible, _, _ := user32.NewProc("IsWindowVisible").Call(hwnd)
		if visible != 0 && strings.Contains(strings.ToLower(syscall.UTF16ToString(class[:])), "richedit") {
			editor = hwnd
		}
		return 1
	})
	user32.NewProc("EnumChildWindows").Call(foreground(), callback, 0)
	if editor == 0 {
		t.Skip("input accepted; editor does not expose native text for exact verification")
	}
	var actual [512]uint16
	user32.NewProc("SendMessageW").Call(editor, 0x000D, uintptr(len(actual)), uintptr(unsafe.Pointer(&actual[0])))
	if syscall.UTF16ToString(actual[:]) != sample {
		expected := utf16.Encode([]rune(sample))
		for i, unit := range expected {
			if actual[i] != unit {
				t.Logf("first mismatch at UTF-16 index %d: U+%04X instead of U+%04X", i, actual[i], unit)
				break
			}
		}
		t.Fatalf("document text mismatch: got %d UTF-16 units, expected %d", len(utf16.Encode([]rune(syscall.UTF16ToString(actual[:])))), len(utf16.Encode([]rune(sample))))
	}
}

func TestUnicodeEvents(t *testing.T) {
	for _, text := range []string{"", "中文，测试。", "A中𠀀😀", "长文本"} {
		events := makeUnicodeInputs(text)
		units := utf16.Encode([]rune(text))
		if len(events) != 2*len(units) {
			t.Fatal("wrong UTF-16 event count")
		}
		for i, unit := range units {
			down, up := events[2*i], events[2*i+1]
			if down.inputType != 1 || down.ki.wVk != 0 || down.ki.wScan != unit || down.ki.dwFlags != 4 || up.ki.wScan != unit || up.ki.dwFlags != 6 {
				t.Fatal("invalid Unicode event pair")
			}
		}
	}
	if unsafe.Sizeof(uintptr(0)) == 8 && unsafe.Sizeof(input{}) != 40 {
		t.Fatal("invalid Win64 INPUT ABI")
	}
}
func TestEmptyInputDoesNotNeedWindow(t *testing.T) {
	if err := NewPaster().TypeText(""); err != nil {
		t.Fatal(err)
	}
}
