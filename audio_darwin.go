//go:build darwin
// +build darwin

package main

/*
#cgo LDFLAGS: -framework CoreAudio -framework Foundation
#include <CoreAudio/CoreAudio.h>
#include <CoreFoundation/CoreFoundation.h>
#include <pthread.h>
#include <stdio.h>
#include <stdlib.h>

extern void goVolumeChangeCallback(char* deviceUID, float volume, int muted);
extern void goAudioHardwareChangeCallback(void);

static pthread_mutex_t listenerMutex = PTHREAD_MUTEX_INITIALIZER;
static AudioDeviceID* monitoredInputDeviceIDs = NULL;
static size_t monitoredInputDeviceCount = 0;
static int hardwareListenerRegistered = 0;

static char* copyDeviceUID(AudioDeviceID deviceID);
static AudioDeviceID getAudioDeviceIDFromUID(const char* deviceUID);

static AudioDeviceID getDefaultInputDeviceObjectID() {
    AudioDeviceID deviceID;
    UInt32 size = sizeof(AudioDeviceID);

    AudioObjectPropertyAddress propertyAddress = {
        kAudioHardwarePropertyDefaultInputDevice,
        kAudioObjectPropertyScopeGlobal,
        kAudioObjectPropertyElementMain
    };

    OSStatus status = AudioObjectGetPropertyData(
        kAudioObjectSystemObject,
        &propertyAddress,
        0,
        NULL,
        &size,
        &deviceID
    );

    if (status != noErr || deviceID == kAudioDeviceUnknown) {
        return kAudioDeviceUnknown;
    }

    return deviceID;
}

static OSStatus volumeChangeListener(
    AudioObjectID inObjectID,
    UInt32 inNumberAddresses,
    const AudioObjectPropertyAddress inAddresses[],
    void *inClientData
) {
    Float32 volume = 0.0;
    UInt32 muted = 0;
    UInt32 size = sizeof(Float32);
    char* deviceUID = copyDeviceUID((AudioDeviceID)inObjectID);

    AudioObjectPropertyAddress volumeAddress = {
        kAudioDevicePropertyVolumeScalar,
        kAudioDevicePropertyScopeInput,
        kAudioObjectPropertyElementMain
    };

    AudioObjectPropertyAddress muteAddress = {
        kAudioDevicePropertyMute,
        kAudioDevicePropertyScopeInput,
        kAudioObjectPropertyElementMain
    };

    pthread_mutex_lock(&listenerMutex);

    OSStatus status = AudioObjectGetPropertyData(
        inObjectID,
        &volumeAddress,
        0,
        NULL,
        &size,
        &volume
    );

    size = sizeof(UInt32);
    AudioObjectGetPropertyData(
        inObjectID,
        &muteAddress,
        0,
        NULL,
        &size,
        &muted
    );

    pthread_mutex_unlock(&listenerMutex);

    if (status == noErr && deviceUID != NULL) {
        goVolumeChangeCallback(deviceUID, volume, muted ? 1 : 0);
    }

    if (deviceUID != NULL) {
        free(deviceUID);
    }

    return noErr;
}

static int addVolumeListeners(AudioDeviceID deviceID) {
    AudioObjectPropertyAddress volumeAddress = {
        kAudioDevicePropertyVolumeScalar,
        kAudioDevicePropertyScopeInput,
        kAudioObjectPropertyElementMain
    };

    OSStatus status = AudioObjectAddPropertyListener(
        deviceID,
        &volumeAddress,
        volumeChangeListener,
        NULL
    );

    if (status != noErr) {
        return -2;
    }

    AudioObjectPropertyAddress muteAddress = {
        kAudioDevicePropertyMute,
        kAudioDevicePropertyScopeInput,
        kAudioObjectPropertyElementMain
    };

    status = AudioObjectAddPropertyListener(
        deviceID,
        &muteAddress,
        volumeChangeListener,
        NULL
    );

    if (status != noErr) {
        AudioObjectRemovePropertyListener(
            deviceID,
            &volumeAddress,
            volumeChangeListener,
            NULL
        );
        return -3;
    }

    return 0;
}

static void removeVolumeListeners(AudioDeviceID deviceID) {
    AudioObjectPropertyAddress volumeAddress = {
        kAudioDevicePropertyVolumeScalar,
        kAudioDevicePropertyScopeInput,
        kAudioObjectPropertyElementMain
    };

    AudioObjectRemovePropertyListener(
        deviceID,
        &volumeAddress,
        volumeChangeListener,
        NULL
    );

    AudioObjectPropertyAddress muteAddress = {
        kAudioDevicePropertyMute,
        kAudioDevicePropertyScopeInput,
        kAudioObjectPropertyElementMain
    };

    AudioObjectRemovePropertyListener(
        deviceID,
        &muteAddress,
        volumeChangeListener,
        NULL
    );
}

static int hasMonitoredInputDevice(AudioDeviceID deviceID) {
    for (size_t i = 0; i < monitoredInputDeviceCount; i++) {
        if (monitoredInputDeviceIDs[i] == deviceID) {
            return 1;
        }
    }

    return 0;
}

static int appendMonitoredInputDevice(AudioDeviceID deviceID) {
    AudioDeviceID* resizedDevices = (AudioDeviceID*)realloc(
        monitoredInputDeviceIDs,
        (monitoredInputDeviceCount + 1) * sizeof(AudioDeviceID)
    );
    if (resizedDevices == NULL) {
        return -4;
    }

    monitoredInputDeviceIDs = resizedDevices;
    monitoredInputDeviceIDs[monitoredInputDeviceCount] = deviceID;
    monitoredInputDeviceCount++;
    return 0;
}

static void clearTrackedVolumeListenersLocked() {
    for (size_t i = 0; i < monitoredInputDeviceCount; i++) {
        removeVolumeListeners(monitoredInputDeviceIDs[i]);
    }

    free(monitoredInputDeviceIDs);
    monitoredInputDeviceIDs = NULL;
    monitoredInputDeviceCount = 0;
}

static int registerVolumeChangeListenerForDeviceUID(const char* deviceUID) {
    if (deviceUID == NULL) {
        return -1;
    }

    pthread_mutex_lock(&listenerMutex);

    AudioDeviceID deviceID = getAudioDeviceIDFromUID(deviceUID);
    if (deviceID == kAudioDeviceUnknown) {
        pthread_mutex_unlock(&listenerMutex);
        return -1;
    }

    if (hasMonitoredInputDevice(deviceID)) {
        pthread_mutex_unlock(&listenerMutex);
        return 0;
    }

    int result = addVolumeListeners(deviceID);
    if (result != 0) {
        pthread_mutex_unlock(&listenerMutex);
        return result;
    }

    result = appendMonitoredInputDevice(deviceID);
    if (result != 0) {
        removeVolumeListeners(deviceID);
    }

    pthread_mutex_unlock(&listenerMutex);
    return result;
}

static int unregisterAllVolumeChangeListeners() {
    pthread_mutex_lock(&listenerMutex);
    clearTrackedVolumeListenersLocked();
    pthread_mutex_unlock(&listenerMutex);
    return 0;
}

static OSStatus audioHardwareChangeListener(
    AudioObjectID inObjectID,
    UInt32 inNumberAddresses,
    const AudioObjectPropertyAddress inAddresses[],
    void *inClientData
) {
    goAudioHardwareChangeCallback();
    return noErr;
}

static int registerAudioHardwareListener() {
    pthread_mutex_lock(&listenerMutex);

    if (hardwareListenerRegistered) {
        pthread_mutex_unlock(&listenerMutex);
        return 0;
    }

    AudioObjectPropertyAddress devicesAddress = {
        kAudioHardwarePropertyDevices,
        kAudioObjectPropertyScopeGlobal,
        kAudioObjectPropertyElementMain
    };

    OSStatus status = AudioObjectAddPropertyListener(
        kAudioObjectSystemObject,
        &devicesAddress,
        audioHardwareChangeListener,
        NULL
    );

    if (status != noErr) {
        pthread_mutex_unlock(&listenerMutex);
        return -1;
    }

    AudioObjectPropertyAddress defaultDeviceAddress = {
        kAudioHardwarePropertyDefaultInputDevice,
        kAudioObjectPropertyScopeGlobal,
        kAudioObjectPropertyElementMain
    };

    status = AudioObjectAddPropertyListener(
        kAudioObjectSystemObject,
        &defaultDeviceAddress,
        audioHardwareChangeListener,
        NULL
    );

    if (status != noErr) {
        AudioObjectRemovePropertyListener(
            kAudioObjectSystemObject,
            &devicesAddress,
            audioHardwareChangeListener,
            NULL
        );
        pthread_mutex_unlock(&listenerMutex);
        return -2;
    }

    hardwareListenerRegistered = 1;
    pthread_mutex_unlock(&listenerMutex);
    return 0;
}

static int unregisterAudioHardwareListener() {
    pthread_mutex_lock(&listenerMutex);

    if (!hardwareListenerRegistered) {
        pthread_mutex_unlock(&listenerMutex);
        return 0;
    }

    AudioObjectPropertyAddress devicesAddress = {
        kAudioHardwarePropertyDevices,
        kAudioObjectPropertyScopeGlobal,
        kAudioObjectPropertyElementMain
    };

    AudioObjectRemovePropertyListener(
        kAudioObjectSystemObject,
        &devicesAddress,
        audioHardwareChangeListener,
        NULL
    );

    AudioObjectPropertyAddress defaultDeviceAddress = {
        kAudioHardwarePropertyDefaultInputDevice,
        kAudioObjectPropertyScopeGlobal,
        kAudioObjectPropertyElementMain
    };

    AudioObjectRemovePropertyListener(
        kAudioObjectSystemObject,
        &defaultDeviceAddress,
        audioHardwareChangeListener,
        NULL
    );

    hardwareListenerRegistered = 0;
    pthread_mutex_unlock(&listenerMutex);
    return 0;
}

static char* copyDeviceUID(AudioDeviceID deviceID) {
    if (deviceID == kAudioDeviceUnknown) {
        return NULL;
    }

    AudioObjectPropertyAddress propertyAddress = {
        kAudioDevicePropertyDeviceUID,
        kAudioObjectPropertyScopeGlobal,
        kAudioObjectPropertyElementMain
    };

    CFStringRef deviceUID = NULL;
    UInt32 size = sizeof(CFStringRef);
    OSStatus status = AudioObjectGetPropertyData(
        deviceID,
        &propertyAddress,
        0,
        NULL,
        &size,
        &deviceUID
    );

    if (status != noErr || deviceUID == NULL) {
        return NULL;
    }

    CFIndex length = CFStringGetLength(deviceUID);
    CFIndex maxSize = CFStringGetMaximumSizeForEncoding(length, kCFStringEncodingUTF8) + 1;
    char* buffer = (char*)malloc(maxSize);
    if (buffer == NULL) {
        CFRelease(deviceUID);
        return NULL;
    }

    if (!CFStringGetCString(deviceUID, buffer, maxSize, kCFStringEncodingUTF8)) {
        CFRelease(deviceUID);
        free(buffer);
        return NULL;
    }

    CFRelease(deviceUID);
    return buffer;
}

static char* copyDefaultInputDeviceUID() {
    return copyDeviceUID(getDefaultInputDeviceObjectID());
}

// Get AudioDeviceID from a device UID string
static AudioDeviceID getAudioDeviceIDFromUID(const char* deviceUID) {
    if (deviceUID == NULL) {
        return kAudioDeviceUnknown;
    }

    CFStringRef uidString = CFStringCreateWithCString(NULL, deviceUID, kCFStringEncodingUTF8);
    if (uidString == NULL) {
        return kAudioDeviceUnknown;
    }

    AudioObjectPropertyAddress propertyAddress = {
        kAudioHardwarePropertyDevices,
        kAudioObjectPropertyScopeGlobal,
        kAudioObjectPropertyElementMain
    };

    UInt32 dataSize = 0;
    OSStatus status = AudioObjectGetPropertyDataSize(
        kAudioObjectSystemObject,
        &propertyAddress,
        0,
        NULL,
        &dataSize
    );

    if (status != noErr) {
        CFRelease(uidString);
        return kAudioDeviceUnknown;
    }

    UInt32 deviceCount = dataSize / sizeof(AudioDeviceID);
    AudioDeviceID* devices = (AudioDeviceID*)malloc(dataSize);
    if (devices == NULL) {
        CFRelease(uidString);
        return kAudioDeviceUnknown;
    }

    status = AudioObjectGetPropertyData(
        kAudioObjectSystemObject,
        &propertyAddress,
        0,
        NULL,
        &dataSize,
        devices
    );

    if (status != noErr) {
        free(devices);
        CFRelease(uidString);
        return kAudioDeviceUnknown;
    }

    AudioDeviceID foundDevice = kAudioDeviceUnknown;

    for (UInt32 i = 0; i < deviceCount; i++) {
        propertyAddress.mSelector = kAudioDevicePropertyDeviceUID;
        propertyAddress.mScope = kAudioObjectPropertyScopeGlobal;

        CFStringRef deviceUIDStr = NULL;
        dataSize = sizeof(CFStringRef);
        status = AudioObjectGetPropertyData(
            devices[i],
            &propertyAddress,
            0,
            NULL,
            &dataSize,
            &deviceUIDStr
        );

        if (status == noErr && deviceUIDStr != NULL) {
            if (CFStringCompare(uidString, deviceUIDStr, 0) == kCFCompareEqualTo) {
                foundDevice = devices[i];
                CFRelease(deviceUIDStr);
                break;
            }
            CFRelease(deviceUIDStr);
        }
    }

    free(devices);
    CFRelease(uidString);
    return foundDevice;
}

static float getInputDeviceVolume(const char* deviceUID) {
    AudioDeviceID deviceID = getAudioDeviceIDFromUID(deviceUID);
    if (deviceID == kAudioDeviceUnknown) {
        return -1.0;
    }

    AudioObjectPropertyAddress propertyAddress = {
        kAudioDevicePropertyVolumeScalar,
        kAudioDevicePropertyScopeInput,
        kAudioObjectPropertyElementMain
    };

    Boolean hasProperty = AudioObjectHasProperty(deviceID, &propertyAddress);
    if (!hasProperty) {
        return -1.0;
    }

    Float32 volume = 0.0;
    UInt32 size = sizeof(Float32);
    OSStatus status = AudioObjectGetPropertyData(
        deviceID,
        &propertyAddress,
        0,
        NULL,
        &size,
        &volume
    );

    if (status != noErr) {
        return -1.0;
    }

    return volume;
}

static float getDefaultInputDeviceVolume() {
    AudioDeviceID deviceID = getDefaultInputDeviceObjectID();
    if (deviceID == kAudioDeviceUnknown) {
        return -1.0;
    }

    AudioObjectPropertyAddress propertyAddress = {
        kAudioDevicePropertyVolumeScalar,
        kAudioDevicePropertyScopeInput,
        kAudioObjectPropertyElementMain
    };

    Boolean hasProperty = AudioObjectHasProperty(deviceID, &propertyAddress);
    if (!hasProperty) {
        return -1.0;
    }

    Float32 volume = 0.0;
    UInt32 size = sizeof(Float32);
    OSStatus status = AudioObjectGetPropertyData(
        deviceID,
        &propertyAddress,
        0,
        NULL,
        &size,
        &volume
    );

    if (status != noErr) {
        return -1.0;
    }

    return volume;
}

static int getInputDeviceMute(const char* deviceUID) {
    AudioDeviceID deviceID = getAudioDeviceIDFromUID(deviceUID);
    if (deviceID == kAudioDeviceUnknown) {
        return -1;
    }

    AudioObjectPropertyAddress propertyAddress = {
        kAudioDevicePropertyMute,
        kAudioDevicePropertyScopeInput,
        kAudioObjectPropertyElementMain
    };

    Boolean hasProperty = AudioObjectHasProperty(deviceID, &propertyAddress);
    if (!hasProperty) {
        return -1;
    }

    UInt32 muted = 0;
    UInt32 size = sizeof(UInt32);
    OSStatus status = AudioObjectGetPropertyData(
        deviceID,
        &propertyAddress,
        0,
        NULL,
        &size,
        &muted
    );

    if (status != noErr) {
        return -1;
    }

    return muted ? 1 : 0;
}

static int getDefaultInputDeviceMute() {
    AudioDeviceID deviceID = getDefaultInputDeviceObjectID();
    if (deviceID == kAudioDeviceUnknown) {
        return -1;
    }

    AudioObjectPropertyAddress propertyAddress = {
        kAudioDevicePropertyMute,
        kAudioDevicePropertyScopeInput,
        kAudioObjectPropertyElementMain
    };

    Boolean hasProperty = AudioObjectHasProperty(deviceID, &propertyAddress);
    if (!hasProperty) {
        return -1;
    }

    UInt32 muted = 0;
    UInt32 size = sizeof(UInt32);
    OSStatus status = AudioObjectGetPropertyData(
        deviceID,
        &propertyAddress,
        0,
        NULL,
        &size,
        &muted
    );

    if (status != noErr) {
        return -1;
    }

    return muted ? 1 : 0;
}

static int setInputDeviceVolume(const char* deviceUID, float volume) {
    AudioDeviceID deviceID = getAudioDeviceIDFromUID(deviceUID);
    if (deviceID == kAudioDeviceUnknown) {
        return -1;
    }

    AudioObjectPropertyAddress propertyAddress = {
        kAudioDevicePropertyVolumeScalar,
        kAudioDevicePropertyScopeInput,
        kAudioObjectPropertyElementMain
    };

    Boolean hasProperty = AudioObjectHasProperty(deviceID, &propertyAddress);
    if (!hasProperty) {
        return -2;
    }

    Float32 volumeValue = volume;
    OSStatus status = AudioObjectSetPropertyData(
        deviceID,
        &propertyAddress,
        0,
        NULL,
        sizeof(Float32),
        &volumeValue
    );

    if (status != noErr) {
        return -3;
    }

    return 0;
}

static int setDefaultInputDeviceVolume(float volume) {
    AudioDeviceID deviceID = getDefaultInputDeviceObjectID();
    if (deviceID == kAudioDeviceUnknown) {
        return -1;
    }

    AudioObjectPropertyAddress propertyAddress = {
        kAudioDevicePropertyVolumeScalar,
        kAudioDevicePropertyScopeInput,
        kAudioObjectPropertyElementMain
    };

    Boolean hasProperty = AudioObjectHasProperty(deviceID, &propertyAddress);
    if (!hasProperty) {
        return -2;
    }

    Float32 volumeValue = volume;
    OSStatus status = AudioObjectSetPropertyData(
        deviceID,
        &propertyAddress,
        0,
        NULL,
        sizeof(Float32),
        &volumeValue
    );

    if (status != noErr) {
        return -3;
    }

    return 0;
}

static void saveCheckedDevices(const char** deviceIDs, int count) {
    CFStringRef appID = CFStringCreateWithCString(NULL, "com.micmaxer2.app", kCFStringEncodingUTF8);
    CFStringRef key = CFStringCreateWithCString(NULL, "CheckedAudioDevices", kCFStringEncodingUTF8);

    if (count == 0) {
        CFPreferencesSetAppValue(key, NULL, appID);
    } else {
        CFMutableArrayRef deviceArray = CFArrayCreateMutable(NULL, count, &kCFTypeArrayCallBacks);

        for (int i = 0; i < count; i++) {
            CFStringRef deviceID = CFStringCreateWithCString(NULL, deviceIDs[i], kCFStringEncodingUTF8);
            CFArrayAppendValue(deviceArray, deviceID);
            CFRelease(deviceID);
        }

        CFPreferencesSetAppValue(key, deviceArray, appID);
        CFRelease(deviceArray);
    }

    CFPreferencesAppSynchronize(appID);

    CFRelease(key);
    CFRelease(appID);
}

static int loadCheckedDevices(char*** deviceIDs) {
    CFStringRef appID = CFStringCreateWithCString(NULL, "com.micmaxer2.app", kCFStringEncodingUTF8);
    CFStringRef key = CFStringCreateWithCString(NULL, "CheckedAudioDevices", kCFStringEncodingUTF8);

    CFArrayRef deviceArray = (CFArrayRef)CFPreferencesCopyAppValue(key, appID);

    CFRelease(key);
    CFRelease(appID);

    if (deviceArray == NULL) {
        return 0;
    }

    if (CFGetTypeID(deviceArray) != CFArrayGetTypeID()) {
        CFRelease(deviceArray);
        return -1;
    }

    CFIndex count = CFArrayGetCount(deviceArray);
    if (count == 0) {
        CFRelease(deviceArray);
        return 0;
    }

    *deviceIDs = (char**)malloc(count * sizeof(char*));
    if (*deviceIDs == NULL) {
        CFRelease(deviceArray);
        return -1;
    }

    int validCount = 0;
    for (CFIndex i = 0; i < count; i++) {
        CFStringRef deviceID = (CFStringRef)CFArrayGetValueAtIndex(deviceArray, i);
        if (CFGetTypeID(deviceID) == CFStringGetTypeID()) {
            CFIndex length = CFStringGetLength(deviceID);
            CFIndex maxSize = CFStringGetMaximumSizeForEncoding(length, kCFStringEncodingUTF8) + 1;
            char* buffer = (char*)malloc(maxSize);

            if (buffer != NULL && CFStringGetCString(deviceID, buffer, maxSize, kCFStringEncodingUTF8)) {
                (*deviceIDs)[validCount] = buffer;
                validCount++;
            } else if (buffer != NULL) {
                free(buffer);
            }
        }
    }

    CFRelease(deviceArray);
    return validCount;
}
*/
import "C"
import (
	"fmt"
	"log"
	"unsafe"
)

