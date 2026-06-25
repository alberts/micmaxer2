package main

import (
	"context"
	"embed"
	"encoding/hex"
	"fmt"
	"log"
	"os"
	"sort"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/getlantern/systray"
)

//go:embed assets/icon.png
var iconData embed.FS

const (
	volumeEnforcerInterval = 15 * time.Second
	volumeResetDelay       = 0 * time.Second
	targetVolumeLevel      = float32(1.0)
	maxDeviceMenuSlots     = 16
)

var volumeResetVerificationDelay = 1 * time.Second

type audioInputDevice struct {
	ID                    string
	Name                  string
	IsDefault             bool
	SupportsVolumeControl bool
}

type audioState struct {
	mu                  sync.RWMutex
	audioInputDevices   []audioInputDevice
	deviceStates        map[string]bool
	deviceMenuSlots     []trayMenuItem
	emptyDeviceMenuItem trayMenuItem
	deviceMenuItems     map[string]trayMenuItem
	enforcerCancel      context.CancelFunc
}

type trayApp interface {
	Run(onReady func(), onExit func())
	SetIcon(iconBytes []byte)
	SetTitle(title string)
	SetTooltip(tooltip string)
	AddMenuItem(title string, tooltip string) trayMenuItem
	AddSeparator()
	Quit()
}

type trayMenuItem interface {
	AddSubMenuItem(title string, tooltip string) trayMenuItem
	SetTitle(title string)
	Hide()
	Show()
	Disable()
	Clicked() <-chan struct{}
}

type systrayApp struct{}

func (systrayApp) Run(onReady func(), onExit func()) {
	systray.Run(onReady, onExit)
}

func (systrayApp) SetIcon(iconBytes []byte) {
	systray.SetTemplateIcon(iconBytes, iconBytes)
}

func (systrayApp) SetTitle(title string) {
	systray.SetTitle(title)
}

func (systrayApp) SetTooltip(tooltip string) {
	systray.SetTooltip(tooltip)
}

func (systrayApp) AddMenuItem(title string, tooltip string) trayMenuItem {
	return systrayMenuItem{item: systray.AddMenuItem(title, tooltip)}
}

func (systrayApp) AddSeparator() {
	systray.AddSeparator()
}

func (systrayApp) Quit() {
	systray.Quit()
}

type systrayMenuItem struct {
	item *systray.MenuItem
}

func (s systrayMenuItem) AddSubMenuItem(title string, tooltip string) trayMenuItem {
	return systrayMenuItem{item: s.item.AddSubMenuItem(title, tooltip)}
}

func (s systrayMenuItem) SetTitle(title string) {
	s.item.SetTitle(title)
}

func (s systrayMenuItem) Hide() {
	s.item.Hide()
}

func (s systrayMenuItem) Show() {
	s.item.Show()
}

func (s systrayMenuItem) Disable() {
	s.item.Disable()
}

func (s systrayMenuItem) Clicked() <-chan struct{} {
	return s.item.ClickedCh
}

type periodicTicker interface {
	C() <-chan time.Time
	Stop()
}

type realPeriodicTicker struct {
	ticker *time.Ticker
}

func (r realPeriodicTicker) C() <-chan time.Time {
	return r.ticker.C
}

func (r realPeriodicTicker) Stop() {
	r.ticker.Stop()
}

func newAudioState() *audioState {
	return &audioState{
		deviceStates:    make(map[string]bool),
		deviceMenuItems: make(map[string]trayMenuItem),
	}
}

var state = newAudioState()

var reconcileMu sync.Mutex

var (
	systemDeviceScanner             = scanSystemAudioInputDevices
	systemInputLevelGetter          = getSystemInputLevel
	systemEnsureInputMaxed          = ensureSystemInputMaxed
	systemCheckedDevicesSaver       = saveCheckedDevices
	systemCheckedDevicesLoader      = loadCheckedDevices
	systemVolumeChangeListenersSync = syncSelectedVolumeChangeListeners
	systemVolumeChangeListenersStop = stopVolumeChangeListeners
	systemAudioHardwareListenerStart = startAudioHardwareListener
	systemAudioHardwareListenerStop  = stopAudioHardwareListener
	systemCaptureDeviceScanner      = listSystemAudioInputDevices
	systemTray                trayApp = systrayApp{}
	trayIconLoader                    = func() ([]byte, error) { return iconData.ReadFile("assets/icon.png") }
	periodicTickerFactory             = func(interval time.Duration) periodicTicker {
		return realPeriodicTicker{ticker: time.NewTicker(interval)}
	}
	periodicEnforcerStarter = startPeriodicVolumeEnforcer
	asyncRunner             = func(fn func()) { go fn() }
)

