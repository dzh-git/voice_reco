//go:build windows

package input

import (
	"strings"
	"testing"
)

// Fault injection at the OS boundary: assert no duplicate/re-targeted text.
type faultyInput struct {
	calls         [][]input
	sent          uintptr
	changeFocus   bool
	pressModifier bool
}

func (f *faultyInput) foreground() uintptr {
	if f.changeFocus && len(f.calls) > 0 {
		return 999
	}
	return 123
}
func (f *faultyInput) modifiersDown() bool { return f.pressModifier && len(f.calls) > 0 }
func (f *faultyInput) send(events []input) uintptr {
	f.calls = append(f.calls, append([]input(nil), events...))
	if f.sent != ^uintptr(0) {
		return f.sent
	}
	return uintptr(len(events))
}
func TestPartialInputNeverResendsText(t *testing.T) {
	for _, accepted := range []uintptr{0, 1, 2} {
		f := &faultyInput{sent: accepted}
		p := &windowsPaster{backend: f}
		if p.TypeTextAt("𠀀", 123) == nil {
			t.Fatal("partial acceptance reported success")
		}
		count := 1
		if accepted == 1 {
			count = 2
		}
		if len(f.calls) != count {
			t.Fatal("text retried after partial input")
		}
		if accepted == 1 && (len(f.calls[1]) != 1 || f.calls[1][0].ki.dwFlags != 6) {
			t.Fatal("unmatched Unicode key not released")
		}
	}
}
func TestFocusChangeAndModifierInterruptLongInput(t *testing.T) {
	for _, f := range []*faultyInput{{sent: ^uintptr(0), changeFocus: true}, {sent: ^uintptr(0), pressModifier: true}} {
		p := &windowsPaster{backend: f}
		if p.TypeTextAt(strings.Repeat("中文", 100), 123) == nil || len(f.calls) != 1 {
			t.Fatal("continued input after interruption")
		}
	}
}
func TestOriginalTargetIsNotRecaptured(t *testing.T) {
	f := &faultyInput{sent: ^uintptr(0)}
	p := &windowsPaster{backend: f}
	if p.TypeTextAt("中文", 999) == nil || len(f.calls) != 0 {
		t.Fatal("retargeted the private result")
	}
}
func TestBatchDoesNotSplitSurrogatePair(t *testing.T) {
	f := &faultyInput{sent: ^uintptr(0)}
	p := &windowsPaster{backend: f}
	if err := p.TypeTextAt(strings.Repeat("中", 31)+"𠀀", 123); err != nil {
		t.Fatal(err)
	}
	if len(f.calls) != 32 || len(f.calls[30]) != 2 || len(f.calls[31]) != 4 {
		t.Fatal("surrogate pair split between batches")
	}
}
