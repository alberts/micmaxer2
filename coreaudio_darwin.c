#include <CoreAudio/CoreAudio.h>
#include <CoreFoundation/CoreFoundation.h>
#include <pthread.h>
#include <stdatomic.h>
#include <stdlib.h>
#include <string.h>

#include "coreaudio_darwin.h"

#define MAX_VOLUME_ELEMENTS 32

extern void goVolumeChangeCallback(char *device_uid, float volume, int muted);
extern void goAudioHardwareChangeCallback(void);

static pthread_mutex_t listener_mutex = PTHREAD_MUTEX_INITIALIZER;
static _Atomic int suppress_volume_callbacks = 0;
static AudioDeviceID *monitored_device_ids = NULL;
static size_t monitored_device_count = 0;
static int hardware_listener_registered = 0;

static char *copy_device_uid(AudioDeviceID device_id);
static AudioDeviceID device_id_from_uid(const char *device_uid);
static AudioDeviceID default_input_device_id(void);
static int device_input_channel_count(AudioDeviceID device_id);
static int device_has_volume_control_id(AudioDeviceID device_id);
static char *copy_device_name(AudioDeviceID device_id);

static int uid_in_list(const char *uid, const char **uids, int count) {
    if (uid == NULL) {
        return 0;
    }
    for (int i = 0; i < count; i++) {
        if (uids[i] != NULL && strcmp(uid, uids[i]) == 0) {
            return 1;
        }
    }
    return 0;
}

static AudioDeviceID default_input_device_id(void) {
    AudioDeviceID device_id = kAudioDeviceUnknown;
    UInt32 size = sizeof(AudioDeviceID);
    AudioObjectPropertyAddress address = {
        kAudioHardwarePropertyDefaultInputDevice,
        kAudioObjectPropertyScopeGlobal,
        kAudioObjectPropertyElementMain,
    };

    OSStatus status = AudioObjectGetPropertyData(
        kAudioObjectSystemObject, &address, 0, NULL, &size, &device_id);
    if (status != noErr || device_id == kAudioDeviceUnknown) {
        return kAudioDeviceUnknown;
    }
    return device_id;
}

static char *copy_device_uid(AudioDeviceID device_id) {
    if (device_id == kAudioDeviceUnknown) {
        return NULL;
    }

    AudioObjectPropertyAddress address = {
        kAudioDevicePropertyDeviceUID,
        kAudioObjectPropertyScopeGlobal,
        kAudioObjectPropertyElementMain,
    };

    CFStringRef uid = NULL;
    UInt32 size = sizeof(CFStringRef);
    OSStatus status = AudioObjectGetPropertyData(
        device_id, &address, 0, NULL, &size, &uid);
    if (status != noErr || uid == NULL) {
        return NULL;
    }

    CFIndex length = CFStringGetLength(uid);
    CFIndex max_size = CFStringGetMaximumSizeForEncoding(length, kCFStringEncodingUTF8) + 1;
    char *buffer = (char *)malloc((size_t)max_size);
    if (buffer == NULL) {
        CFRelease(uid);
        return NULL;
    }

    if (!CFStringGetCString(uid, buffer, max_size, kCFStringEncodingUTF8)) {
        CFRelease(uid);
        free(buffer);
        return NULL;
    }

    CFRelease(uid);
    return buffer;
}

static char *copy_device_name(AudioDeviceID device_id) {
    AudioObjectPropertyAddress address = {
        kAudioObjectPropertyName,
        kAudioObjectPropertyScopeGlobal,
        kAudioObjectPropertyElementMain,
    };

    CFStringRef name = NULL;
    UInt32 size = sizeof(CFStringRef);
    OSStatus status = AudioObjectGetPropertyData(
        device_id, &address, 0, NULL, &size, &name);
    if (status != noErr || name == NULL) {
        return copy_device_uid(device_id);
    }

    CFIndex length = CFStringGetLength(name);
    CFIndex max_size = CFStringGetMaximumSizeForEncoding(length, kCFStringEncodingUTF8) + 1;
    char *buffer = (char *)malloc((size_t)max_size);
    if (buffer == NULL) {
        CFRelease(name);
        return NULL;
    }

    if (!CFStringGetCString(name, buffer, max_size, kCFStringEncodingUTF8)) {
        CFRelease(name);
        free(buffer);
        return NULL;
    }

    CFRelease(name);
    return buffer;
}

