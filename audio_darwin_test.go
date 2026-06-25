//go:build darwin

package main

import (
	"reflect"
	"testing"
)

func setupDarwinCoreAudioHooks(t *testing.T) {
	t.Helper()

	oldSyncVolumeListeners := rawSyncVolumeListeners
	oldClearVolumeListeners := rawClearVolumeListeners
	oldRegisterHardwareListener := rawRegisterHardwareListener
	oldUnregisterHardwareListener := rawUnregisterHardwareListener
	oldEnsureInputMaxed := rawEnsureInputMaxed
	oldGetInputVolumeScalar := rawGetInputVolumeScalar
	oldGetInputMute := rawGetInputMute

	rawSyncVolumeListeners = func([]string) int { return 0 }
	rawClearVolumeListeners = func() int { return 0 }
	rawRegisterHardwareListener = func() int { return 0 }
	rawUnregisterHardwareListener = func() int { return 0 }
	rawEnsureInputMaxed = func(string, float32) int { return 0 }
	rawGetInputVolumeScalar = func(string) float32 { return 0.5 }
	rawGetInputMute = func(string) int { return 0 }

	t.Cleanup(func() {
		rawSyncVolumeListeners = oldSyncVolumeListeners
		rawClearVolumeListeners = oldClearVolumeListeners
		rawRegisterHardwareListener = oldRegisterHardwareListener
		rawUnregisterHardwareListener = oldUnregisterHardwareListener
		rawEnsureInputMaxed = oldEnsureInputMaxed
		rawGetInputVolumeScalar = oldGetInputVolumeScalar
		rawGetInputMute = oldGetInputMute
	})
}

func TestRegisterVolumeChangeListenerError(t *testing.T) {
	cases := []struct {
		result int
		want   string
	}{
		{result: 0, want: ""},
		{result: -1, want: "device is no longer available"},
		{result: -2, want: "failed to register volume listener"},
		{result: -3, want: "failed to register mute listener"},
		{result: -4, want: "failed to allocate listener tracking state"},
	}

	for _, tc := range cases {
		err := registerVolumeChangeListenerError(tc.result)
		if tc.want == "" && err != nil {
			t.Fatalf("expected nil error for result %d, got %v", tc.result, err)
		}
		if tc.want != "" && (err == nil || err.Error() != tc.want) {
			t.Fatalf("unexpected error for result %d: got %v want %q", tc.result, err, tc.want)
		}
	}
}

func TestGoVolumeChangeCallbackUsesAsyncRunner(t *testing.T) {
	setupTestGlobals(t)

	oldDebounce := volumeChangeDebounce
	volumeChangeDebounce = 0
	t.Cleanup(func() { volumeChangeDebounce = oldDebounce })

	state.deviceStates["selected-device"] = true

	goVolumeChangeCallback := dispatchVolumeChangeEvent

	var asyncCalls int
	asyncRunner = func(fn func()) {
		asyncCalls++
		fn()
	}

	var calls []levelSetCall
	systemEnsureInputMaxed = func(deviceID string, volume float32) error {
		calls = append(calls, levelSetCall{deviceID: deviceID, volume: volume})
		return nil
	}

	goVolumeChangeCallback("selected-device", 0.2, false)

	if asyncCalls != 1 {
		t.Fatalf("expected async runner to be used once, got %d", asyncCalls)
	}

	expected := []levelSetCall{{deviceID: "selected-device", volume: targetVolumeLevel}}
	if !reflect.DeepEqual(calls, expected) {
		t.Fatalf("unexpected ensure calls: got %#v want %#v", calls, expected)
	}
}

