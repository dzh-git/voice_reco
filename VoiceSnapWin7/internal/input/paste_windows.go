//go:build windows

package input

import (
	"errors"
	"runtime"
	"sync"
	"syscall"
	"time"
	"unicode/utf16"
	"unsafe"
)

var user32 = syscall.NewLazyDLL("user32.dll")
var procSendInput = user32.NewProc("SendInput")
var procForeground = user32.NewProc("GetForegroundWindow")
var procKeyState = user32.NewProc("GetAsyncKeyState")

const (
	inputKeyboard    = 1
	keyeventfKeyUp   = 0x0002
	keyeventfUnicode = 0x0004
)

type keyboardInput struct {
	wVk         uint16
	wScan       uint16
	dwFlags     uint32
	time        uint32
	dwExtraInfo uintptr
}

// INPUT union size is set by MOUSEINPUT: 40 bytes x64, 28 bytes x86.
type input struct {
	inputType uint32
	ki        keyboardInput
	padding   [8]byte
}
type inputBackend interface {
	foreground() uintptr
	modifiersDown() bool
	send([]input) uintptr
}
type nativeInput struct{}

func (nativeInput) foreground() uintptr { return foreground() }
func (nativeInput) modifiersDown() bool { return modifiersDown() }
func (nativeInput) send(events []input) uintptr {
	sent, _, _ := procSendInput.Call(uintptr(len(events)), uintptr(unsafe.Pointer(&events[0])), unsafe.Sizeof(input{}))
	runtime.KeepAlive(events)
	return sent
}

type windowsPaster struct {
	mu      sync.Mutex
	backend inputBackend
}

func (p *windowsPaster) system() inputBackend {
	if p.backend != nil {
		return p.backend
	}
	return nativeInput{}
}

func newPlatformPaster() Paster                  { return &windowsPaster{} }
func (p *windowsPaster) Paste(text string) error { return p.TypeText(text) }
func foreground() uintptr                        { h, _, _ := procForeground.Call(); return h }

// Window handles only, never titles or window contents.
func (p *windowsPaster) CaptureTarget() uintptr { return p.system().foreground() }
func (p *windowsPaster) IsTarget(target uintptr) bool {
	return target != 0 && p.system().foreground() == target
}
func modifiersDown() bool {
	for _, vk := range []uintptr{0x10, 0x11, 0x12, 0x5B, 0x5C} {
		state, _, _ := procKeyState.Call(vk)
		if state&0x8000 != 0 {
			return true
		}
	}
	return false
}
func makeUnicodeInputs(text string) []input {
	var events []input
	for _, r := range text {
		var units []uint16
		if r > 0xffff {
			high, low := utf16.EncodeRune(r)
			units = []uint16{uint16(high), uint16(low)}
		} else {
			units = []uint16{uint16(r)}
		}
		for _, unit := range units {
			events = append(events,
				input{inputType: inputKeyboard, ki: keyboardInput{wScan: unit, dwFlags: keyeventfUnicode}},
				input{inputType: inputKeyboard, ki: keyboardInput{wScan: unit, dwFlags: keyeventfUnicode | keyeventfKeyUp}})
		}
	}
	return events
}
func (p *windowsPaster) TypeText(text string) error {
	return p.TypeTextAt(text, p.CaptureTarget())
}

// TypeTextAt keeps the recording target throughout the operation; never retarget.
func (p *windowsPaster) TypeTextAt(text string, target uintptr) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	api := p.system()
	if text == "" {
		return nil
	}
	if target == 0 {
		return errors.New("no foreground input window")
	}
	deadline := time.Now().Add(2 * time.Second)
	for api.modifiersDown() {
		if time.Now().After(deadline) {
			return errors.New("release modifier keys before input")
		}
		time.Sleep(10 * time.Millisecond)
	}
	events := makeUnicodeInputs(text)
	defer func() {
		for i := range events {
			events[i] = input{}
		}
		runtime.KeepAlive(events)
	}()
	for offset := 0; offset < len(events); {
		if api.foreground() != target || api.modifiersDown() {
			return errors.New("input interrupted by focus or modifier change")
		}
		// Modern editors/IME may process VK_PACKET asynchronously. Sending an
		// entire sentence at once can reorder adjacent characters. Pace one
		// Unicode scalar at a time; keep both surrogate halves in one call.
		end := offset + 2
		if events[offset].ki.wScan >= 0xD800 && events[offset].ki.wScan <= 0xDBFF {
			end += 2
		}
		batch := events[offset:end]
		sent := api.send(batch)
		if sent != uintptr(len(batch)) {
			// Release an unmatched key-down, but never retry text after partial success.
			if sent > 0 && sent%2 == 1 {
				release := batch[sent-1]
				release.ki.dwFlags |= keyeventfKeyUp
				api.send([]input{release})
			}
			return errors.New("Unicode input incomplete; check target permissions and compatibility")
		}
		offset = end
		time.Sleep(12 * time.Millisecond)
	}
	return nil
}