static AudioDeviceID device_id_from_uid(const char *device_uid) {
    if (device_uid == NULL) {
        return kAudioDeviceUnknown;
    }

    CFStringRef uid_string = CFStringCreateWithCString(NULL, device_uid, kCFStringEncodingUTF8);
    if (uid_string == NULL) {
        return kAudioDeviceUnknown;
    }

    AudioObjectPropertyAddress address = {
        kAudioHardwarePropertyDevices,
        kAudioObjectPropertyScopeGlobal,
        kAudioObjectPropertyElementMain,
    };

    UInt32 data_size = 0;
    OSStatus status = AudioObjectGetPropertyDataSize(
        kAudioObjectSystemObject, &address, 0, NULL, &data_size);
    if (status != noErr) {
        CFRelease(uid_string);
        return kAudioDeviceUnknown;
    }

    UInt32 device_count = data_size / sizeof(AudioDeviceID);
    AudioDeviceID *devices = (AudioDeviceID *)malloc(data_size);
    if (devices == NULL) {
        CFRelease(uid_string);
        return kAudioDeviceUnknown;
    }

    status = AudioObjectGetPropertyData(
        kAudioObjectSystemObject, &address, 0, NULL, &data_size, devices);
    if (status != noErr) {
        free(devices);
        CFRelease(uid_string);
        return kAudioDeviceUnknown;
    }

    AudioDeviceID found = kAudioDeviceUnknown;
    for (UInt32 i = 0; i < device_count; i++) {
        address.mSelector = kAudioDevicePropertyDeviceUID;
        address.mScope = kAudioObjectPropertyScopeGlobal;

        CFStringRef device_uid = NULL;
        data_size = sizeof(CFStringRef);
        status = AudioObjectGetPropertyData(
            devices[i], &address, 0, NULL, &data_size, &device_uid);
        if (status == noErr && device_uid != NULL) {
            if (CFStringCompare(uid_string, device_uid, 0) == kCFCompareEqualTo) {
                found = devices[i];
                CFRelease(device_uid);
                break;
            }
            CFRelease(device_uid);
        }
    }

    free(devices);
    CFRelease(uid_string);
    return found;
}

static int device_input_channel_count(AudioDeviceID device_id) {
    AudioObjectPropertyAddress address = {
        kAudioDevicePropertyStreamConfiguration,
        kAudioDevicePropertyScopeInput,
        kAudioObjectPropertyElementMain,
    };

    if (!AudioObjectHasProperty(device_id, &address)) {
        return 0;
    }

    UInt32 size = 0;
    OSStatus status = AudioObjectGetPropertyDataSize(device_id, &address, 0, NULL, &size);
    if (status != noErr || size == 0) {
        return 0;
    }

    AudioBufferList *buffer_list = (AudioBufferList *)malloc(size);
    if (buffer_list == NULL) {
        return 0;
    }

    status = AudioObjectGetPropertyData(device_id, &address, 0, NULL, &size, buffer_list);
    if (status != noErr) {
        free(buffer_list);
        return 0;
    }

    int channels = 0;
    for (UInt32 i = 0; i < buffer_list->mNumberBuffers; i++) {
        channels += buffer_list->mBuffers[i].mNumberChannels;
    }

    free(buffer_list);
    return channels;
}

static int property_exists_on_any_input_element(
    AudioDeviceID device_id,
    AudioObjectPropertySelector selector) {
    AudioObjectPropertyAddress address = {
        selector,
        kAudioDevicePropertyScopeInput,
        kAudioObjectPropertyElementMain,
    };

    for (UInt32 element = 0; element <= MAX_VOLUME_ELEMENTS; element++) {
        address.mElement = element;
        if (AudioObjectHasProperty(device_id, &address)) {
            return 1;
        }
    }
    return 0;
}