var (
	rawRegisterVolumeChangeListener = func(deviceID string) int {
		cDeviceID := C.CString(deviceID)
		defer C.free(unsafe.Pointer(cDeviceID))
		return int(C.registerVolumeChangeListenerForDeviceUID(cDeviceID))
	}
	rawClearVolumeChangeListeners = func() int {
		return int(C.unregisterAllVolumeChangeListeners())
	}
	rawRegisterAudioHardwareListener = func() int {
		return int(C.registerAudioHardwareListener())
	}
	rawUnregisterAudioHardwareListener = func() int {
		return int(C.unregisterAudioHardwareListener())
	}
	rawCopyDefaultInputDeviceID = func() *C.char {
		return C.copyDefaultInputDeviceUID()
	}
	rawGetDefaultInputDeviceVolume = func() float32 {
		return float32(C.getDefaultInputDeviceVolume())
	}
	rawGetInputDeviceVolume = func(deviceID string) float32 {
		cDeviceID := C.CString(deviceID)
		defer C.free(unsafe.Pointer(cDeviceID))
		return float32(C.getInputDeviceVolume(cDeviceID))
	}
	rawGetDefaultInputDeviceMute = func() int {
		return int(C.getDefaultInputDeviceMute())
	}
	rawGetInputDeviceMute = func(deviceID string) int {
		cDeviceID := C.CString(deviceID)
		defer C.free(unsafe.Pointer(cDeviceID))
		return int(C.getInputDeviceMute(cDeviceID))
	}
	rawSetDefaultInputDeviceVolume = func(volume float32) int {
		return int(C.setDefaultInputDeviceVolume(C.float(volume)))
	}
	rawSetInputDeviceVolume = func(deviceID string, volume float32) int {
		cDeviceID := C.CString(deviceID)
		defer C.free(unsafe.Pointer(cDeviceID))
		return int(C.setInputDeviceVolume(cDeviceID, C.float(volume)))
	}
)