func TestGoAudioHardwareChangeCallbackUsesAsyncRunner(t *testing.T) {
	setupTestGlobals(t)

	systemDeviceScanner = func() ([]audioInputDevice, error) {
		return []audioInputDevice{{ID: "selected", Name: "Selected Mic", IsDefault: true}}, nil
	}
	state.deviceStates["selected"] = true

	var asyncCalls int
	asyncRunner = func(fn func()) {
		asyncCalls++
		fn()
	}

	var setCalls []levelSetCall
	systemEnsureInputMaxed = func(deviceID string, volume float32) error {
		setCalls = append(setCalls, levelSetCall{deviceID: deviceID, volume: volume})
		return nil
	}

	goAudioHardwareChangeCallback()

	if asyncCalls != 1 {
		t.Fatalf("expected async runner to be used once, got %d", asyncCalls)
	}

	expected := []levelSetCall{{deviceID: "selected", volume: targetVolumeLevel}}
	if !reflect.DeepEqual(setCalls, expected) {
		t.Fatalf("unexpected setter calls: got %#v want %#v", setCalls, expected)
	}
}

func TestSyncVolumeChangeListenersContinuesAfterRegistrationFailure(t *testing.T) {
	setupTestGlobals(t)
	setupDarwinCoreAudioHooks(t)

	state.audioInputDevices = []audioInputDevice{
		{ID: "b", Name: "Beta Mic"},
		{ID: "a", Name: "Alpha Mic"},
	}

	rawSyncVolumeListeners = func(deviceIDs []string) int {
		if len(deviceIDs) == 2 {
			return -2
		}
		return 0
	}

	err := syncVolumeChangeListeners([]string{"b", "a", "b"})
	if err == nil || err.Error() != "failed to register volume listener" {
		t.Fatalf("unexpected sync error: %v", err)
	}
}

func TestSyncVolumeChangeListenersReturnsClearError(t *testing.T) {
	setupDarwinCoreAudioHooks(t)

	rawClearVolumeListeners = func() int { return 1 }

	if err := clearVolumeChangeListeners(); err == nil || err.Error() != "failed to unregister volume change listeners" {
		t.Fatalf("unexpected clear error: %v", err)
	}
}

func TestStopVolumeChangeListenersReturnsClearError(t *testing.T) {
	setupDarwinCoreAudioHooks(t)

	rawClearVolumeListeners = func() int { return 1 }

	if err := stopVolumeChangeListeners(); err == nil || err.Error() != "failed to unregister volume change listeners" {
		t.Fatalf("unexpected stop error: %v", err)
	}
}

func TestStartAudioHardwareListenerErrorMapping(t *testing.T) {
	setupDarwinCoreAudioHooks(t)

	cases := []struct {
		result int
		want   string
	}{
		{result: 0, want: ""},
		{result: -1, want: "failed to register device topology listener"},
		{result: -2, want: "failed to register default input device listener"},
		{result: 7, want: "unknown error registering audio hardware listener"},
	}

	for _, tc := range cases {
		rawRegisterHardwareListener = func() int { return tc.result }
		err := startAudioHardwareListener()
		if tc.want == "" && err != nil {
			t.Fatalf("expected nil error for result %d, got %v", tc.result, err)
		}
		if tc.want != "" && (err == nil || err.Error() != tc.want) {
			t.Fatalf("unexpected error for result %d: got %v want %q", tc.result, err, tc.want)
		}
	}
}

func TestStopAudioHardwareListenerErrorMapping(t *testing.T) {
	setupDarwinCoreAudioHooks(t)

	rawUnregisterHardwareListener = func() int { return 1 }

	if err := stopAudioHardwareListener(); err == nil || err.Error() != "failed to unregister audio hardware listener" {
		t.Fatalf("unexpected stop error: %v", err)
	}
}

