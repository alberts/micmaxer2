package main

import (
	"reflect"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type levelSetCall struct {
	deviceID string
	volume   float32
}

const (
	legacyBuiltInMicID = "4275696c74496e4d6963726f70686f6e65446576696365"
	builtInMicUID      = "BuiltInMicrophoneDevice"
)

type fakeTrayApp struct {
	runCalls   int
	onReady    func()
	onExit     func()
	icon       []byte
	title      string
	tooltip    string
	separators int
	menuItems  []*fakeTrayMenuItem
	quitCalls  atomic.Int32
}

func (f *fakeTrayApp) Run(onReady func(), onExit func()) {
	f.runCalls++
	f.onReady = onReady
	f.onExit = onExit
}

func (f *fakeTrayApp) SetIcon(iconBytes []byte) {
	f.icon = append([]byte(nil), iconBytes...)
}

func (f *fakeTrayApp) SetTitle(title string) {
	f.title = title
}

func (f *fakeTrayApp) SetTooltip(tooltip string) {
	f.tooltip = tooltip
}

func (f *fakeTrayApp) AddMenuItem(title string, tooltip string) trayMenuItem {
	item := newFakeTrayMenuItem(title, tooltip)
	f.menuItems = append(f.menuItems, item)
	return item
}

func (f *fakeTrayApp) AddSeparator() {
	f.separators++
}

func (f *fakeTrayApp) Quit() {
	f.quitCalls.Add(1)
}

type fakeTrayMenuItem struct {
	title     string
	tooltip   string
	hidden    bool
	disabled  bool
	clickedCh chan struct{}
	subItems  []*fakeTrayMenuItem
}

func newFakeTrayMenuItem(title string, tooltip string) *fakeTrayMenuItem {
	return &fakeTrayMenuItem{
		title:     title,
		tooltip:   tooltip,
		clickedCh: make(chan struct{}, 8),
	}
}

func (f *fakeTrayMenuItem) AddSubMenuItem(title string, tooltip string) trayMenuItem {
	item := newFakeTrayMenuItem(title, tooltip)
	f.subItems = append(f.subItems, item)
	return item
}

func (f *fakeTrayMenuItem) SetTitle(title string) {
	f.title = title
}

func (f *fakeTrayMenuItem) Hide() {
	f.hidden = true
}

func (f *fakeTrayMenuItem) Show() {
	f.hidden = false
}

func (f *fakeTrayMenuItem) Disable() {
	f.disabled = true
}

func (f *fakeTrayMenuItem) Clicked() <-chan struct{} {
	return f.clickedCh
}

func (f *fakeTrayMenuItem) click() {
	f.clickedCh <- struct{}{}
}

func (f *fakeTrayMenuItem) closeClicks() {
	close(f.clickedCh)
}

type fakePeriodicTicker struct {
	ch        chan time.Time
	stoppedCh chan struct{}
	stopOnce  sync.Once
	stopCount int
	mu        sync.Mutex
}

func newFakePeriodicTicker() *fakePeriodicTicker {
	return &fakePeriodicTicker{
		ch:        make(chan time.Time, 8),
		stoppedCh: make(chan struct{}),
	}
}

func (f *fakePeriodicTicker) C() <-chan time.Time {
	return f.ch
}

func (f *fakePeriodicTicker) Stop() {
	f.mu.Lock()
	f.stopCount++
	f.mu.Unlock()
	f.stopOnce.Do(func() {
		close(f.stoppedCh)
	})
}

func (f *fakePeriodicTicker) stoppedCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.stopCount
}

