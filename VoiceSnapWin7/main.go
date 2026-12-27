package main

import (
	"os"
	"voicesnap/internal/logger"
	"voicesnap/internal/singleinstance"
)

func main() {
	if len(os.Args) == 3 && os.Args[1] == "--self-test" {
		os.Exit(selfTest(os.Args[2]))
	}
	logger.Init()
	defer logger.Close()
	logger.Info("VoiceSnap Offline starting...")

	lock, err := singleinstance.Acquire()
	if err != nil {
		logger.Info("Another instance is already running, exiting")
		os.Exit(0)
	}
	defer lock.Release()

	if err := RunApp(); err != nil {
		logger.Error("Application error: %v", err)
		os.Exit(1)
	}
}
