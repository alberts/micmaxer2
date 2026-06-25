//go:build darwin

package main

/*
#cgo LDFLAGS: -framework CoreAudio -framework Foundation
#include <stdlib.h>
#include "coreaudio_darwin.h"
*/
import "C"
import (
	"fmt"
	"log"
	"sync"
	"time"
	"unsafe"
)

const appBundleID = "com.alberts.micmaxer2"

const legacyPreferencesBundleID = "com.micmaxer2.app"

var (
	rawSyncVolumeListeners = func(deviceIDs []string) int {
		if len(deviceIDs) == 0 {
			return int(C.coreaudio_sync_volume_listeners(nil, 0))
		}
		cIDs := cStringArray(deviceIDs)
		defer freeCStringArray(cIDs)
		return int(C.coreaudio_sync_volume_listeners((**C.char)(unsafe.Pointer(&cIDs[0])), C.int(len(cIDs))))
	}
	rawClearVolumeListeners = func() int {
		return int(C.coreaudio_clear_volume_listeners())
	}
	rawRegisterHardwareListener = func() int {
		return int(C.coreaudio_register_hardware_listener())
	}
	rawUnregisterHardwareListener = func() int {
		return int(C.coreaudio_unregister_hardware_listener())
	}
	rawEnsureInputMaxed = func(deviceID string, volume float32) int {
		cDeviceID := C.CString(deviceID)
		defer C.free(unsafe.Pointer(cDeviceID))
		return int(C.coreaudio_ensure_input_maxed(cDeviceID, C.float(volume)))
	}
	rawGetInputVolumeScalar = func(deviceID string) float32 {
		cDeviceID := C.CString(deviceID)
		defer C.free(unsafe.Pointer(cDeviceID))
		return float32(C.coreaudio_get_input_volume_scalar(cDeviceID))
	}
	rawGetInputMute = func(deviceID string) int {
		cDeviceID := C.CString(deviceID)
		defer C.free(unsafe.Pointer(cDeviceID))
		return int(C.coreaudio_get_input_mute(cDeviceID))
	}
)

var volumeChangeDebounce = 25 * time.Millisecond

var (
	volumeDebounceMu      sync.Mutex
	volumeDebouncePending = map[string]volumeDebounceState{}
)

type volumeDebounceState struct {
	volume float32
	muted  bool
	timer  *time.Timer
}

//export goVolumeChangeCallback
func goVolumeChangeCallback(deviceUID *C.char, volume C.float, muted C.int) {
	dispatchVolumeChangeEvent(C.GoString(deviceUID), float32(volume), int(muted) != 0)
}

func dispatchVolumeChangeEvent(deviceID string, volume float32, isMuted bool) {
	if volumeChangeDebounce <= 0 {
		asyncRunner(func() {
			handleVolumeChangeEvent(deviceID, volume, isMuted)
		})
		return
	}

	volumeDebounceMu.Lock()
	state, exists := volumeDebouncePending[deviceID]
	if exists {
		state.timer.Stop()
	}
	state.volume = volume
	state.muted = isMuted
	state.timer = time.AfterFunc(volumeChangeDebounce, func() {
		volumeDebounceMu.Lock()
		pending := volumeDebouncePending[deviceID]
		delete(volumeDebouncePending, deviceID)
		volumeDebounceMu.Unlock()

		asyncRunner(func() {
			handleVolumeChangeEvent(deviceID, pending.volume, pending.muted)
		})
	})
	volumeDebouncePending[deviceID] = state
	volumeDebounceMu.Unlock()
}

//export goAudioHardwareChangeCallback
func goAudioHardwareChangeCallback() {
	asyncRunner(handleAudioHardwareChangeEvent)
}

func listSystemAudioInputDevices() ([]audioInputDevice, error) {
	var cDevices *C.CoreAudioCaptureDevice
	var count C.int

	if result := C.coreaudio_list_capture_devices(&cDevices, &count); result != 0 {
		return nil, fmt.Errorf("failed to list capture devices")
	}
	if count == 0 {
		return []audioInputDevice{}, nil
	}

	devices := make([]audioInputDevice, int(count))
	cSlice := unsafe.Slice(cDevices, int(count))
	for i := range cSlice {
		devices[i] = audioInputDevice{
			ID:                   C.GoString(cSlice[i].uid),
			Name:                 C.GoString(cSlice[i].name),
			IsDefault:            int(cSlice[i].is_default) != 0,
			SupportsVolumeControl: int(cSlice[i].has_volume_control) != 0,
		}
	}

	C.coreaudio_free_capture_devices(cDevices, count)
	return devices, nil
}

func syncVolumeChangeListeners(deviceIDs []string) error {
	result := rawSyncVolumeListeners(uniqueSortedStrings(deviceIDs))
	if result == 0 {
		return nil
	}

	err := registerVolumeChangeListenerError(result)
	log.Printf("Live volume listener sync completed with issues: %v", err)
	return err
}