static int device_has_volume_control_id(AudioDeviceID device_id) {
    return property_exists_on_any_input_element(device_id, kAudioDevicePropertyVolumeScalar);
}

static int read_input_volume_scalar(AudioDeviceID device_id, float *out_volume) {
    AudioObjectPropertyAddress address = {
        kAudioDevicePropertyVolumeScalar,
        kAudioDevicePropertyScopeInput,
        kAudioObjectPropertyElementMain,
    };

    int found = 0;
    float min_volume = 1.0f;

    for (UInt32 element = 0; element <= MAX_VOLUME_ELEMENTS; element++) {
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

    if (!found) {
        return -1;
    }

    *out_volume = min_volume;
    return 0;
}

static int read_input_mute(AudioDeviceID device_id, int *out_muted) {
    AudioObjectPropertyAddress address = {
        kAudioDevicePropertyMute,
        kAudioDevicePropertyScopeInput,
        kAudioObjectPropertyElementMain,
    };

    int found = 0;
    int muted = 0;

    for (UInt32 element = 0; element <= MAX_VOLUME_ELEMENTS; element++) {
        address.mElement = element;
        if (!AudioObjectHasProperty(device_id, &address)) {
            continue;
        }

        UInt32 element_muted = 0;
        UInt32 size = sizeof(UInt32);
        if (AudioObjectGetPropertyData(device_id, &address, 0, NULL, &size, &element_muted) != noErr) {
            continue;
        }

        found = 1;
        if (element_muted) {
            muted = 1;
        }
    }

    if (!found) {
        return -1;
    }

    *out_muted = muted;
    return 0;
}

static int write_input_volume_scalar(AudioDeviceID device_id, float volume) {
    AudioObjectPropertyAddress address = {
        kAudioDevicePropertyVolumeScalar,
        kAudioDevicePropertyScopeInput,
        kAudioObjectPropertyElementMain,
    };

    int changed = 0;
    Float32 volume_value = volume;

    for (UInt32 element = 0; element <= MAX_VOLUME_ELEMENTS; element++) {
        address.mElement = element;
        if (!AudioObjectHasProperty(device_id, &address)) {
            continue;
        }

        Boolean settable = false;
        AudioObjectIsPropertySettable(device_id, &address, &settable);

        OSStatus status = AudioObjectSetPropertyData(
            device_id, &address, 0, NULL, sizeof(Float32), &volume_value);
        if (status == noErr) {
            changed = 1;
        }
    }

    return changed ? 0 : -2;
}

static int clear_input_mute(AudioDeviceID device_id) {
    AudioObjectPropertyAddress address = {
        kAudioDevicePropertyMute,
        kAudioDevicePropertyScopeInput,
        kAudioObjectPropertyElementMain,
    };

    int changed = 0;
    UInt32 unmuted = 0;

    for (UInt32 element = 0; element <= MAX_VOLUME_ELEMENTS; element++) {
        address.mElement = element;
        if (!AudioObjectHasProperty(device_id, &address)) {
            continue;
        }

        Boolean settable = false;
        AudioObjectIsPropertySettable(device_id, &address, &settable);

        if (AudioObjectSetPropertyData(
                device_id, &address, 0, NULL, sizeof(UInt32), &unmuted) == noErr) {
            changed = 1;
        }
    }

    return changed ? 0 : -1;
}

float coreaudio_get_input_volume_scalar(const char *device_uid) {
    AudioDeviceID device_id = device_id_from_uid(device_uid);
    if (device_id == kAudioDeviceUnknown) {
        return -1.0f;
    }

    float volume = 0.0f;
    if (read_input_volume_scalar(device_id, &volume) != 0) {
        return -1.0f;
    }
    return volume;
}

int coreaudio_get_input_mute(const char *device_uid) {
    AudioDeviceID device_id = device_id_from_uid(device_uid);
    if (device_id == kAudioDeviceUnknown) {
        return -1;
    }

    int muted = 0;
    if (read_input_mute(device_id, &muted) != 0) {
        return -1;
    }
    return muted;
}

int coreaudio_device_has_volume_control(const char *device_uid) {
    AudioDeviceID device_id = device_id_from_uid(device_uid);
    if (device_id == kAudioDeviceUnknown) {
        return 0;
    }
    return device_has_volume_control_id(device_id);
}

int coreaudio_ensure_input_maxed(const char *device_uid, float volume) {
    AudioDeviceID device_id = device_id_from_uid(device_uid);
    if (device_id == kAudioDeviceUnknown) {
        return -1;
    }

    atomic_fetch_add(&suppress_volume_callbacks, 1);
    int volume_result = write_input_volume_scalar(device_id, volume);
    clear_input_mute(device_id);
    atomic_fetch_sub(&suppress_volume_callbacks, 1);

    float current_volume = 0.0f;
    int muted = 0;
    int has_volume = read_input_volume_scalar(device_id, &current_volume) == 0;
    int has_mute = read_input_mute(device_id, &muted) == 0;

    if (has_mute && muted) {
        return -4;
    }

    if (has_volume) {
        if (current_volume + 0.001f < volume) {
            return -3;
        }
        return 0;
    }

    if (volume_result == 0) {
        return 0;
    }

    return -2;
}

int coreaudio_list_capture_devices(CoreAudioCaptureDevice **devices, int *count) {
    if (devices == NULL || count == NULL) {
        return -1;
    }

    *devices = NULL;
    *count = 0;

    AudioObjectPropertyAddress address = {
        kAudioHardwarePropertyDevices,
        kAudioObjectPropertyScopeGlobal,
        kAudioObjectPropertyElementMain,
    };

    UInt32 data_size = 0;
    if (AudioObjectGetPropertyDataSize(kAudioObjectSystemObject, &address, 0, NULL, &data_size) != noErr) {
        return -1;
    }

    UInt32 device_count = data_size / sizeof(AudioDeviceID);
    AudioDeviceID *device_ids = (AudioDeviceID *)malloc(data_size);
    if (device_ids == NULL) {
        return -1;
    }

    if (AudioObjectGetPropertyData(
            kAudioObjectSystemObject, &address, 0, NULL, &data_size, device_ids) != noErr) {
        free(device_ids);
        return -1;
    }

    AudioDeviceID default_input = default_input_device_id();
    CoreAudioCaptureDevice *result =
        (CoreAudioCaptureDevice *)calloc(device_count, sizeof(CoreAudioCaptureDevice));
    if (result == NULL) {
        free(device_ids);
        return -1;
    }

    int capture_count = 0;
    for (UInt32 i = 0; i < device_count; i++) {
        if (device_input_channel_count(device_ids[i]) <= 0) {
            continue;
        }

        char *uid = copy_device_uid(device_ids[i]);
        char *name = copy_device_name(device_ids[i]);
        if (uid == NULL || name == NULL) {
            free(uid);
            free(name);
            continue;
        }

        result[capture_count].uid = uid;
        result[capture_count].name = name;
        result[capture_count].is_default = device_ids[i] == default_input ? 1 : 0;
        result[capture_count].has_volume_control = device_has_volume_control_id(device_ids[i]);
        capture_count++;
    }

    free(device_ids);

    if (capture_count == 0) {
        free(result);
        return 0;
    }

    *devices = result;
    *count = capture_count;
    return 0;
}

void coreaudio_free_capture_devices(CoreAudioCaptureDevice *devices, int count) {
    if (devices == NULL) {
        return;
    }
    for (int i = 0; i < count; i++) {
        free(devices[i].uid);
        free(devices[i].name);
    }
    free(devices);
}

static OSStatus volume_change_listener(
    AudioObjectID object_id,
    UInt32 number_addresses,
    const AudioObjectPropertyAddress addresses[],
    void *client_data) {
    (void)number_addresses;
    (void)addresses;
    (void)client_data;

    if (atomic_load(&suppress_volume_callbacks) > 0) {
        return noErr;
    }

    char *device_uid = copy_device_uid((AudioDeviceID)object_id);
    if (device_uid == NULL) {
        return noErr;
    }

    float volume = -1.0f;
    int muted = 0;
    int volume_ok = read_input_volume_scalar((AudioDeviceID)object_id, &volume) == 0;
    int mute_ok = read_input_mute((AudioDeviceID)object_id, &muted) == 0;

    if (volume_ok || mute_ok) {
        if (!volume_ok) {
            volume = -1.0f;
        }
        goVolumeChangeCallback(device_uid, volume, muted);
    }

    free(device_uid);
    return noErr;
}

static int add_volume_listeners(AudioDeviceID device_id) {
    AudioObjectPropertyAddress volume_address = {
        kAudioDevicePropertyVolumeScalar,
        kAudioDevicePropertyScopeInput,
        kAudioObjectPropertyElementMain,
    };
    AudioObjectPropertyAddress mute_address = {
        kAudioDevicePropertyMute,
        kAudioDevicePropertyScopeInput,
        kAudioObjectPropertyElementMain,
    };

    int registered = 0;
    int volume_registered = 0;
    int mute_registered = 0;
    for (UInt32 element = 0; element <= MAX_VOLUME_ELEMENTS; element++) {
        volume_address.mElement = element;
        mute_address.mElement = element;

        int has_volume = AudioObjectHasProperty(device_id, &volume_address);
        int has_mute = AudioObjectHasProperty(device_id, &mute_address);
        if (!has_volume && !has_mute) {
            continue;
        }

        if (has_volume && !volume_registered) {
            if (AudioObjectAddPropertyListener(
                    device_id, &volume_address, volume_change_listener, NULL) != noErr) {
                return -2;
            }
            volume_registered = 1;
            registered = 1;
        }

        if (has_mute && !mute_registered) {
            if (AudioObjectAddPropertyListener(
                    device_id, &mute_address, volume_change_listener, NULL) != noErr) {
                if (volume_registered) {
                    AudioObjectRemovePropertyListener(
                        device_id, &volume_address, volume_change_listener, NULL);
                }
                return -3;
            }
            mute_registered = 1;
            registered = 1;
        }
    }

    (void)registered;
    return 0;
}

static void remove_volume_listeners(AudioDeviceID device_id) {
    AudioObjectPropertyAddress volume_address = {
        kAudioDevicePropertyVolumeScalar,
        kAudioDevicePropertyScopeInput,
        kAudioObjectPropertyElementMain,
    };
    AudioObjectPropertyAddress mute_address = {
        kAudioDevicePropertyMute,
        kAudioDevicePropertyScopeInput,
        kAudioObjectPropertyElementMain,
    };

    for (UInt32 element = 0; element <= MAX_VOLUME_ELEMENTS; element++) {
        volume_address.mElement = element;
        mute_address.mElement = element;

        if (AudioObjectHasProperty(device_id, &volume_address)) {
            AudioObjectRemovePropertyListener(
                device_id, &volume_address, volume_change_listener, NULL);
        }
        if (AudioObjectHasProperty(device_id, &mute_address)) {
            AudioObjectRemovePropertyListener(
                device_id, &mute_address, volume_change_listener, NULL);
        }
    }
}

static int monitored_device_index(AudioDeviceID device_id) {
    for (size_t i = 0; i < monitored_device_count; i++) {
        if (monitored_device_ids[i] == device_id) {
            return (int)i;
        }
    }
    return -1;
}

static int append_monitored_device(AudioDeviceID device_id) {
    AudioDeviceID *resized = (AudioDeviceID *)realloc(
        monitored_device_ids, (monitored_device_count + 1) * sizeof(AudioDeviceID));
    if (resized == NULL) {
        return -4;
    }
    monitored_device_ids = resized;
    monitored_device_ids[monitored_device_count] = device_id;
    monitored_device_count++;
    return 0;
}

static void remove_monitored_device_at(size_t index) {
    remove_volume_listeners(monitored_device_ids[index]);
    for (size_t i = index + 1; i < monitored_device_count; i++) {
        monitored_device_ids[i - 1] = monitored_device_ids[i];
    }
    monitored_device_count--;
    if (monitored_device_count == 0) {
        free(monitored_device_ids);
        monitored_device_ids = NULL;
    }
}

static int register_volume_listener_for_uid(const char *device_uid) {
    AudioDeviceID device_id = device_id_from_uid(device_uid);
    if (device_id == kAudioDeviceUnknown) {
        return -1;
    }
    if (monitored_device_index(device_id) >= 0) {
        return 0;
    }

    int result = add_volume_listeners(device_id);
    if (result != 0) {
        return result;
    }

    result = append_monitored_device(device_id);
    if (result != 0) {
        remove_volume_listeners(device_id);
    }
    return result;
}

int coreaudio_sync_volume_listeners(const char **device_uids, int count) {
    pthread_mutex_lock(&listener_mutex);

    for (size_t i = 0; i < monitored_device_count;) {
        char *uid = copy_device_uid(monitored_device_ids[i]);
        if (uid == NULL || !uid_in_list(uid, device_uids, count)) {
            remove_monitored_device_at(i);
        } else {
            i++;
        }
        free(uid);
    }

    int first_error = 0;
    for (int i = 0; i < count; i++) {
        if (device_uids[i] == NULL) {
            continue;
        }
        AudioDeviceID device_id = device_id_from_uid(device_uids[i]);
        if (device_id == kAudioDeviceUnknown) {
            if (first_error == 0) {
                first_error = -1;
            }
            continue;
        }
        if (monitored_device_index(device_id) >= 0) {
            continue;
        }
        int result = register_volume_listener_for_uid(device_uids[i]);
        if (result != 0 && first_error == 0) {
            first_error = result;
        }
    }

    pthread_mutex_unlock(&listener_mutex);
    return first_error;
}

int coreaudio_clear_volume_listeners(void) {
    pthread_mutex_lock(&listener_mutex);
    for (size_t i = 0; i < monitored_device_count; i++) {
        remove_volume_listeners(monitored_device_ids[i]);
    }
    free(monitored_device_ids);
    monitored_device_ids = NULL;
    monitored_device_count = 0;
    pthread_mutex_unlock(&listener_mutex);
    return 0;
}

static OSStatus hardware_change_listener(
    AudioObjectID object_id,
    UInt32 number_addresses,
    const AudioObjectPropertyAddress addresses[],
    void *client_data) {
    (void)object_id;
    (void)number_addresses;
    (void)addresses;
    (void)client_data;
    goAudioHardwareChangeCallback();
    return noErr;
}

int coreaudio_register_hardware_listener(void) {
    pthread_mutex_lock(&listener_mutex);
    if (hardware_listener_registered) {
        pthread_mutex_unlock(&listener_mutex);
        return 0;
    }

    AudioObjectPropertyAddress devices_address = {
        kAudioHardwarePropertyDevices,
        kAudioObjectPropertyScopeGlobal,
        kAudioObjectPropertyElementMain,
    };

    OSStatus status = AudioObjectAddPropertyListener(
        kAudioObjectSystemObject, &devices_address, hardware_change_listener, NULL);
    if (status != noErr) {
        pthread_mutex_unlock(&listener_mutex);
        return -1;
    }

    AudioObjectPropertyAddress default_address = {
        kAudioHardwarePropertyDefaultInputDevice,
        kAudioObjectPropertyScopeGlobal,
        kAudioObjectPropertyElementMain,
    };

    status = AudioObjectAddPropertyListener(
        kAudioObjectSystemObject, &default_address, hardware_change_listener, NULL);
    if (status != noErr) {
        AudioObjectRemovePropertyListener(
            kAudioObjectSystemObject, &devices_address, hardware_change_listener, NULL);
        pthread_mutex_unlock(&listener_mutex);
        return -2;
    }

    hardware_listener_registered = 1;
    pthread_mutex_unlock(&listener_mutex);
    return 0;
}

int coreaudio_unregister_hardware_listener(void) {
    pthread_mutex_lock(&listener_mutex);
    if (!hardware_listener_registered) {
        pthread_mutex_unlock(&listener_mutex);
        return 0;
    }

    AudioObjectPropertyAddress devices_address = {
        kAudioHardwarePropertyDevices,
        kAudioObjectPropertyScopeGlobal,
        kAudioObjectPropertyElementMain,
    };
    AudioObjectRemovePropertyListener(
        kAudioObjectSystemObject, &devices_address, hardware_change_listener, NULL);

    AudioObjectPropertyAddress default_address = {
        kAudioHardwarePropertyDefaultInputDevice,
        kAudioObjectPropertyScopeGlobal,
        kAudioObjectPropertyElementMain,
    };
    AudioObjectRemovePropertyListener(
        kAudioObjectSystemObject, &default_address, hardware_change_listener, NULL);

    hardware_listener_registered = 0;
    pthread_mutex_unlock(&listener_mutex);
    return 0;
}

void coreaudio_save_checked_devices(const char *bundle_id, const char **device_ids, int count) {
    CFStringRef app_id = CFStringCreateWithCString(NULL, bundle_id, kCFStringEncodingUTF8);
    CFStringRef key = CFStringCreateWithCString(NULL, "CheckedAudioDevices", kCFStringEncodingUTF8);

    if (count == 0) {
        CFPreferencesSetAppValue(key, NULL, app_id);
    } else {
        CFMutableArrayRef array = CFArrayCreateMutable(NULL, count, &kCFTypeArrayCallBacks);
        for (int i = 0; i < count; i++) {
            CFStringRef value = CFStringCreateWithCString(NULL, device_ids[i], kCFStringEncodingUTF8);
            CFArrayAppendValue(array, value);
            CFRelease(value);
        }
        CFPreferencesSetAppValue(key, array, app_id);
        CFRelease(array);
    }

    CFPreferencesAppSynchronize(app_id);
    CFRelease(key);
    CFRelease(app_id);
}

int coreaudio_load_checked_devices(const char *bundle_id, char ***device_ids) {
    CFStringRef app_id = CFStringCreateWithCString(NULL, bundle_id, kCFStringEncodingUTF8);
    CFStringRef key = CFStringCreateWithCString(NULL, "CheckedAudioDevices", kCFStringEncodingUTF8);
    CFArrayRef array = (CFArrayRef)CFPreferencesCopyAppValue(key, app_id);
    CFRelease(key);
    CFRelease(app_id);

    if (array == NULL) {
        return 0;
    }
    if (CFGetTypeID(array) != CFArrayGetTypeID()) {
        CFRelease(array);
        return -1;
    }

    CFIndex array_count = CFArrayGetCount(array);
    if (array_count == 0) {
        CFRelease(array);
        return 0;
    }

    *device_ids = (char **)malloc((size_t)array_count * sizeof(char *));
    if (*device_ids == NULL) {
        CFRelease(array);
        return -1;
    }

    int valid_count = 0;
    for (CFIndex i = 0; i < array_count; i++) {
        CFStringRef value = (CFStringRef)CFArrayGetValueAtIndex(array, i);
        if (CFGetTypeID(value) != CFStringGetTypeID()) {
            continue;
        }

        CFIndex length = CFStringGetLength(value);
        CFIndex max_size = CFStringGetMaximumSizeForEncoding(length, kCFStringEncodingUTF8) + 1;
        char *buffer = (char *)malloc((size_t)max_size);
        if (buffer != NULL && CFStringGetCString(value, buffer, max_size, kCFStringEncodingUTF8)) {
            (*device_ids)[valid_count++] = buffer;
        } else {
            free(buffer);
        }
    }

    CFRelease(array);
    return valid_count;
}
