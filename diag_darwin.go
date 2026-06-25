//go:build darwin

package main

import (
	"fmt"
	"log"
	"os"
	"os/signal"
	"syscall"
	"time"
)

// Run with: go run . -diag
func runDiag() {
	log.SetFlags(log.Ltime | log.Lmicroseconds)

	fmt.Println("=== MicMaxer live diagnostics ===")

	devices, err := listSystemAudioInputDevices()
	if err != nil {
		log.Fatalf("list devices: %v", err)
	}

	for _, d := range devices {
		mark := ""
		if d.IsDefault {
			mark = " [DEFAULT]"
		}
		level, levelErr := getSystemInputLevel(d.ID)
		fmt.Printf("%s%s uid=%q vol_ctrl=%v level=%d%% level_err=%v\n",
			d.Name, mark, d.ID, d.SupportsVolumeControl, level, levelErr)
	}

	target := ""
	for _, d := range devices {
		if d.IsDefault {
			target = d.ID
			break
		}
	}
	if target == "" && len(devices) > 0 {
		target = devices[0].ID
	}

	fmt.Printf("\nMonitoring %q — lower your mic volume in System Settings now.\n", target)
	fmt.Println("Press Ctrl+C to stop.")

	if err := syncVolumeChangeListeners([]string{target}); err != nil {
		log.Printf("listener sync: %v", err)
	}

	orig := asyncRunner
	eventCh := make(chan struct{}, 64)
	asyncRunner = func(fn func()) {
		eventCh <- struct{}{}
		orig(fn)
	}

	sig := make(chan os.Signal, 1)
	signal.Notify(sig, syscall.SIGINT, syscall.SIGTERM)

	ticker := time.NewTicker(2 * time.Second)
	defer ticker.Stop()
	defer func() { _ = stopVolumeChangeListeners() }()

	for {
		select {
		case <-sig:
			return
		case <-eventCh:
			level, err := getSystemInputLevel(target)
			log.Printf(">>> VOLUME EVENT handled — current level=%d%% err=%v", level, err)
		case <-ticker.C:
			level, err := getSystemInputLevel(target)
			log.Printf("poll level=%d%% err=%v", level, err)
		}
	}
}