func setupTestGlobals(t *testing.T) {
	t.Helper()

	oldState := state
	oldDeviceScanner := systemDeviceScanner
	oldInputLevelGetter := systemInputLevelGetter
	oldEnsureInputMaxed := systemEnsureInputMaxed
	oldCheckedDevicesSaver := systemCheckedDevicesSaver
	oldCheckedDevicesLoader := systemCheckedDevicesLoader
	oldVolumeChangeListenersSync := systemVolumeChangeListenersSync
	oldVolumeChangeListenersStop := systemVolumeChangeListenersStop
	oldAudioHardwareListenerStart := systemAudioHardwareListenerStart
	oldAudioHardwareListenerStop := systemAudioHardwareListenerStop
	oldCaptureDeviceScanner := systemCaptureDeviceScanner
	oldSystemTray := systemTray
	oldTrayIconLoader := trayIconLoader
	oldPeriodicTickerFactory := periodicTickerFactory
	oldPeriodicEnforcerStarter := periodicEnforcerStarter
	oldAsyncRunner := asyncRunner
	oldVolumeResetVerificationDelay := volumeResetVerificationDelay

	state = newAudioState()
	systemDeviceScanner = func() ([]audioInputDevice, error) { return nil, nil }
	systemInputLevelGetter = func(string) (int, error) { return 50, nil }
	systemEnsureInputMaxed = func(string, float32) error { return nil }
	systemCheckedDevicesSaver = func([]string) {}
	systemCheckedDevicesLoader = func() ([]string, error) { return nil, nil }
	systemVolumeChangeListenersSync = func() error { return nil }
	systemVolumeChangeListenersStop = func() error { return nil }
	systemAudioHardwareListenerStart = func() error { return nil }
	systemAudioHardwareListenerStop = func() error { return nil }
	systemCaptureDeviceScanner = func() ([]audioInputDevice, error) { return nil, nil }
	systemTray = &fakeTrayApp{}
	trayIconLoader = func() ([]byte, error) { return []byte("icon"), nil }
	periodicTickerFactory = func(time.Duration) periodicTicker { return newFakePeriodicTicker() }
	periodicEnforcerStarter = func() {}
	asyncRunner = func(fn func()) { fn() }
	volumeResetVerificationDelay = 0

	t.Cleanup(func() {
		state = oldState
		systemDeviceScanner = oldDeviceScanner
		systemInputLevelGetter = oldInputLevelGetter
		systemEnsureInputMaxed = oldEnsureInputMaxed
		systemCheckedDevicesSaver = oldCheckedDevicesSaver
		systemCheckedDevicesLoader = oldCheckedDevicesLoader
		systemVolumeChangeListenersSync = oldVolumeChangeListenersSync
		systemVolumeChangeListenersStop = oldVolumeChangeListenersStop
		systemAudioHardwareListenerStart = oldAudioHardwareListenerStart
		systemAudioHardwareListenerStop = oldAudioHardwareListenerStop
		systemCaptureDeviceScanner = oldCaptureDeviceScanner
		systemTray = oldSystemTray
		trayIconLoader = oldTrayIconLoader
		periodicTickerFactory = oldPeriodicTickerFactory
		periodicEnforcerStarter = oldPeriodicEnforcerStarter
		asyncRunner = oldAsyncRunner
		volumeResetVerificationDelay = oldVolumeResetVerificationDelay
	})
}

func waitForCondition(t *testing.T, description string, condition func() bool) {
	t.Helper()

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if condition() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}

	t.Fatalf("timed out waiting for %s", description)
}

func TestMainStartsServicesAndRunsTray(t *testing.T) {
	setupTestGlobals(t)

	tray := &fakeTrayApp{}
	systemTray = tray

	systemDeviceScanner = func() ([]audioInputDevice, error) {
		return []audioInputDevice{{ID: "selected", Name: "Selected Mic", IsDefault: true}}, nil
	}
	systemCheckedDevicesLoader = func() ([]string, error) {
		return []string{"selected"}, nil
	}

	var setCalls []levelSetCall
	systemEnsureInputMaxed = func(deviceID string, volume float32) error {
		setCalls = append(setCalls, levelSetCall{deviceID: deviceID, volume: volume})
		return nil
	}

	var syncedIDs []string
	systemVolumeChangeListenersSync = func() error {
		syncedIDs = selectedConnectedDeviceIDs()
		return nil
	}

	var hardwareStartCalls int
	systemAudioHardwareListenerStart = func() error {
		hardwareStartCalls++
		return nil
	}

	var periodicStartCalls int
	periodicEnforcerStarter = func() {
		periodicStartCalls++
	}

	main()

	if !state.deviceStates["selected"] {
		t.Fatalf("expected selected device state to be restored during startup")
	}

	expectedSetCalls := []levelSetCall{
		{deviceID: "selected", volume: targetVolumeLevel},
		{deviceID: "selected", volume: targetVolumeLevel},
	}
	if !reflect.DeepEqual(setCalls, expectedSetCalls) {
		t.Fatalf("unexpected startup setter calls: got %#v want %#v", setCalls, expectedSetCalls)
	}

	expectedSyncedIDs := []string{"selected"}
	if !reflect.DeepEqual(syncedIDs, expectedSyncedIDs) {
		t.Fatalf("unexpected synced device IDs: got %#v want %#v", syncedIDs, expectedSyncedIDs)
	}

	if hardwareStartCalls != 1 {
		t.Fatalf("expected audio hardware listener to start once, got %d", hardwareStartCalls)
	}

	if periodicStartCalls != 1 {
		t.Fatalf("expected periodic enforcer to start once, got %d", periodicStartCalls)
	}

	if tray.runCalls != 1 {
		t.Fatalf("expected tray Run to be called once, got %d", tray.runCalls)
	}
}

func TestMainContinuesWhenStartupListenersFail(t *testing.T) {
	setupTestGlobals(t)

	tray := &fakeTrayApp{}
	systemTray = tray

	systemVolumeChangeListenersSync = func() error {
		return assertError("listener boom")
	}
	systemAudioHardwareListenerStart = func() error {
		return assertError("hardware boom")
	}

	var periodicStartCalls int
	periodicEnforcerStarter = func() {
		periodicStartCalls++
	}

	main()

	if periodicStartCalls != 1 {
		t.Fatalf("expected periodic enforcer to still start, got %d", periodicStartCalls)
	}

	if tray.runCalls != 1 {
		t.Fatalf("expected tray Run to still be called once, got %d", tray.runCalls)
	}
}