func main() {
	initTraceLogging()

	for _, arg := range os.Args[1:] {
		if arg == "-diag" {
			runDiag()
			return
		}
	}

	traceEvent("startup pid=%d", os.Getpid())

	if err := refreshAudioInputDevices(); err != nil {
		log.Printf("Error scanning audio input devices: %v", err)
	}

	loadAndApplyDeviceStates()
	reconcile("Startup")

	if err := systemAudioHardwareListenerStart(); err != nil {
		log.Printf("Error starting audio hardware listener: %v", err)
		log.Println("Device topology changes will be handled by periodic refresh only")
	} else {
		log.Println("Audio hardware listener is active")
	}

	periodicEnforcerStarter()
	systemTray.Run(onReady, onExit)
}

func onReady() {
	tray := systemTray

	iconBytes, err := trayIconLoader()
	if err != nil {
		log.Printf("Error loading icon: %v", err)
		panic(err)
	}

	tray.SetIcon(iconBytes)
	tray.SetTitle("")
	updateTrayStatus()

	state.mu.Lock()
	state.emptyDeviceMenuItem = tray.AddMenuItem("No audio input devices detected", "")
	state.emptyDeviceMenuItem.Disable()
	state.deviceMenuSlots = make([]trayMenuItem, 0, maxDeviceMenuSlots)
	for i := 0; i < maxDeviceMenuSlots; i++ {
		item := tray.AddMenuItem("", "Click to toggle")
		item.Hide()
		state.deviceMenuSlots = append(state.deviceMenuSlots, item)
		go handleDeviceMenuClicks(item)
	}
	state.mu.Unlock()

	if err := refreshAudioInputDevices(); err != nil {
		log.Printf("Error refreshing audio input devices for menu: %v", err)
	}

	tray.AddSeparator()
	mQuit := tray.AddMenuItem("Quit", "Quit the application")

	go func() {
		for range mQuit.Clicked() {
			tray.Quit()
		}
	}()
}

func onExit() {
	state.mu.Lock()
	cancel := state.enforcerCancel
	state.enforcerCancel = nil
	state.mu.Unlock()

	if cancel != nil {
		cancel()
	}

	if err := systemAudioHardwareListenerStop(); err != nil {
		log.Printf("Error stopping audio hardware listener: %v", err)
	}

	if err := systemVolumeChangeListenersStop(); err != nil {
		log.Printf("Error stopping volume change listener: %v", err)
	}

	log.Println("MicMaxer exited")
}

func reconcile(reason string) {
	reconcileMu.Lock()
	defer reconcileMu.Unlock()

	traceEvent("reconcile reason=%q monitored=%v", reason, selectedMonitoredDeviceIDs())

	if err := refreshAudioInputDevices(); err != nil {
		log.Printf("%s: error refreshing audio devices: %v", reason, err)
	}

	if err := systemVolumeChangeListenersSync(); err != nil {
		log.Printf("%s: error synchronizing live volume listeners: %v", reason, err)
		if reason == "Startup" {
			log.Println("Some live volume change events may be missed; periodic maintenance will still reapply settings")
		}
	} else if reason == "Startup" {
		log.Println("Live volume listeners are active")
	}

	enforceVolumeSettings(reason)
	updateTrayStatus()
}

func getDeviceMenuTitle(device audioInputDevice, enabled bool) string {
	prefix := "   "
	if enabled {
		prefix = "✓ "
	}

	title := prefix + device.Name
	if enabled && !device.SupportsVolumeControl {
		title += " (fixed gain)"
	}
	return title
}

func getAudioInputLevel(deviceID string) (int, error) {
	return systemInputLevelGetter(deviceID)
}

func ensureInputMaxed(deviceID string) error {
	return systemEnsureInputMaxed(deviceID, targetVolumeLevel)
}

func scanSystemAudioInputDevices() ([]audioInputDevice, error) {
	devices, err := systemCaptureDeviceScanner()
	if err != nil {
		return nil, err
	}

	devices = append([]audioInputDevice(nil), devices...)
	sortAudioInputDevices(devices)
	return devices, nil
}

func sortAudioInputDevices(devices []audioInputDevice) {
	sort.SliceStable(devices, func(i, j int) bool {
		if devices[i].IsDefault != devices[j].IsDefault {
			return devices[i].IsDefault
		}
		if devices[i].Name != devices[j].Name {
			return devices[i].Name < devices[j].Name
		}
		return devices[i].ID < devices[j].ID
	})
}