//export goVolumeChangeCallback
func goVolumeChangeCallback(deviceUID *C.char, volume C.float, muted C.int) {
	handleRawVolumeChangeCallback(C.GoString(deviceUID), float32(volume), int(muted))
}

//export goAudioHardwareChangeCallback
func goAudioHardwareChangeCallback() {
	handleRawAudioHardwareChangeCallback()
}

func handleRawVolumeChangeCallback(deviceID string, volume float32, muted int) {
	handleVolumeChangeEvent(deviceID, volume, muted != 0)
}

func handleRawAudioHardwareChangeCallback() {
	asyncRunner(handleAudioHardwareChangeEvent)
}

func syncVolumeChangeListeners(deviceIDs []string) error {
	if err := clearVolumeChangeListeners(); err != nil {
		return err
	}

	var firstErr error
	for _, deviceID := range uniqueSortedStrings(deviceIDs) {
		if err := registerVolumeChangeListenerForDevice(deviceID); err != nil {
			deviceName := deviceNameByID(deviceID)
			log.Printf("Live volume listener disabled for device '%s': %v", deviceName, err)
			if firstErr == nil {
				firstErr = fmt.Errorf("failed to register live listener for device '%s': %w", deviceName, err)
			}
		}
	}

	return firstErr
}

func stopVolumeChangeListeners() error {
	if err := clearVolumeChangeListeners(); err != nil {
		return err
	}
	log.Println("Successfully unregistered volume change listeners")
	return nil
}