func TestOnReadyBuildsTrayMenuAndHandlesQuitClick(t *testing.T) {
	setupTestGlobals(t)

	tray := &fakeTrayApp{}
	systemTray = tray
	trayIconLoader = func() ([]byte, error) { return []byte{1, 2, 3}, nil }
	systemDeviceScanner = func() ([]audioInputDevice, error) {
		return []audioInputDevice{{ID: "device-1", Name: "USB Mic", IsDefault: true}}, nil
	}

	onReady()

	if !reflect.DeepEqual(tray.icon, []byte{1, 2, 3}) {
		t.Fatalf("unexpected tray icon bytes: %#v", tray.icon)
	}

	if tray.title != "" {
		t.Fatalf("unexpected tray title: %q", tray.title)
	}

	if tray.tooltip != "MicMaxer — no mics selected" {
		t.Fatalf("unexpected tray tooltip: %q", tray.tooltip)
	}

	if tray.separators != 1 {
		t.Fatalf("expected one separator, got %d", tray.separators)
	}

	expectedMenuItems := maxDeviceMenuSlots + 2
	if len(tray.menuItems) != expectedMenuItems {
		t.Fatalf("expected %d top-level menu items, got %d", expectedMenuItems, len(tray.menuItems))
	}

	emptyItem := tray.menuItems[0]
	if !emptyItem.disabled {
		t.Fatalf("expected empty-state menu item to be disabled")
	}

	if !emptyItem.hidden {
		t.Fatalf("expected empty-state menu item to be hidden when a device is present")
	}

	deviceItem, ok := state.deviceMenuItems["device-1"].(*fakeTrayMenuItem)
	if !ok {
		t.Fatalf("expected fake tray menu item for connected device")
	}

	if deviceItem.title != "   USB Mic" {
		t.Fatalf("unexpected device menu title: %q", deviceItem.title)
	}

	if deviceItem != tray.menuItems[1] {
		t.Fatalf("expected first visible device to occupy the first top-level slot")
	}

	quitItem := tray.menuItems[len(tray.menuItems)-1]
	quitItem.click()
	quitItem.closeClicks()
	waitForCondition(t, "tray quit handler", func() bool {
		return tray.quitCalls.Load() == 1
	})
}

func TestScanSystemAudioInputDevicesSortsCopy(t *testing.T) {
	setupTestGlobals(t)

	source := []audioInputDevice{
		{ID: "2", Name: "Zulu", IsDefault: false, SupportsVolumeControl: true},
		{ID: builtInMicUID, Name: "Bravo", IsDefault: true, SupportsVolumeControl: true},
		{ID: "3", Name: "Alpha", IsDefault: false, SupportsVolumeControl: false},
	}
	systemCaptureDeviceScanner = func() ([]audioInputDevice, error) {
		return source, nil
	}

	got, err := scanSystemAudioInputDevices()
	if err != nil {
		t.Fatalf("scanSystemAudioInputDevices returned error: %v", err)
	}

	expected := []audioInputDevice{
		{ID: builtInMicUID, Name: "Bravo", IsDefault: true, SupportsVolumeControl: true},
		{ID: "3", Name: "Alpha", IsDefault: false, SupportsVolumeControl: false},
		{ID: "2", Name: "Zulu", IsDefault: false, SupportsVolumeControl: true},
	}
	if !reflect.DeepEqual(got, expected) {
		t.Fatalf("unexpected sorted devices: got %#v want %#v", got, expected)
	}

	got[0].Name = "Changed"
	if source[1].Name != "Bravo" {
		t.Fatalf("expected scanSystemAudioInputDevices to return a copy, source was mutated: %#v", source)
	}
}

func TestNormalizeLegacyDeviceID(t *testing.T) {
	if got := normalizeLegacyDeviceID(legacyBuiltInMicID); got != builtInMicUID {
		t.Fatalf("expected legacy malgo ID to normalize to Core Audio UID, got %q", got)
	}

	if got := normalizeLegacyDeviceID("not-hex"); got != "not-hex" {
		t.Fatalf("expected non-hex device ID to pass through, got %q", got)
	}
}

