//go:build darwin

package main

import (
	"fmt"
	"log"
	"os"
	"path/filepath"
	"sync"
	"time"
)

const traceLogPath = "Library/Logs/MicMaxer2/trace.log"

var (
	traceOnce sync.Once
	traceFile *os.File
	traceMu   sync.Mutex
	traceOn   bool
)

func initTraceLogging() {
	traceOnce.Do(func() {
		if os.Getenv("MICMAXER_TRACE") == "" && os.Getenv("MICMAXER_DEBUG") == "" {
			return
		}

		home, err := os.UserHomeDir()
		if err != nil {
			log.Printf("trace: home dir: %v", err)
			return
		}

		dir := filepath.Join(home, "Library", "Logs", "MicMaxer2")
		if err := os.MkdirAll(dir, 0o755); err != nil {
			log.Printf("trace: mkdir: %v", err)
			return
		}

		path := filepath.Join(dir, "trace.log")
		f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
		if err != nil {
			log.Printf("trace: open %s: %v", path, err)
			return
		}

		traceFile = f
		traceOn = true
		log.Printf("Trace logging enabled: %s", path)
	})
}

func traceEvent(format string, args ...any) {
	initTraceLogging()
	if !traceOn {
		return
	}

	line := fmt.Sprintf("%s %s\n", time.Now().Format("2006-01-02 15:04:05.000"), fmt.Sprintf(format, args...))

	traceMu.Lock()
	defer traceMu.Unlock()

	_, _ = traceFile.WriteString(line)
}