func normalizeLegacyDeviceID(deviceID string) string {
	decoded, err := hex.DecodeString(deviceID)
	if err != nil || len(decoded) == 0 || !utf8.Valid(decoded) {
		return deviceID
	}

	normalizedID := string(decoded)
	for _, r := range normalizedID {
		if !unicode.IsPrint(r) {
			return deviceID
		}
	}

	return normalizedID
}

func refreshAudioInputDevices() error {
	devices, err := systemDeviceScanner()
	if err != nil {
		return err
	}

	state.mu.Lock()
	changed := !audioInputDevicesEqual(state.audioInputDevices, devices)
	state.audioInputDevices = append([]audioInputDevice(nil), devices...)
	state.mu.Unlock()

	if changed {
		logAudioInputDevices(devices)
	}

	syncDeviceMenu()
	return nil
}

func audioInputDevicesEqual(left, right []audioInputDevice) bool {
	if len(left) != len(right) {
		return false
	}

	for i := range left {
		if left[i] != right[i] {
			return false
		}
	}

	return true
}

func logAudioInputDevices(devices []audioInputDevice) {
	log.Println("=== Audio Input Devices ===")
	log.Printf("Found %d audio input device(s):", len(devices))

	for i, device := range devices {
		log.Printf("  Device %d:", i+1)
		log.Printf("    Name: %s", device.Name)
		log.Printf("    ID: %s", device.ID)
		log.Printf("    Is Default: %v", device.IsDefault)
		log.Printf("    Supports Volume Control: %v", device.SupportsVolumeControl)
	}

	if len(devices) == 0 {
		log.Println("  No audio input devices found")
	}

	log.Println("==========================")
}

func syncDeviceMenu() {
	state.mu.Lock()
	defer state.mu.Unlock()

	if len(state.deviceMenuSlots) == 0 || state.emptyDeviceMenuItem == nil {
		return
	}

	for _, device := range state.audioInputDevices {
		if _, exists := state.deviceStates[device.ID]; !exists {
			state.deviceStates[device.ID] = false
		}
	}

	for _, item := range state.deviceMenuSlots {
		item.Hide()
	}

	displayedDevices := state.audioInputDevices
	if len(displayedDevices) > len(state.deviceMenuSlots) {
		log.Printf("Showing only the first %d of %d audio input devices in the tray menu",
			len(state.deviceMenuSlots), len(displayedDevices))
		displayedDevices = displayedDevices[:len(state.deviceMenuSlots)]
	}

	state.deviceMenuItems = make(map[string]trayMenuItem, len(displayedDevices))
	for index, device := range displayedDevices {
		title := getDeviceMenuTitle(device, state.deviceStates[device.ID])
		item := state.deviceMenuSlots[index]
		item.SetTitle(title)
		item.Show()
		state.deviceMenuItems[device.ID] = item
	}

	if len(displayedDevices) == 0 {
		state.emptyDeviceMenuItem.Show()
	} else {
		state.emptyDeviceMenuItem.Hide()
	}
}

func handleDeviceMenuClicks(item trayMenuItem) {
	for range item.Clicked() {
		deviceID, exists := deviceIDByMenuItem(item)
		if !exists {
			continue
		}
		toggleDeviceState(deviceID, item)
	}
}

func deviceIDByMenuItem(item trayMenuItem) (string, bool) {
	state.mu.RLock()
	defer state.mu.RUnlock()

	for deviceID, mappedItem := range state.deviceMenuItems {
		if mappedItem == item {
			return deviceID, true
		}
	}

	return "", false
}

func toggleDeviceState(deviceID string, item trayMenuItem) {
	state.mu.Lock()
	currentState := state.deviceStates[deviceID]
	newState := !currentState
	state.deviceStates[deviceID] = newState
	state.mu.Unlock()

	device, _ := connectedDeviceByID(deviceID)
	item.SetTitle(getDeviceMenuTitle(device, newState))
	log.Printf("Device '%s' toggled to: %v", deviceDisplayName(device, deviceID), newState)

	saveDeviceStates()

	if newState {
		applyTargetVolumeToDevice(deviceID, deviceDisplayName(device, deviceID), "User selection")
	}

	if err := systemVolumeChangeListenersSync(); err != nil {
		log.Printf("Error synchronizing live listeners after toggling device '%s': %v",
			deviceDisplayName(device, deviceID), err)
	}
	updateTrayStatus()
}

func deviceDisplayName(device audioInputDevice, deviceID string) string {
	if device.ID != "" {
		return device.Name
	}
	return deviceNameByID(deviceID)
}