func TestSyncDeviceMenuAddsUpdatesAndHidesItems(t *testing.T) {
	setupTestGlobals(t)

	emptyItem := newFakeTrayMenuItem("No audio input devices detected", "")
	state.emptyDeviceMenuItem = emptyItem
	slotOne := newFakeTrayMenuItem("", "Click to toggle")
	slotTwo := newFakeTrayMenuItem("", "Click to toggle")
	slotThree := newFakeTrayMenuItem("", "Click to toggle")
	state.deviceMenuSlots = []trayMenuItem{slotOne, slotTwo, slotThree}
	state.audioInputDevices = []audioInputDevice{
		{ID: "one", Name: "One Mic", IsDefault: true, SupportsVolumeControl: true},
		{ID: "two", Name: "Two Mic", IsDefault: false, SupportsVolumeControl: true},
	}
	state.deviceStates["one"] = true

	syncDeviceMenu()

	if len(state.deviceMenuItems) != 2 {
		t.Fatalf("expected two tracked menu items, got %d", len(state.deviceMenuItems))
	}

	oneItem := state.deviceMenuItems["one"].(*fakeTrayMenuItem)
	if oneItem != slotOne {
		t.Fatalf("expected first device to use first slot")
	}
	if oneItem.title != "✓ One Mic" {
		t.Fatalf("unexpected first device title: %q", oneItem.title)
	}

	twoItem := state.deviceMenuItems["two"].(*fakeTrayMenuItem)
	if twoItem != slotTwo {
		t.Fatalf("expected second device to use second slot")
	}
	if twoItem.title != "   Two Mic" {
		t.Fatalf("unexpected second device title: %q", twoItem.title)
	}

	if !emptyItem.hidden {
		t.Fatalf("expected empty-state item to be hidden while devices exist")
	}

	state.audioInputDevices = []audioInputDevice{
		{ID: "two", Name: "Two Mic Renamed", IsDefault: true},
	}
	syncDeviceMenu()

	if !slotTwo.hidden {
		t.Fatalf("expected unused slot to be hidden after device removal")
	}

	renamedItem := state.deviceMenuItems["two"].(*fakeTrayMenuItem)
	if renamedItem != slotOne {
		t.Fatalf("expected remaining device to move into the first slot")
	}
	if renamedItem.title != "   Two Mic Renamed" {
		t.Fatalf("expected device title update, got %q", renamedItem.title)
	}

	state.audioInputDevices = nil
	syncDeviceMenu()

	if emptyItem.hidden {
		t.Fatalf("expected empty-state item to be shown when no devices exist")
	}

	if !slotOne.hidden || !slotTwo.hidden || !slotThree.hidden {
		t.Fatalf("expected all device slots to be hidden when no devices exist")
	}
}

func TestHandleDeviceMenuClicksProcessesClicks(t *testing.T) {
	setupTestGlobals(t)

	state.audioInputDevices = []audioInputDevice{{ID: "mic-1", Name: "USB Mic", IsDefault: true, SupportsVolumeControl: true}}
	item := newFakeTrayMenuItem("USB Mic", "Click to toggle")
	state.deviceMenuItems["mic-1"] = item

	done := make(chan struct{})
	go func() {
		handleDeviceMenuClicks(item)
		close(done)
	}()

	item.click()
	item.closeClicks()

	waitForCondition(t, "menu click handler shutdown", func() bool {
		select {
		case <-done:
			return true
		default:
			return false
		}
	})

	if !state.deviceStates["mic-1"] {
		t.Fatalf("expected menu click to toggle device on")
	}
}

func TestToggleDeviceStateUpdatesMenuAndSelection(t *testing.T) {
	setupTestGlobals(t)

	state.audioInputDevices = []audioInputDevice{{ID: "mic-1", Name: "USB Mic", IsDefault: true, SupportsVolumeControl: true}}
	item := newFakeTrayMenuItem("USB Mic", "Click to toggle")

	var saved [][]string
	systemCheckedDevicesSaver = func(deviceIDs []string) {
		saved = append(saved, append([]string(nil), deviceIDs...))
	}

	var synced [][]string
	systemVolumeChangeListenersSync = func() error {
		synced = append(synced, selectedConnectedDeviceIDs())
		return nil
	}

	var setCalls []levelSetCall
	systemEnsureInputMaxed = func(deviceID string, volume float32) error {
		setCalls = append(setCalls, levelSetCall{deviceID: deviceID, volume: volume})
		return nil
	}

	toggleDeviceState("mic-1", item)

	if !state.deviceStates["mic-1"] {
		t.Fatalf("expected device to be enabled after first toggle")
	}

	if item.title != "✓ USB Mic" {
		t.Fatalf("unexpected enabled menu title: %q", item.title)
	}

	toggleDeviceState("mic-1", item)

	if state.deviceStates["mic-1"] {
		t.Fatalf("expected device to be disabled after second toggle")
	}

	if item.title != "   USB Mic" {
		t.Fatalf("unexpected disabled menu title: %q", item.title)
	}

	expectedSaved := [][]string{{"mic-1"}, nil}
	if !reflect.DeepEqual(saved, expectedSaved) {
		t.Fatalf("unexpected saved state snapshots: got %#v want %#v", saved, expectedSaved)
	}

	expectedSynced := [][]string{{"mic-1"}, {}}
	if !reflect.DeepEqual(synced, expectedSynced) {
		t.Fatalf("unexpected synced state snapshots: got %#v want %#v", synced, expectedSynced)
	}

	expectedSetCalls := []levelSetCall{{deviceID: "mic-1", volume: targetVolumeLevel}}
	if !reflect.DeepEqual(setCalls, expectedSetCalls) {
		t.Fatalf("unexpected setter calls: got %#v want %#v", setCalls, expectedSetCalls)
	}
}

func TestLoadAndApplyDeviceStatesPreservesDisconnectedSelections(t *testing.T) {
	setupTestGlobals(t)

	state.audioInputDevices = []audioInputDevice{
		{ID: builtInMicUID, Name: "USB Mic", IsDefault: true},
	}

	systemCheckedDevicesLoader = func() ([]string, error) {
		return []string{"missing", legacyBuiltInMicID}, nil
	}

	var calls []levelSetCall
	systemEnsureInputMaxed = func(deviceID string, volume float32) error {
		calls = append(calls, levelSetCall{deviceID: deviceID, volume: volume})
		return nil
	}

	loadAndApplyDeviceStates()

	if !state.deviceStates[builtInMicUID] {
		t.Fatalf("expected connected device to remain selected")
	}

	if !state.deviceStates["missing"] {
		t.Fatalf("expected disconnected device to remain selected for future reconnects")
	}

	expectedCalls := []levelSetCall{{deviceID: builtInMicUID, volume: targetVolumeLevel}}
	if !reflect.DeepEqual(calls, expectedCalls) {
		t.Fatalf("unexpected setter calls: got %#v want %#v", calls, expectedCalls)
	}
}

