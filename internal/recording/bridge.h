#ifndef AUDACITY_RECORDING_BRIDGE_H
#define AUDACITY_RECORDING_BRIDGE_H
#include <stdint.h>

typedef struct Capture Capture;
char *recording_devices(void);
int recording_permission(void);
int recording_request_permission(void);
Capture *recording_open(const char *uid, int sample_rate, int channels, uintptr_t handle, int32_t *status);
int32_t recording_check_route(Capture *capture);
int32_t recording_pause(Capture *capture);
int32_t recording_resume(Capture *capture);
int32_t recording_close(Capture *capture, int *disposed);
#endif
