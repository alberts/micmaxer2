//go:build darwin
// +build darwin

package main

import (
	"reflect"
	"testing"
)

func setupDarwinCoreAudioHooks(t *testing.T) {
	t.Helper()

	oldRegisterVolumeChangeListener := rawRegisterVolumeChangeListener
	oldClearVolumeChangeListeners := rawClearVolumeChangeListeners
	oldRegisterAudioHardwareListener := rawRegisterAudioHardwareListener
	oldUnregisterAudioHardwareListener := rawUnregisterAudioHardwareListener
	oldCopyDefaultInputDeviceID := rawCopyDefaultInputDeviceID
	oldGetDefaultInputDeviceVolume := rawGetDefaultInputDeviceVolume
	oldGetInputDeviceVolume := rawGetInputDeviceVolume
	oldGetDefaultInputDeviceMute := rawGetDefaultInputDeviceMute
	oldGetInputDeviceMute := rawGetInputDeviceMute
	oldSetDefaultInputDeviceVolume := rawSetDefaultInputDeviceVolume
	oldSetInputDeviceVolume := rawSetInputDeviceVolume

	rawRegisterVolumeChangeListener = func(string) int { return 0 }
	rawClearVolumeChangeListeners = func() int { return 0 }
	rawRegisterAudioHardwareListener = func() int { return 0 }
	rawUnregisterAudioHardwareListener = func() int { return 0 }
	rawCopyDefaultInputDeviceID = oldCopyDefaultInputDeviceID
	rawGetDefaultInputDeviceVolume = func() float32 { return 0.5 }
	rawGetInputDeviceVolume = func(string) float32 { return 0.5 }
	rawGetDefaultInputDeviceMute = func() int { return 0 }
	rawGetInputDeviceMute = func(string) int { return 0 }
	rawSetDefaultInputDeviceVolume = func(float32) int { return 0 }
	rawSetInputDeviceVolume = func(string, float32) int { return 0 }

	t.Cleanup(func() {
		rawRegisterVolumeChangeListener = oldRegisterVolumeChangeListener
		rawClearVolumeChangeListeners = oldClearVolumeChangeListeners
		rawRegisterAudioHardwareListener = oldRegisterAudioHardwareListener
		rawUnregisterAudioHardwareListener = oldUnregisterAudioHardwareListener
		rawCopyDefaultInputDeviceID = oldCopyDefaultInputDeviceID
		rawGetDefaultInputDeviceVolume = oldGetDefaultInputDeviceVolume
		rawGetInputDeviceVolume = oldGetInputDeviceVolume
		rawGetDefaultInputDeviceMute = oldGetDefaultInputDeviceMute
		rawGetInputDeviceMute = oldGetInputDeviceMute
		rawSetDefaultInputDeviceVolume = oldSetDefaultInputDeviceVolume
		rawSetInputDeviceVolume = oldSetInputDeviceVolume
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

func TestHandleRawVolumeChangeCallbackDelegatesToHandler(t *testing.T) {
	setupTestGlobals(t)

	state.deviceStates["selected-device"] = true

	var calls []levelSetCall
	systemInputLevelSetter = func(deviceID string, volume float32) error {
		calls = append(calls, levelSetCall{deviceID: deviceID, volume: volume})
		return nil
	}

	handleRawVolumeChangeCallback("selected-device", 0.20, 0)

	expected := []levelSetCall{{deviceID: "selected-device", volume: targetVolumeLevel}}
	if !reflect.DeepEqual(calls, expected) {
		t.Fatalf("unexpected setter calls: got %#v want %#v", calls, expected)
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
	systemInputLevelSetter = func(deviceID string, volume float32) error {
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

	var cleared int
	rawClearVolumeChangeListeners = func() int {
		cleared++
		return 0
	}

	var registered []string
	rawRegisterVolumeChangeListener = func(deviceID string) int {
		registered = append(registered, deviceID)
		if deviceID == "b" {
			return -2
		}
		return 0
	}

	err := syncVolumeChangeListeners([]string{"b", "a", "b"})
	if err == nil || err.Error() != "failed to register live listener for device 'Beta Mic': failed to register volume listener" {
		t.Fatalf("unexpected sync error: %v", err)
	}

	if cleared != 1 {
		t.Fatalf("expected listeners to be cleared once, got %d", cleared)
	}

	expectedRegistered := []string{"a", "b"}
	if !reflect.DeepEqual(registered, expectedRegistered) {
		t.Fatalf("unexpected registration order: got %#v want %#v", registered, expectedRegistered)
	}
}

func TestSyncVolumeChangeListenersReturnsClearError(t *testing.T) {
	setupDarwinCoreAudioHooks(t)

	rawClearVolumeChangeListeners = func() int { return 1 }

	if err := syncVolumeChangeListeners([]string{"a"}); err == nil || err.Error() != "failed to unregister volume change listeners" {
		t.Fatalf("unexpected sync error: %v", err)
	}
}

func TestStopVolumeChangeListenersReturnsClearError(t *testing.T) {
	setupDarwinCoreAudioHooks(t)

	rawClearVolumeChangeListeners = func() int { return 1 }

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
		{result: 7, want: "unknown error registering audio hardware listener: 7"},
	}

	for _, tc := range cases {
		rawRegisterAudioHardwareListener = func() int { return tc.result }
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

	rawUnregisterAudioHardwareListener = func() int { return 1 }

	if err := stopAudioHardwareListener(); err == nil || err.Error() != "failed to unregister audio hardware listener" {
		t.Fatalf("unexpected stop error: %v", err)
	}
}

func TestGetSystemInputLevelRoutesAndClamps(t *testing.T) {
	setupDarwinCoreAudioHooks(t)

	rawGetDefaultInputDeviceVolume = func() float32 { return 1.4 }
	rawGetDefaultInputDeviceMute = func() int { return 0 }

	defaultLevel, err := getSystemInputLevel("")
	if err != nil {
		t.Fatalf("unexpected default input level error: %v", err)
	}
	if defaultLevel != 100 {
		t.Fatalf("expected clamped default input level, got %d", defaultLevel)
	}

	var gotDeviceID string
	rawGetInputDeviceVolume = func(deviceID string) float32 {
		gotDeviceID = deviceID
		return 0.42
	}
	rawGetInputDeviceMute = func(string) int { return 1 }

	level, err := getSystemInputLevel("device-1")
	if err != nil {
		t.Fatalf("unexpected device input level error: %v", err)
	}
	if gotDeviceID != "device-1" {
		t.Fatalf("expected device-specific getter call, got %q", gotDeviceID)
	}
	if level != 0 {
		t.Fatalf("expected muted device to report 0, got %d", level)
	}
}

func TestGetSystemInputLevelReturnsErrorWhenVolumeUnavailable(t *testing.T) {
	setupDarwinCoreAudioHooks(t)

	rawGetInputDeviceVolume = func(string) float32 { return -1 }

	if _, err := getSystemInputLevel("device-1"); err == nil || err.Error() != "failed to get input device volume (device may not support volume control)" {
		t.Fatalf("unexpected get level error: %v", err)
	}
}

func TestSetSystemInputLevelClampsAndRoutes(t *testing.T) {
	setupDarwinCoreAudioHooks(t)

	var defaultVolume float32
	rawSetDefaultInputDeviceVolume = func(volume float32) int {
		defaultVolume = volume
		return 0
	}

	if err := setSystemInputLevel("", 1.7); err != nil {
		t.Fatalf("unexpected default set error: %v", err)
	}
	if defaultVolume != 1.0 {
		t.Fatalf("expected default volume to be clamped to 1.0, got %f", defaultVolume)
	}

	var deviceID string
	var deviceVolume float32
	rawSetInputDeviceVolume = func(id string, volume float32) int {
		deviceID = id
		deviceVolume = volume
		return 0
	}

	if err := setSystemInputLevel("device-1", -0.5); err != nil {
		t.Fatalf("unexpected device set error: %v", err)
	}
	if deviceID != "device-1" {
		t.Fatalf("expected device-specific setter call, got %q", deviceID)
	}
	if deviceVolume != 0.0 {
		t.Fatalf("expected device volume to be clamped to 0.0, got %f", deviceVolume)
	}
}

func TestSetSystemInputLevelErrorMapping(t *testing.T) {
	setupDarwinCoreAudioHooks(t)

	cases := []struct {
		result int
		want   string
	}{
		{result: -1, want: "failed to get device"},
		{result: -2, want: "device doesn't support volume control"},
		{result: -3, want: "failed to set volume"},
		{result: 9, want: "unknown error setting volume: 9"},
	}

	for _, tc := range cases {
		rawSetInputDeviceVolume = func(string, float32) int { return tc.result }
		err := setSystemInputLevel("device-1", 0.5)
		if err == nil || err.Error() != tc.want {
			t.Fatalf("unexpected set error for result %d: got %v want %q", tc.result, err, tc.want)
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
	deviceID, err := getDefaultInputDeviceID()
	if err != nil {
		t.Skipf("unable to query default input device on this machine: %v", err)
	}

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

func TestDefaultInputDeviceQueries(t *testing.T) {
	deviceID, err := getDefaultInputDeviceID()
	if err != nil {
		t.Skipf("unable to query default input device on this machine: %v", err)
	}

	if deviceID == "" {
		t.Fatalf("expected a non-empty default input device ID")
	}

	if _, err := getSystemInputLevel(""); err != nil {
		t.Skipf("unable to query default input level on this machine: %v", err)
	}
}