func TestEnforceVolumeSettingsOnlyAppliesToConnectedCheckedDevices(t *testing.T) {
	setupTestGlobals(t)

	state.audioInputDevices = []audioInputDevice{
		{ID: "one", Name: "One Mic"},
		{ID: "two", Name: "Two Mic"},
	}
	state.deviceStates["one"] = true
	state.deviceStates["missing"] = true
	state.deviceStates["two"] = false

	var calls []levelSetCall
	systemEnsureInputMaxed = func(deviceID string, volume float32) error {
		calls = append(calls, levelSetCall{deviceID: deviceID, volume: volume})
		return nil
	}

	enforceVolumeSettings("test")

	expectedCalls := []levelSetCall{{deviceID: "one", volume: targetVolumeLevel}}
	if !reflect.DeepEqual(calls, expectedCalls) {
		t.Fatalf("unexpected setter calls: got %#v want %#v", calls, expectedCalls)
	}
}

func TestHandleVolumeChangeEventResetsSelectedDevice(t *testing.T) {
	setupTestGlobals(t)

	state.deviceStates["selected-device"] = true

	var calls []levelSetCall
	systemEnsureInputMaxed = func(deviceID string, volume float32) error {
		calls = append(calls, levelSetCall{deviceID: deviceID, volume: volume})
		return nil
	}

	handleVolumeChangeEvent("selected-device", 0.42, false)

	expectedCalls := []levelSetCall{{deviceID: "selected-device", volume: targetVolumeLevel}}
	if !reflect.DeepEqual(calls, expectedCalls) {
		t.Fatalf("unexpected setter calls: got %#v want %#v", calls, expectedCalls)
	}
}

func TestHandleVolumeChangeEventRunsFollowUpResetWhenStillLow(t *testing.T) {
	setupTestGlobals(t)

	state.deviceStates["selected-device"] = true
	volumeResetVerificationDelay = time.Millisecond

	systemInputLevelGetter = func(string) (int, error) {
		return 42, nil
	}

	var calls []levelSetCall
	systemEnsureInputMaxed = func(deviceID string, volume float32) error {
		calls = append(calls, levelSetCall{deviceID: deviceID, volume: volume})
		return nil
	}

	handleVolumeChangeEvent("selected-device", 0.42, false)

	waitForCondition(t, "follow-up volume reset", func() bool {
		return len(calls) == 2
	})

	expectedCalls := []levelSetCall{
		{deviceID: "selected-device", volume: targetVolumeLevel},
		{deviceID: "selected-device", volume: targetVolumeLevel},
	}
	if !reflect.DeepEqual(calls, expectedCalls) {
		t.Fatalf("unexpected setter calls: got %#v want %#v", calls, expectedCalls)
	}
}

func TestHandleVolumeChangeEventIgnoresUnselectedDevice(t *testing.T) {
	setupTestGlobals(t)

	state.deviceStates["other-device"] = true

	var calls []levelSetCall
	systemEnsureInputMaxed = func(deviceID string, volume float32) error {
		calls = append(calls, levelSetCall{deviceID: deviceID, volume: volume})
		return nil
	}

	handleVolumeChangeEvent("unselected-device", 0.42, false)

	if len(calls) != 0 {
		t.Fatalf("expected no reset when device is not selected, got %#v", calls)
	}
}

func TestHandleVolumeChangeEventUnmutesMutedDevice(t *testing.T) {
	setupTestGlobals(t)

	state.deviceStates["selected-device"] = true

	var calls []levelSetCall
	systemEnsureInputMaxed = func(deviceID string, volume float32) error {
		calls = append(calls, levelSetCall{deviceID: deviceID, volume: volume})
		return nil
	}

	handleVolumeChangeEvent("selected-device", 0.10, true)

	expectedCalls := []levelSetCall{{deviceID: "selected-device", volume: targetVolumeLevel}}
	if !reflect.DeepEqual(calls, expectedCalls) {
		t.Fatalf("expected muted device to be restored, got %#v", calls)
	}
}

func TestRefreshAudioInputDevicesUpdatesSnapshot(t *testing.T) {
	setupTestGlobals(t)

	expectedDevices := []audioInputDevice{
		{ID: "alpha", Name: "Alpha Mic", IsDefault: true},
		{ID: "beta", Name: "Beta Mic", IsDefault: false},
	}
	systemDeviceScanner = func() ([]audioInputDevice, error) {
		return expectedDevices, nil
	}

	if err := refreshAudioInputDevices(); err != nil {
		t.Fatalf("refreshAudioInputDevices returned error: %v", err)
	}

	if !reflect.DeepEqual(state.audioInputDevices, expectedDevices) {
		t.Fatalf("unexpected device snapshot: got %#v want %#v", state.audioInputDevices, expectedDevices)
	}
}

