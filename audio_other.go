//go:build !darwin

package main

import "fmt"

func listSystemAudioInputDevices() ([]audioInputDevice, error) {
	return nil, fmt.Errorf("listing audio input devices is only supported on macOS")
}

func getSystemInputLevel(deviceID string) (int, error) {
	_ = deviceID
	return 0, fmt.Errorf("reading input device volume is only supported on macOS")
}

func ensureSystemInputMaxed(deviceID string, volume float32) error {
	_ = deviceID
	_ = volume
	return fmt.Errorf("ensuring input device volume is only supported on macOS")
}

func syncVolumeChangeListeners(deviceIDs []string) error {
	_ = deviceIDs
	return fmt.Errorf("volume change listener is only supported on macOS")
}

func stopVolumeChangeListeners() error {
	return fmt.Errorf("volume change listener is only supported on macOS")
}

func startAudioHardwareListener() error {
	return fmt.Errorf("audio hardware listener is only supported on macOS")
}

func stopAudioHardwareListener() error {
	return fmt.Errorf("audio hardware listener is only supported on macOS")
}

func saveCheckedDevices(deviceIDs []string) {
	_ = deviceIDs
}

func loadCheckedDevices() ([]string, error) {
	return []string{}, nil
}
