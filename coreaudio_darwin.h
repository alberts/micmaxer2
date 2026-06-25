#ifndef MICMAXER_COREAUDIO_DARWIN_H
#define MICMAXER_COREAUDIO_DARWIN_H

typedef struct {
    char *uid;
    char *name;
    int is_default;
    int has_volume_control;
} CoreAudioCaptureDevice;

int coreaudio_list_capture_devices(CoreAudioCaptureDevice **devices, int *count);
void coreaudio_free_capture_devices(CoreAudioCaptureDevice *devices, int count);

float coreaudio_get_input_volume_scalar(const char *device_uid);
int coreaudio_get_input_mute(const char *device_uid);
int coreaudio_device_has_volume_control(const char *device_uid);
int coreaudio_ensure_input_maxed(const char *device_uid, float volume);

int coreaudio_sync_volume_listeners(const char **device_uids, int count);
int coreaudio_clear_volume_listeners(void);

int coreaudio_register_hardware_listener(void);
int coreaudio_unregister_hardware_listener(void);

void coreaudio_save_checked_devices(const char *bundle_id, const char **device_ids, int count);
int coreaudio_load_checked_devices(const char *bundle_id, char ***device_ids);

#endif