func TestStartPeriodicVolumeEnforcerRunsMaintenanceAndStops(t *testing.T) {
	setupTestGlobals(t)

	ticker := newFakePeriodicTicker()
	periodicTickerFactory = func(time.Duration) periodicTicker {
		return ticker
	}

	systemDeviceScanner = func() ([]audioInputDevice, error) {
		return []audioInputDevice{
			{ID: "selected", Name: "Selected Mic", IsDefault: true},
			{ID: "other", Name: "Other Mic", IsDefault: false},
		}, nil
	}
	state.deviceStates["selected"] = true

	syncedIDsCh := make(chan []string, 1)
	systemVolumeChangeListenersSync = func() error {
		syncedIDsCh <- selectedConnectedDeviceIDs()
		return nil
	}

	setCallsCh := make(chan levelSetCall, 1)
	systemEnsureInputMaxed = func(deviceID string, volume float32) error {
		setCallsCh <- levelSetCall{deviceID: deviceID, volume: volume}
		return nil
	}

	startPeriodicVolumeEnforcer()
	ticker.ch <- time.Now()

	waitForCondition(t, "periodic maintenance execution", func() bool {
		return len(setCallsCh) == 1
	})

	state.mu.RLock()
	cancel := state.enforcerCancel
	state.mu.RUnlock()
	if cancel == nil {
		t.Fatalf("expected enforcer cancel function to be stored")
	}

	cancel()

	waitForCondition(t, "periodic ticker stop", func() bool {
		select {
		case <-ticker.stoppedCh:
			return true
		default:
			return false
		}
	})

	syncedIDs := <-syncedIDsCh
	expectedSyncedIDs := []string{"selected"}
	if !reflect.DeepEqual(syncedIDs, expectedSyncedIDs) {
		t.Fatalf("unexpected synced device IDs: got %#v want %#v", syncedIDs, expectedSyncedIDs)
	}

	setCalls := []levelSetCall{<-setCallsCh}
	expectedSetCalls := []levelSetCall{{deviceID: "selected", volume: targetVolumeLevel}}
	if !reflect.DeepEqual(setCalls, expectedSetCalls) {
		t.Fatalf("unexpected setter calls: got %#v want %#v", setCalls, expectedSetCalls)
	}
}

func TestStartPeriodicVolumeEnforcerReplacesExistingRunner(t *testing.T) {
	setupTestGlobals(t)

	firstTicker := newFakePeriodicTicker()
	secondTicker := newFakePeriodicTicker()
	tickers := []*fakePeriodicTicker{firstTicker, secondTicker}
	createdTickers := make(chan struct{}, 2)
	periodicTickerFactory = func(time.Duration) periodicTicker {
		ticker := tickers[0]
		tickers = tickers[1:]
		createdTickers <- struct{}{}
		return ticker
	}

	startPeriodicVolumeEnforcer()
	waitForCondition(t, "first ticker creation", func() bool {
		return len(createdTickers) >= 1
	})
	startPeriodicVolumeEnforcer()

	waitForCondition(t, "first periodic ticker stop", func() bool {
		select {
		case <-firstTicker.stoppedCh:
			return true
		default:
			return false
		}
	})

	if firstTicker.stoppedCount() != 1 {
		t.Fatalf("expected first ticker to stop once, got %d", firstTicker.stoppedCount())
	}

	state.mu.RLock()
	cancel := state.enforcerCancel
	state.mu.RUnlock()
	if cancel == nil {
		t.Fatalf("expected replacement enforcer cancel function to be stored")
	}

	cancel()

	waitForCondition(t, "second periodic ticker stop", func() bool {
		select {
		case <-secondTicker.stoppedCh:
			return true
		default:
			return false
		}
	})
}

func TestReconcileSyncsListenersAndReappliesVolume(t *testing.T) {
	setupTestGlobals(t)

	systemDeviceScanner = func() ([]audioInputDevice, error) {
		return []audioInputDevice{
			{ID: "selected", Name: "Selected Mic", IsDefault: true},
			{ID: "unselected", Name: "Unselected Mic", IsDefault: false},
		}, nil
	}
	state.deviceStates["selected"] = true
	state.deviceStates["missing"] = true

	var syncedIDs []string
	systemVolumeChangeListenersSync = func() error {
		syncedIDs = selectedConnectedDeviceIDs()
		return nil
	}

	var calls []levelSetCall
	systemEnsureInputMaxed = func(deviceID string, volume float32) error {
		calls = append(calls, levelSetCall{deviceID: deviceID, volume: volume})
		return nil
	}

	reconcile("Periodic maintenance")

	expectedSyncedIDs := []string{"selected"}
	if !reflect.DeepEqual(syncedIDs, expectedSyncedIDs) {
		t.Fatalf("unexpected synced device IDs: got %#v want %#v", syncedIDs, expectedSyncedIDs)
	}

	expectedCalls := []levelSetCall{{deviceID: "selected", volume: targetVolumeLevel}}
	if !reflect.DeepEqual(calls, expectedCalls) {
		t.Fatalf("unexpected setter calls: got %#v want %#v", calls, expectedCalls)
	}
}

