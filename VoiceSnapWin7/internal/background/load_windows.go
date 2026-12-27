package background

import (
	"syscall"
	"time"
	"unsafe"
)

type Mode int

const (
	Wait Mode = iota
	Slow
	Continuous
)

func Schedule(cpu int, idle, backlog time.Duration, manual bool) Mode {
	if manual || cpu < 0 || cpu >= 60 {
		return Wait
	}
	if idle >= time.Minute || backlog >= 2*time.Hour {
		return Continuous
	}
	if cpu < 30 {
		return Slow
	}
	return Wait
}

var (
	kernel      = syscall.NewLazyDLL("kernel32.dll")
	systemTimes = kernel.NewProc("GetSystemTimes")
	tickCount   = kernel.NewProc("GetTickCount")
	lastInput   = syscall.NewLazyDLL("user32.dll").NewProc("GetLastInputInfo")
)

type Meter struct {
	idle, total uint64
}

// Sample returns average system utilization since the previous reading.
// GetSystemTimes includes idle time in kernel time.
func (m *Meter) Sample() int {
	var idle, kernelTime, user uint64
	ok, _, _ := systemTimes.Call(uintptr(unsafe.Pointer(&idle)), uintptr(unsafe.Pointer(&kernelTime)), uintptr(unsafe.Pointer(&user)))
	if ok == 0 {
		return -1
	}
	total := kernelTime + user
	old := *m
	*m = Meter{idle, total}
	if old.total == 0 || total <= old.total || idle < old.idle || idle-old.idle > total-old.total {
		return -1
	}
	return int((total - old.total - (idle - old.idle)) * 100 / (total - old.total))
}

func Idle() time.Duration {
	var info struct{ Size, Tick uint32 }
	info.Size = uint32(unsafe.Sizeof(info))
	ok, _, _ := lastInput.Call(uintptr(unsafe.Pointer(&info)))
	if ok == 0 {
		return 0
	}
	now, _, _ := tickCount.Call()
	// Unsigned subtraction handles the 32-bit tick counter wrapping.
	return time.Duration(uint32(now)-info.Tick) * time.Millisecond
}
