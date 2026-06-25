// Command-line helper to change input volume for live MicMaxer2 debugging.
// Usage: go run ./tools/setinputvol BuiltInMicrophoneDevice 0.15
package main

/*
#cgo LDFLAGS: -framework CoreAudio
#include <CoreAudio/CoreAudio.h>
#include <stdlib.h>
#include <stdio.h>

static AudioDeviceID device_id_from_uid(const char *uid) {
    AudioObjectPropertyAddress address = {
        kAudioHardwarePropertyDevices,
        kAudioObjectPropertyScopeGlobal,
        kAudioObjectPropertyElementMain,
    };

    UInt32 data_size = 0;
    if (AudioObjectGetPropertyDataSize(kAudioObjectSystemObject, &address, 0, NULL, &data_size) != noErr) {
        return kAudioDeviceUnknown;
    }

    AudioDeviceID *device_ids = (AudioDeviceID *)malloc(data_size);
    if (device_ids == NULL) {
        return kAudioDeviceUnknown;
    }

    if (AudioObjectGetPropertyData(
            kAudioObjectSystemObject, &address, 0, NULL, &data_size, device_ids) != noErr) {
        free(device_ids);
        return kAudioDeviceUnknown;
    }

    UInt32 device_count = data_size / sizeof(AudioDeviceID);
    AudioDeviceID found = kAudioDeviceUnknown;
    for (UInt32 i = 0; i < device_count; i++) {
        address.mSelector = kAudioDevicePropertyDeviceUID;
        address.mScope = kAudioObjectPropertyScopeGlobal;
        CFStringRef device_uid = NULL;
        UInt32 uid_size = sizeof(device_uid);
        if (AudioObjectGetPropertyData(
                device_ids[i], &address, 0, NULL, &uid_size, &device_uid) != noErr) {
            continue;
        }

        char uid_buf[256];
        if (!CFStringGetCString(device_uid, uid_buf, sizeof(uid_buf), kCFStringEncodingUTF8)) {
            CFRelease(device_uid);
            continue;
        }
        CFRelease(device_uid);

        if (strcmp(uid_buf, uid) == 0) {
            found = device_ids[i];
            break;
        }
    }

    free(device_ids);
    return found;
}

static int set_input_volume(const char *uid, float volume) {
    AudioDeviceID device_id = device_id_from_uid(uid);
    if (device_id == kAudioDeviceUnknown) {
        return -1;
    }

    AudioObjectPropertyAddress address = {
        kAudioDevicePropertyVolumeScalar,
        kAudioDevicePropertyScopeInput,
        kAudioObjectPropertyElementMain,
    };

    int changed = 0;
    for (UInt32 element = 0; element <= 32; element++) {
        address.mElement = element;
        if (!AudioObjectHasProperty(device_id, &address)) {
            continue;
        }

        Float32 value = volume;
        if (AudioObjectSetPropertyData(
                device_id, &address, 0, NULL, sizeof(Float32), &value) == noErr) {
            changed = 1;
            printf("set element %u volume to %.3f\n", element, volume);
        }
    }

    return changed ? 0 : -2;
}

static float read_input_volume(const char *uid) {
    AudioDeviceID device_id = device_id_from_uid(uid);
    if (device_id == kAudioDeviceUnknown) {
        return -1.0f;
    }

    AudioObjectPropertyAddress address = {
        kAudioDevicePropertyVolumeScalar,
        kAudioDevicePropertyScopeInput,
        kAudioObjectPropertyElementMain,
    };

    float min_volume = 1.0f;
    int found = 0;
    for (UInt32 element = 0; element <= 32; element++) {
        address.mElement = element;
        if (!AudioObjectHasProperty(device_id, &address)) {
            continue;
        }

        Float32 volume = 0.0f;
        UInt32 size = sizeof(Float32);
        if (AudioObjectGetPropertyData(device_id, &address, 0, NULL, &size, &volume) != noErr) {
            continue;
        }

        found = 1;
        if (volume < min_volume) {
            min_volume = volume;
        }
    }

    return found ? min_volume : -1.0f;
}
*/
import "C"
import (
	"fmt"
	"os"
	"strconv"
	"unsafe"
)

func main() {
	if len(os.Args) != 3 {
		fmt.Fprintf(os.Stderr, "usage: %s <device-uid> <volume-0-to-1>\n", os.Args[0])
		os.Exit(2)
	}

	uid := os.Args[1]
	volume, err := strconv.ParseFloat(os.Args[2], 32)
	if err != nil || volume < 0 || volume > 1 {
		fmt.Fprintf(os.Stderr, "invalid volume %q\n", os.Args[2])
		os.Exit(2)
	}

	cUID := C.CString(uid)
	defer C.free(unsafe.Pointer(cUID))

	before := float32(C.read_input_volume(cUID))
	result := int(C.set_input_volume(cUID, C.float(volume)))
	after := float32(C.read_input_volume(cUID))

	fmt.Printf("device=%s before=%.0f%% set=%.0f%% after=%.0f%% result=%d\n",
		uid, before*100, float32(volume)*100, after*100, result)
	if result != 0 {
		os.Exit(1)
	}
}
