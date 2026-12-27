//go:build windows

package main

import (
	"syscall"
	"unsafe"
	"voicesnap/internal/engine"
)

// Shared Win32 controls for the local hotkey dialog; no download UI exists.
const (
	wsOverlapped    = 0
	wsCaption       = 0x00C00000
	wsSysMenu       = 0x00080000
	wsVisible       = 0x10000000
	wsChild         = 0x40000000
	ssCenter        = 1
	staticClassName = "STATIC"
	mbOK            = 0
	mbIconError     = 0x10
)

var (
	procSendMessageW   = user32T.NewProc("SendMessageW")
	procUpdateWindow   = user32T.NewProc("UpdateWindow")
	procSetWindowTextW = user32T.NewProc("SetWindowTextW")
	procMessageBoxW    = user32T.NewProc("MessageBoxW")
)

func messageBox(hwnd uintptr, text, caption string, flags uint32) int {
	t, _ := syscall.UTF16PtrFromString(text)
	c, _ := syscall.UTF16PtrFromString(caption)
	ret, _, _ := procMessageBoxW.Call(hwnd, uintptr(unsafe.Pointer(t)), uintptr(unsafe.Pointer(c)), uintptr(flags))
	return int(ret)
}
func EnsureModel() bool {
	if engine.ModelExists() {
		return true
	}
	messageBox(0, "缺少本地模型。请将 model.onnx（或 model.int8.onnx）和 tokens.txt 放入程序旁的 models/sensevoice 文件夹，然后重新启动。此版本不会联网下载。", "VoiceSnap Offline", mbOK|mbIconError)
	return false
}