func deviceNameByID(deviceID string) string {
	state.mu.RLock()
	defer state.mu.RUnlock()

	for _, device := range state.audioInputDevices {
		if device.ID == deviceID {
			return device.Name
		}
	}

	return deviceID
}

func loadAndApplyDeviceStates() {
	savedDeviceIDs, err := systemCheckedDevicesLoader()
	if err != nil {
		log.Printf("Error loading saved device preferences: %v", err)
		return
	}

	if len(savedDeviceIDs) == 0 {
		log.Println("No saved device preferences found")
		return
	}

	log.Printf("Loaded %d saved device preference(s)", len(savedDeviceIDs))

	normalizedDeviceIDs := make([]string, 0, len(savedDeviceIDs))
	for _, deviceID := range savedDeviceIDs {
		normalizedDeviceIDs = append(normalizedDeviceIDs, normalizeLegacyDeviceID(deviceID))
	}

	uniqueDeviceIDs := uniqueSortedStrings(normalizedDeviceIDs)

	state.mu.Lock()
	for _, deviceID := range uniqueDeviceIDs {
		state.deviceStates[deviceID] = true
	}
	state.mu.Unlock()

	syncDeviceMenu()

	for _, deviceID := range uniqueDeviceIDs {
		device, exists := connectedDeviceByID(deviceID)
		if !exists {
			log.Printf("Restored checked state for disconnected device '%s'; it will be maxed when it becomes available", deviceID)
			continue
		}

		log.Printf("Restored checked state for device '%s'", device.Name)
		applyTargetVolumeToDevice(deviceID, device.Name, "Startup restore")
	}
}

func saveDeviceStates() {
	state.mu.RLock()
	checkedDeviceIDs := make([]string, 0, len(state.deviceStates))
	for deviceID, checked := range state.deviceStates {
		if checked {
			checkedDeviceIDs = append(checkedDeviceIDs, deviceID)
		}
	}
	state.mu.RUnlock()

	sort.Strings(checkedDeviceIDs)
	systemCheckedDevicesSaver(checkedDeviceIDs)
	log.Printf("Saved %d checked device(s) to preferences", len(checkedDeviceIDs))
}

func startPeriodicVolumeEnforcer() {
	ctx, cancel := context.WithCancel(context.Background())

	state.mu.Lock()
	if state.enforcerCancel != nil {
		state.enforcerCancel()
	}
	state.enforcerCancel = cancel
	state.mu.Unlock()

	go func() {
		ticker := periodicTickerFactory(volumeEnforcerInterval)
		defer ticker.Stop()

		log.Printf("Started periodic maintenance - will refresh devices and reapply settings every %v", volumeEnforcerInterval)

		for {
			select {
			case <-ctx.Done():
				log.Println("Stopping periodic maintenance")
				return
			case <-ticker.C():
				reconcile("Periodic maintenance")
			}
		}
	}()
}

func enforceVolumeSettings(source string) {
	state.mu.RLock()
	checkedDevices := make([]audioInputDevice, 0, len(state.audioInputDevices))
	for _, device := range state.audioInputDevices {
		if state.deviceStates[device.ID] {
			checkedDevices = append(checkedDevices, device)
		}
	}
	state.mu.RUnlock()

	for _, device := range checkedDevices {
		applyTargetVolumeToDevice(device.ID, device.Name, source)
	}
}

func connectedDeviceByID(deviceID string) (audioInputDevice, bool) {
	state.mu.RLock()
	defer state.mu.RUnlock()

	for _, device := range state.audioInputDevices {
		if device.ID == deviceID {
			return device, true
		}
	}

	return audioInputDevice{}, false
}

func isDeviceSelected(deviceID string) bool {
	state.mu.RLock()
	defer state.mu.RUnlock()
	return state.deviceStates[deviceID]
}

func selectedConnectedDeviceIDs() []string {
	state.mu.RLock()
	defer state.mu.RUnlock()

	deviceIDs := make([]string, 0, len(state.audioInputDevices))
	for _, device := range state.audioInputDevices {
		if state.deviceStates[device.ID] {
			deviceIDs = append(deviceIDs, device.ID)
		}
	}

	sort.Strings(deviceIDs)
	return deviceIDs
}

func selectedMonitoredDeviceIDs() []string {
	state.mu.RLock()
	defer state.mu.RUnlock()

	deviceIDs := make([]string, 0, len(state.audioInputDevices))
	for _, device := range state.audioInputDevices {
		if state.deviceStates[device.ID] && device.SupportsVolumeControl {
			deviceIDs = append(deviceIDs, device.ID)
		}
	}

	sort.Strings(deviceIDs)
	return deviceIDs
}

