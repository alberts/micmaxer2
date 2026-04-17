//go:build !darwin
// +build !darwin

package main

import "fmt"

// getSystemInputLevel is not implemented for non-Darwin systems
func getSystemInputLevel(deviceID string) (int, error) {
	return 0, fmt.Errorf("reading input device volume is only supported on macOS")
}

// syncVolumeChangeListeners is not implemented for non-Darwin systems
func syncVolumeChangeListeners(deviceIDs []string) error {
	_ = deviceIDs
	return fmt.Errorf("volume change listener is only supported on macOS")
}

// stopVolumeChangeListeners is not implemented for non-Darwin systems
func stopVolumeChangeListeners() error {
	return fmt.Errorf("volume change listener is only supported on macOS")
}

// startAudioHardwareListener is not implemented for non-Darwin systems
func startAudioHardwareListener() error {
	return fmt.Errorf("audio hardware listener is only supported on macOS")
}

// stopAudioHardwareListener is not implemented for non-Darwin systems
func stopAudioHardwareListener() error {
	return fmt.Errorf("audio hardware listener is only supported on macOS")
}

// setSystemInputLevel is not implemented for non-Darwin systems
func setSystemInputLevel(deviceID string, volume float32) error {
	return fmt.Errorf("setting input device volume is only supported on macOS")
}

// saveCheckedDevices is not implemented for non-Darwin systems
func saveCheckedDevices(deviceIDs []string) {
	// No-op on non-Darwin systems
}

// loadCheckedDevices is not implemented for non-Darwin systems
func loadCheckedDevices() ([]string, error) {
	// Return empty list on non-Darwin systems
	return []string{}, nil
}

// getDefaultInputDeviceID is not implemented for non-Darwin systems
func getDefaultInputDeviceID() (string, error) {
	return "", fmt.Errorf("default input device lookup is only supported on macOS")
}