func stopVolumeChangeListeners() error {
	if err := clearVolumeChangeListeners(); err != nil {
		return err
	}
	log.Println("Successfully unregistered volume change listeners")
	return nil
}

func clearVolumeChangeListeners() error {
	if rawClearVolumeListeners() != 0 {
		return fmt.Errorf("failed to unregister volume change listeners")
	}
	return nil
}

func startAudioHardwareListener() error {
	switch rawRegisterHardwareListener() {
	case 0:
		return nil
	case -1:
		return fmt.Errorf("failed to register device topology listener")
	case -2:
		return fmt.Errorf("failed to register default input device listener")
	default:
		return fmt.Errorf("unknown error registering audio hardware listener")
	}
}

func stopAudioHardwareListener() error {
	if rawUnregisterHardwareListener() != 0 {
		return fmt.Errorf("failed to unregister audio hardware listener")
	}
	return nil
}

func registerVolumeChangeListenerError(result int) error {
	switch result {
	case 0:
		return nil
	case -1:
		return fmt.Errorf("device is no longer available")
	case -2:
		return fmt.Errorf("failed to register volume listener")
	case -3:
		return fmt.Errorf("failed to register mute listener")
	case -4:
		return fmt.Errorf("failed to allocate listener tracking state")
	default:
		return fmt.Errorf("unknown error registering volume change listener: %d", result)
	}
}

func getSystemInputLevel(deviceID string) (int, error) {
	volumeScalar := rawGetInputVolumeScalar(deviceID)
	muteState := rawGetInputMute(deviceID)

	if volumeScalar < 0 && muteState < 0 {
		return 0, fmt.Errorf("failed to get input device volume (device may not support volume control)")
	}

	if muteState == 1 {
		return 0, nil
	}

	if volumeScalar < 0 {
		return 100, nil
	}

	volumePercent := int(volumeScalar * 100)
	if volumePercent < 0 {
		volumePercent = 0
	} else if volumePercent > 100 {
		volumePercent = 100
	}

	return volumePercent, nil
}

func ensureSystemInputMaxed(deviceID string, volume float32) error {
	if volume < 0.0 {
		volume = 0.0
	} else if volume > 1.0 {
		volume = 1.0
	}

	switch rawEnsureInputMaxed(deviceID, volume) {
	case 0:
		return nil
	case -1:
		return fmt.Errorf("failed to get device")
	case -2:
		return fmt.Errorf("device doesn't support volume control")
	case -3:
		return fmt.Errorf("failed to set volume")
	case -4:
		return fmt.Errorf("device is still muted")
	default:
		return fmt.Errorf("unknown error ensuring max volume")
	}
}

func saveCheckedDevices(deviceIDs []string) {
	cBundleID := C.CString(appBundleID)
	defer C.free(unsafe.Pointer(cBundleID))

	if len(deviceIDs) == 0 {
		C.coreaudio_save_checked_devices(cBundleID, nil, 0)
		return
	}

	cDeviceIDs := cStringArray(deviceIDs)
	defer freeCStringArray(cDeviceIDs)
	C.coreaudio_save_checked_devices(
		cBundleID,
		(**C.char)(unsafe.Pointer(&cDeviceIDs[0])),
		C.int(len(cDeviceIDs)),
	)
}

func loadCheckedDevices() ([]string, error) {
	ids, err := loadCheckedDevicesForBundle(appBundleID)
	if err != nil {
		return nil, err
	}
	if len(ids) > 0 {
		return ids, nil
	}

	legacyIDs, legacyErr := loadCheckedDevicesForBundle(legacyPreferencesBundleID)
	if legacyErr != nil {
		return ids, legacyErr
	}
	if len(legacyIDs) == 0 {
		return ids, nil
	}

	saveCheckedDevices(legacyIDs)
	return legacyIDs, nil
}

func loadCheckedDevicesForBundle(bundleID string) ([]string, error) {
	cBundleID := C.CString(bundleID)
	defer C.free(unsafe.Pointer(cBundleID))

	var cDeviceIDs **C.char
	count := C.coreaudio_load_checked_devices(cBundleID, &cDeviceIDs)
	if count < 0 {
		return nil, fmt.Errorf("failed to load preferences")
	}
	if count == 0 {
		return []string{}, nil
	}

	deviceIDs := make([]string, int(count))
	cSlice := unsafe.Slice(cDeviceIDs, int(count))
	for i := range cSlice {
		deviceIDs[i] = C.GoString(cSlice[i])
		C.free(unsafe.Pointer(cSlice[i]))
	}
	C.free(unsafe.Pointer(cDeviceIDs))
	return deviceIDs, nil
}

func cStringArray(values []string) []*C.char {
	cValues := make([]*C.char, len(values))
	for i, value := range values {
		cValues[i] = C.CString(value)
	}
	return cValues
}

func freeCStringArray(values []*C.char) {
	for _, value := range values {
		C.free(unsafe.Pointer(value))
	}
}
