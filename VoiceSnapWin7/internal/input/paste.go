package input

// Paster provides platform-specific text input. Windows only uses SendInput.
type Paster interface {
	// Paste is a compatibility alias for Unicode typing on Windows.
	Paste(text string) error
	// TypeText simulates typing via Unicode input events on Windows.
	TypeText(text string) error
}

// NewPaster creates a new platform-specific paster.
func NewPaster() Paster {
	return newPlatformPaster()
}