func TestReconcileContinuesAfterErrors(t *testing.T) {
	setupTestGlobals(t)

	state.audioInputDevices = []audioInputDevice{{ID: "selected", Name: "Selected Mic", IsDefault: true}}
	state.deviceStates["selected"] = true
	systemDeviceScanner = func() ([]audioInputDevice, error) {
		return nil, assertError("scan boom")
	}
	systemVolumeChangeListenersSync = func() error {
		return assertError("listener boom")
	}

	var calls []levelSetCall
	systemEnsureInputMaxed = func(deviceID string, volume float32) error {
		calls = append(calls, levelSetCall{deviceID: deviceID, volume: volume})
		return nil
	}

	reconcile("Periodic maintenance")

	expectedCalls := []levelSetCall{{deviceID: "selected", volume: targetVolumeLevel}}
	if !reflect.DeepEqual(calls, expectedCalls) {
		t.Fatalf("unexpected setter calls after errors: got %#v want %#v", calls, expectedCalls)
	}
}

func TestSaveDeviceStatesSavesSortedCheckedDevices(t *testing.T) {
	setupTestGlobals(t)

	state.deviceStates["b"] = true
	state.deviceStates["a"] = true
	state.deviceStates["c"] = false

	var saved []string
	systemCheckedDevicesSaver = func(deviceIDs []string) {
		saved = append([]string(nil), deviceIDs...)
	}

	saveDeviceStates()

	expected := []string{"a", "b"}
	if !reflect.DeepEqual(saved, expected) {
		t.Fatalf("unexpected saved device IDs: got %#v want %#v", saved, expected)
	}
}

func TestGetDeviceMenuTitle(t *testing.T) {
	controllable := audioInputDevice{Name: "Mic", SupportsVolumeControl: true}
	fixedGain := audioInputDevice{Name: "Headset", SupportsVolumeControl: false}

	if got := getDeviceMenuTitle(controllable, true); got != "✓ Mic" {
		t.Fatalf("unexpected enabled title: %q", got)
	}

	if got := getDeviceMenuTitle(controllable, false); got != "   Mic" {
		t.Fatalf("unexpected disabled title: %q", got)
	}

	if got := getDeviceMenuTitle(fixedGain, true); got != "✓ Headset (fixed gain)" {
		t.Fatalf("unexpected fixed-gain title: %q", got)
	}
}

func TestSortAudioInputDevices(t *testing.T) {
	devices := []audioInputDevice{
		{ID: "2", Name: "Zulu", IsDefault: false},
		{ID: "3", Name: "Alpha", IsDefault: false},
		{ID: "1", Name: "Bravo", IsDefault: true},
	}

	sortAudioInputDevices(devices)

	expected := []audioInputDevice{
		{ID: "1", Name: "Bravo", IsDefault: true},
		{ID: "3", Name: "Alpha", IsDefault: false},
		{ID: "2", Name: "Zulu", IsDefault: false},
	}
	if !reflect.DeepEqual(devices, expected) {
		t.Fatalf("unexpected device order: got %#v want %#v", devices, expected)
	}
}

func TestAudioInputDevicesEqual(t *testing.T) {
	left := []audioInputDevice{{ID: "a", Name: "Alpha", IsDefault: true}}
	right := []audioInputDevice{{ID: "a", Name: "Alpha", IsDefault: true}}
	if !audioInputDevicesEqual(left, right) {
		t.Fatalf("expected identical device lists to compare equal")
	}

	right = []audioInputDevice{{ID: "b", Name: "Beta", IsDefault: true}}
	if audioInputDevicesEqual(left, right) {
		t.Fatalf("expected different device lists to compare different")
	}
}

func TestDeviceNameByID(t *testing.T) {
	setupTestGlobals(t)

	state.audioInputDevices = []audioInputDevice{
		{ID: "known", Name: "Known Mic"},
	}

	if got := deviceNameByID("known"); got != "Known Mic" {
		t.Fatalf("unexpected connected device name: %q", got)
	}

	if got := deviceNameByID("missing"); got != "missing" {
		t.Fatalf("expected fallback to device ID, got %q", got)
	}
}

func TestHandleAudioHardwareChangeEventSyncsListenersAndEnforces(t *testing.T) {
	setupTestGlobals(t)

	systemDeviceScanner = func() ([]audioInputDevice, error) {
		return []audioInputDevice{
			{ID: "selected", Name: "Selected Mic", IsDefault: true},
			{ID: "unselected", Name: "Unselected Mic", IsDefault: false},
		}, nil
	}
	state.deviceStates["selected"] = true

	var syncedIDs []string
	systemVolumeChangeListenersSync = func() error {
		syncedIDs = selectedConnectedDeviceIDs()
		return nil
	}

	var calls []levelSetCall
	systemEnsureInputMaxed = func(deviceID string, volume float32) error {
		calls = append(calls, levelSetCall{deviceID: deviceID, volume: volume})
		return nil
	}

	handleAudioHardwareChangeEvent()

	expectedSyncedIDs := []string{"selected"}
	if !reflect.DeepEqual(syncedIDs, expectedSyncedIDs) {
		t.Fatalf("unexpected synced device IDs: got %#v want %#v", syncedIDs, expectedSyncedIDs)
	}

	expectedCalls := []levelSetCall{{deviceID: "selected", volume: targetVolumeLevel}}
	if !reflect.DeepEqual(calls, expectedCalls) {
		t.Fatalf("unexpected setter calls: got %#v want %#v", calls, expectedCalls)
	}
}