func syncSelectedVolumeChangeListeners() error {
	return syncVolumeChangeListeners(selectedMonitoredDeviceIDs())
}

func handleVolumeChangeEvent(deviceID string, volume float32, isMuted bool) {
	deviceName := deviceNameByID(deviceID)
	volumePercent := int(volume * 100)
	if volume < 0 {
		volumePercent = -1
	}

	traceEvent("volume_event device=%q name=%q vol=%d%% muted=%v selected=%v needs_reset=%v",
		deviceID, deviceName, volumePercent, isMuted, isDeviceSelected(deviceID),
		isMuted || volume < targetVolumeLevel)

	if !isDeviceSelected(deviceID) {
		return
	}

	if isMuted {
		log.Printf("[Volume Change Event] Device '%s' is muted - clearing mute and restoring max", deviceName)
	} else if volumePercent >= 0 {
		log.Printf("[Volume Change Event] Device '%s' input level changed to: %d%%", deviceName, volumePercent)
	}

	needsReset := isMuted || volume < targetVolumeLevel
	if !needsReset {
		return
	}

	log.Printf("[Volume Change Event] Detected change on monitored device '%s' - restoring max", deviceName)
	if volumeResetDelay > 0 {
		time.Sleep(volumeResetDelay)
	}

	if err := ensureInputMaxed(deviceID); err != nil {
		log.Printf("[Volume Change Event] Error restoring device '%s': %v", deviceName, err)
	} else {
		log.Printf("[Volume Change Event] Successfully restored device '%s'", deviceName)
	}

	go verifyVolumeResetAfterDelay(deviceID, deviceName)
}

func verifyVolumeResetAfterDelay(deviceID string, deviceName string) {
	if volumeResetVerificationDelay <= 0 {
		return
	}

	time.Sleep(volumeResetVerificationDelay)

	if !isDeviceSelected(deviceID) {
		return
	}

	level, err := getAudioInputLevel(deviceID)
	if err == nil && level >= int(targetVolumeLevel*100) {
		return
	}

	if err != nil {
		log.Printf("[Volume Change Event] Could not verify reset for device '%s': %v", deviceName, err)
	} else {
		log.Printf("[Volume Change Event] Device '%s' is still at %d%% after reset - applying follow-up reset", deviceName, level)
	}

	if err := ensureInputMaxed(deviceID); err != nil {
		log.Printf("[Volume Change Event] Follow-up reset failed for device '%s': %v", deviceName, err)
	} else {
		log.Printf("[Volume Change Event] Follow-up reset succeeded for device '%s'", deviceName)
	}
}

func handleAudioHardwareChangeEvent() {
	log.Println("[Audio Hardware Event] Detected device topology or default input change")
	reconcile("[Audio Hardware Event]")
}

func applyTargetVolumeToDevice(deviceID string, deviceName string, source string) {
	if level, err := getAudioInputLevel(deviceID); err != nil {
		log.Printf("%s: error getting audio level for device '%s': %v", source, deviceName, err)
	} else {
		log.Printf("%s: audio input level for device '%s': %d%%", source, deviceName, level)
	}

	if err := ensureInputMaxed(deviceID); err != nil {
		log.Printf("%s: error ensuring max input for device '%s': %v", source, deviceName, err)
	} else {
		log.Printf("%s: successfully maxed input for device '%s'", source, deviceName)
	}
}

func updateTrayStatus() {
	state.mu.RLock()
	defer state.mu.RUnlock()

	selected := 0
	uncontrollable := 0
	for _, device := range state.audioInputDevices {
		if !state.deviceStates[device.ID] {
			continue
		}
		selected++
		if !device.SupportsVolumeControl {
			uncontrollable++
		}
	}

	tooltip := "MicMaxer"
	switch {
	case selected == 0:
		tooltip = "MicMaxer — no mics selected"
	case uncontrollable > 0:
		tooltip = fmt.Sprintf("MicMaxer — %d selected, %d without software gain control", selected, uncontrollable)
	default:
		tooltip = fmt.Sprintf("MicMaxer — %d mic(s) locked at max", selected)
	}

	systemTray.SetTooltip(tooltip)
}

func uniqueSortedStrings(values []string) []string {
	seen := make(map[string]struct{}, len(values))
	unique := make([]string, 0, len(values))

	for _, value := range values {
		if _, exists := seen[value]; exists {
			continue
		}

		seen[value] = struct{}{}
		unique = append(unique, value)
	}

	sort.Strings(unique)
	return unique
}