func clearVolumeChangeListeners() error {
	result := rawClearVolumeChangeListeners()
	if result != 0 {
		return fmt.Errorf("failed to unregister volume change listeners")
	}
	return nil
}

func registerVolumeChangeListenerForDevice(deviceID string) error {
	return registerVolumeChangeListenerError(rawRegisterVolumeChangeListener(deviceID))
}

func startAudioHardwareListener() error {
	result := rawRegisterAudioHardwareListener()
	switch result {
	case 0:
		return nil
	case -1:
		return fmt.Errorf("failed to register device topology listener")
	case -2:
		return fmt.Errorf("failed to register default input device listener")
	default:
		return fmt.Errorf("unknown error registering audio hardware listener: %d", result)
	}
}

func stopAudioHardwareListener() error {
	result := rawUnregisterAudioHardwareListener()
	if result != 0 {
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

func getDefaultInputDeviceID() (string, error) {
	cDeviceID := rawCopyDefaultInputDeviceID()
	if cDeviceID == nil {
		return "", fmt.Errorf("failed to get default input device UID")
	}
	defer C.free(unsafe.Pointer(cDeviceID))

	return C.GoString(cDeviceID), nil
}

func getSystemInputLevel(deviceID string) (int, error) {
	var volumeScalar float32
	var muteState int

	if deviceID == "" {
		volumeScalar = rawGetDefaultInputDeviceVolume()
		muteState = rawGetDefaultInputDeviceMute()
	} else {
		volumeScalar = rawGetInputDeviceVolume(deviceID)
		muteState = rawGetInputDeviceMute(deviceID)
	}

	if volumeScalar < 0 {
		return 0, fmt.Errorf("failed to get input device volume (device may not support volume control)")
	}

	if muteState == 1 {
		return 0, nil
	}

	volumePercent := int(volumeScalar * 100)
	if volumePercent < 0 {
		volumePercent = 0
	} else if volumePercent > 100 {
		volumePercent = 100
	}

	return volumePercent, nil
}

func setSystemInputLevel(deviceID string, volume float32) error {
	if volume < 0.0 {
		volume = 0.0
	} else if volume > 1.0 {
		volume = 1.0
	}

	var result int
	if deviceID == "" {
		result = rawSetDefaultInputDeviceVolume(volume)
	} else {
		result = rawSetInputDeviceVolume(deviceID, volume)
	}

	switch result {
	case 0:
		return nil
	case -1:
		return fmt.Errorf("failed to get device")
	case -2:
		return fmt.Errorf("device doesn't support volume control")
	case -3:
		return fmt.Errorf("failed to set volume")
	default:
		return fmt.Errorf("unknown error setting volume: %d", result)
	}
}

func saveCheckedDevices(deviceIDs []string) {
	if len(deviceIDs) == 0 {
		C.saveCheckedDevices(nil, 0)
		return
	}

	cDeviceIDs := make([]*C.char, len(deviceIDs))
	for i, id := range deviceIDs {
		cDeviceIDs[i] = C.CString(id)
	}

	C.saveCheckedDevices(&cDeviceIDs[0], C.int(len(deviceIDs)))

	for _, cDeviceID := range cDeviceIDs {
		C.free(unsafe.Pointer(cDeviceID))
	}
}

func loadCheckedDevices() ([]string, error) {
	var cDeviceIDs **C.char
	count := C.loadCheckedDevices(&cDeviceIDs)

	if count < 0 {
		return nil, fmt.Errorf("failed to load preferences")
	}

	if count == 0 {
		return []string{}, nil
	}

	deviceIDs := make([]string, count)
	cSlice := (*[1 << 30]*C.char)(unsafe.Pointer(cDeviceIDs))[:count:count]

	for i := 0; i < int(count); i++ {
		deviceIDs[i] = C.GoString(cSlice[i])
		C.free(unsafe.Pointer(cSlice[i]))
	}

	C.free(unsafe.Pointer(cDeviceIDs))
	return deviceIDs, nil
}