func TestHandleAudioHardwareChangeEventContinuesAfterErrors(t *testing.T) {
	setupTestGlobals(t)

	state.audioInputDevices = []audioInputDevice{{ID: "selected", Name: "Selected Mic", IsDefault: true}}
	state.deviceStates["selected"] = true
	systemDeviceScanner = func() ([]audioInputDevice, error) {
		return nil, assertError("scan boom")
	}
	systemVolumeChangeListenersSync = func() error {
		return assertError("listener boom")
	}

	var calls []levelSetCall
	systemEnsureInputMaxed = func(deviceID string, volume float32) error {
		calls = append(calls, levelSetCall{deviceID: deviceID, volume: volume})
		return nil
	}

	handleAudioHardwareChangeEvent()

	expectedCalls := []levelSetCall{{deviceID: "selected", volume: targetVolumeLevel}}
	if !reflect.DeepEqual(calls, expectedCalls) {
		t.Fatalf("unexpected setter calls after hardware event errors: got %#v want %#v", calls, expectedCalls)
	}
}

func TestApplyTargetVolumeToDeviceSetsVolumeEvenIfReadFails(t *testing.T) {
	setupTestGlobals(t)

	systemInputLevelGetter = func(string) (int, error) {
		return 0, assertError("boom")
	}

	var calls []levelSetCall
	systemEnsureInputMaxed = func(deviceID string, volume float32) error {
		calls = append(calls, levelSetCall{deviceID: deviceID, volume: volume})
		return nil
	}

	applyTargetVolumeToDevice("device-id", "Device Name", "test")

	expectedCalls := []levelSetCall{{deviceID: "device-id", volume: targetVolumeLevel}}
	if !reflect.DeepEqual(calls, expectedCalls) {
		t.Fatalf("unexpected setter calls: got %#v want %#v", calls, expectedCalls)
	}
}

func TestUniqueSortedStrings(t *testing.T) {
	values := []string{"b", "a", "b", "c", "a"}
	expected := []string{"a", "b", "c"}

	if got := uniqueSortedStrings(values); !reflect.DeepEqual(got, expected) {
		t.Fatalf("unexpected unique values: got %#v want %#v", got, expected)
	}
}

func TestSelectedConnectedDeviceIDsReturnsSortedConnectedSelections(t *testing.T) {
	setupTestGlobals(t)

	state.audioInputDevices = []audioInputDevice{
		{ID: "b", Name: "B"},
		{ID: "a", Name: "A"},
	}
	state.deviceStates["b"] = true
	state.deviceStates["a"] = true
	state.deviceStates["missing"] = true

	expected := []string{"a", "b"}
	if got := selectedConnectedDeviceIDs(); !reflect.DeepEqual(got, expected) {
		t.Fatalf("unexpected selected connected device IDs: got %#v want %#v", got, expected)
	}
}

func TestSyncSelectedVolumeChangeListenersUsesSelectedConnectedDevices(t *testing.T) {
	setupTestGlobals(t)

	state.audioInputDevices = []audioInputDevice{
		{ID: "b", Name: "B"},
		{ID: "a", Name: "A"},
		{ID: "c", Name: "C"},
	}
	state.deviceStates["b"] = true
	state.deviceStates["a"] = true
	state.deviceStates["missing"] = true

	var syncedIDs []string
	systemVolumeChangeListenersSync = func() error {
		syncedIDs = selectedConnectedDeviceIDs()
		return nil
	}

	if err := systemVolumeChangeListenersSync(); err != nil {
		t.Fatalf("systemVolumeChangeListenersSync returned error: %v", err)
	}

	expected := []string{"a", "b"}
	if !reflect.DeepEqual(syncedIDs, expected) {
		t.Fatalf("unexpected synced device IDs: got %#v want %#v", syncedIDs, expected)
	}
}

func TestOnExitStopsBackgroundWork(t *testing.T) {
	setupTestGlobals(t)

	var canceled bool
	state.enforcerCancel = func() {
		canceled = true
	}

	var hardwareStopCount int
	systemAudioHardwareListenerStop = func() error {
		hardwareStopCount++
		return nil
	}

	var volumeStopCount int
	systemVolumeChangeListenersStop = func() error {
		volumeStopCount++
		return nil
	}

	onExit()

	if !canceled {
		t.Fatalf("expected enforcer cancel function to be called")
	}

	if hardwareStopCount != 1 {
		t.Fatalf("expected audio hardware listener stop once, got %d", hardwareStopCount)
	}

	if volumeStopCount != 1 {
		t.Fatalf("expected volume listener stop once, got %d", volumeStopCount)
	}
}

type assertError string

func (e assertError) Error() string {
	return string(e)
}