func TestGetSystemInputLevelRoutesAndClamps(t *testing.T) {
	setupDarwinCoreAudioHooks(t)

	rawGetInputVolumeScalar = func(string) float32 { return 1.4 }
	rawGetInputMute = func(string) int { return 0 }

	level, err := getSystemInputLevel("device-1")
	if err != nil {
		t.Fatalf("unexpected device input level error: %v", err)
	}
	if level != 100 {
		t.Fatalf("expected clamped input level, got %d", level)
	}

	rawGetInputVolumeScalar = func(string) float32 { return 0.42 }
	rawGetInputMute = func(string) int { return 1 }

	level, err = getSystemInputLevel("device-1")
	if err != nil {
		t.Fatalf("unexpected muted device input level error: %v", err)
	}
	if level != 0 {
		t.Fatalf("expected muted device to report 0, got %d", level)
	}
}

func TestGetSystemInputLevelReturnsErrorWhenVolumeUnavailable(t *testing.T) {
	setupDarwinCoreAudioHooks(t)

	rawGetInputVolumeScalar = func(string) float32 { return -1 }
	rawGetInputMute = func(string) int { return -1 }

	if _, err := getSystemInputLevel("device-1"); err == nil || err.Error() != "failed to get input device volume (device may not support volume control)" {
		t.Fatalf("unexpected get level error: %v", err)
	}
}

func TestEnsureSystemInputMaxedErrorMapping(t *testing.T) {
	setupDarwinCoreAudioHooks(t)

	cases := []struct {
		result int
		want   string
	}{
		{result: -1, want: "failed to get device"},
		{result: -2, want: "device doesn't support volume control"},
		{result: -3, want: "failed to set volume"},
		{result: -4, want: "device is still muted"},
	}

	for _, tc := range cases {
		rawEnsureInputMaxed = func(string, float32) int { return tc.result }
		err := ensureSystemInputMaxed("device-1", 0.5)
		if err == nil || err.Error() != tc.want {
			t.Fatalf("unexpected ensure error for result %d: got %v want %q", tc.result, err, tc.want)
		}
	}
}

func TestCheckedDevicesPreferencesRoundTrip(t *testing.T) {
	original, err := loadCheckedDevices()
	if err != nil {
		t.Skipf("unable to read existing preferences: %v", err)
	}
	t.Cleanup(func() {
		saveCheckedDevices(original)
	})

	expected := []string{"micmaxer-test-a", "micmaxer-test-b"}
	saveCheckedDevices(expected)

	got, err := loadCheckedDevices()
	if err != nil {
		t.Fatalf("loadCheckedDevices returned error: %v", err)
	}

	if !reflect.DeepEqual(got, expected) {
		t.Fatalf("unexpected loaded preferences: got %#v want %#v", got, expected)
	}
}

func TestAudioListenerLifecycle(t *testing.T) {
	devices, err := listSystemAudioInputDevices()
	if err != nil || len(devices) == 0 {
		t.Skipf("unable to query input devices on this machine: %v", err)
	}

	deviceID := devices[0].ID
	if err := syncVolumeChangeListeners([]string{deviceID}); err != nil {
		t.Skipf("unable to synchronize volume listeners on this machine: %v", err)
	}
	defer func() {
		_ = stopVolumeChangeListeners()
	}()

	if err := syncVolumeChangeListeners([]string{deviceID}); err != nil {
		t.Fatalf("syncVolumeChangeListeners returned error: %v", err)
	}

	if err := stopVolumeChangeListeners(); err != nil {
		t.Fatalf("stopVolumeChangeListeners returned error: %v", err)
	}
}

func TestAudioHardwareListenerLifecycle(t *testing.T) {
	if err := startAudioHardwareListener(); err != nil {
		t.Skipf("unable to start audio hardware listener on this machine: %v", err)
	}

	if err := stopAudioHardwareListener(); err != nil {
		t.Fatalf("stopAudioHardwareListener returned error: %v", err)
	}
}

func TestListSystemAudioInputDevicesLive(t *testing.T) {
	devices, err := listSystemAudioInputDevices()
	if err != nil {
		t.Skipf("unable to list input devices on this machine: %v", err)
	}

	for _, device := range devices {
		if device.ID == "" || device.Name == "" {
			t.Fatalf("expected non-empty device metadata: %#v", device)
		}
	}
}