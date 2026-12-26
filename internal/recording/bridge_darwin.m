//go:build darwin && cgo

#import <AVFoundation/AVFoundation.h>
#import <AudioToolbox/AudioToolbox.h>
#import <CoreAudio/CoreAudio.h>
#import <Foundation/Foundation.h>
#include <stdatomic.h>
#include <stdlib.h>
#include <string.h>
#include "bridge.h"

extern void recordingConsume(uintptr_t handle, void *data, uint32_t size, int64_t offset, int estimated);
extern void recordingFailure(uintptr_t handle, int32_t status);

struct Capture {
    AudioQueueRef queue;
    CFStringRef uid;
    AudioDeviceID device;
    uintptr_t handle;
    int sample_rate, frame_bytes;
    atomic_bool requeue;
};

static AudioObjectPropertyAddress address(AudioObjectPropertySelector selector, AudioObjectPropertyScope scope) {
    AudioObjectPropertyAddress result = {selector, scope, kAudioObjectPropertyElementMain};
    return result;
}

static AudioDeviceID device_for_uid(CFStringRef uid) {
    AudioDeviceID device = kAudioObjectUnknown;
    UInt32 size = sizeof(device);
    AudioObjectPropertyAddress property = address(kAudioHardwarePropertyTranslateUIDToDevice, kAudioObjectPropertyScopeGlobal);
    if (AudioObjectGetPropertyData(kAudioObjectSystemObject, &property, sizeof(uid), &uid, &size, &device) != noErr) {
        return kAudioObjectUnknown;
    }
    return device;
}

int32_t recording_check_route(Capture *capture) {
    UInt32 alive = 0;
    UInt32 size = sizeof(alive);
    AudioObjectPropertyAddress property = address(kAudioDevicePropertyDeviceIsAlive, kAudioObjectPropertyScopeGlobal);
    OSStatus status = AudioObjectGetPropertyData(capture->device, &property, 0, NULL, &size, &alive);
    if (status != noErr) return status;
    if (!alive) return kAudioQueueErr_InvalidDevice;

    CFStringRef actual = NULL;
    size = sizeof(actual);
    status = AudioQueueGetProperty(capture->queue, kAudioQueueProperty_CurrentDevice, &actual, &size);
    bool matches = actual && CFEqual(actual, capture->uid);
    if (actual) CFRelease(actual);
    if (status != noErr) return status;
    return matches ? noErr : kAudioQueueErr_InvalidDevice;
}

static NSString *string_property(AudioDeviceID device, AudioObjectPropertySelector selector) {
    AudioObjectPropertyAddress property = address(selector, kAudioObjectPropertyScopeGlobal);
    CFStringRef value = NULL;
    UInt32 size = sizeof(value);
    if (AudioObjectGetPropertyData(device, &property, 0, NULL, &size, &value) != noErr || value == NULL) {
        return nil;
    }
    return [(NSString *)value autorelease];
}

static UInt32 input_channels(AudioDeviceID device) {
    AudioObjectPropertyAddress property = address(kAudioDevicePropertyStreamConfiguration, kAudioDevicePropertyScopeInput);
    UInt32 size = 0;
    if (AudioObjectGetPropertyDataSize(device, &property, 0, NULL, &size) != noErr || size < sizeof(UInt32)) {
        return 0;
    }
    AudioBufferList *buffers = malloc(size);
    if (!buffers) return 0;
    UInt32 channels = 0;
    if (AudioObjectGetPropertyData(device, &property, 0, NULL, &size, buffers) == noErr) {
        for (UInt32 i = 0; i < buffers->mNumberBuffers; ++i) channels += buffers->mBuffers[i].mNumberChannels;
    }
    free(buffers);
    return channels;
}

char *recording_devices(void) {
    @autoreleasepool {
        AudioObjectPropertyAddress property = address(kAudioHardwarePropertyDevices, kAudioObjectPropertyScopeGlobal);
        UInt32 size = 0;
        if (AudioObjectGetPropertyDataSize(kAudioObjectSystemObject, &property, 0, NULL, &size) != noErr) return NULL;
        NSMutableArray *result = [NSMutableArray array];
        if (size > 0) {
            AudioDeviceID *devices = malloc(size);
            if (!devices) return NULL;
            if (AudioObjectGetPropertyData(kAudioObjectSystemObject, &property, 0, NULL, &size, devices) != noErr) {
                free(devices);
                return NULL;
            }
            AudioDeviceID defaultDevice = kAudioObjectUnknown;
            UInt32 defaultSize = sizeof(defaultDevice);
            AudioObjectPropertyAddress defaultProperty = address(kAudioHardwarePropertyDefaultInputDevice, kAudioObjectPropertyScopeGlobal);
            AudioObjectGetPropertyData(kAudioObjectSystemObject, &defaultProperty, 0, NULL, &defaultSize, &defaultDevice);
            for (UInt32 i = 0; i < size / sizeof(AudioDeviceID); ++i) {
                AudioDeviceID device = devices[i];
                UInt32 channels = input_channels(device);
                if (!channels) continue;
                NSString *uid = string_property(device, kAudioDevicePropertyDeviceUID);
                NSString *name = string_property(device, kAudioObjectPropertyName);
                if (!uid || !name) continue;
                Float64 rate = 0;
                UInt32 rateSize = sizeof(rate);
                AudioObjectPropertyAddress rateProperty = address(kAudioDevicePropertyNominalSampleRate, kAudioObjectPropertyScopeGlobal);
                if (AudioObjectGetPropertyData(device, &rateProperty, 0, NULL, &rateSize, &rate) != noErr) continue;
                [result addObject:@{ @"id": uid, @"name": name, @"input_channels": @(channels),
                    @"nominal_sample_rate_hz": @((int)rate), @"default": device == defaultDevice ? @YES : @NO }];
            }
            free(devices);
        }
        NSData *json = [NSJSONSerialization dataWithJSONObject:result options:0 error:NULL];
        NSString *text = [[[NSString alloc] initWithData:json encoding:NSUTF8StringEncoding] autorelease];
        return text ? strdup([text UTF8String]) : NULL;
    }
}

int recording_permission(void) {
    @autoreleasepool {
        return (int)[AVCaptureDevice authorizationStatusForMediaType:AVMediaTypeAudio];
    }
}

int recording_request_permission(void) {
    @autoreleasepool {
        // Avoid a TCC process termination when an ad-hoc development build
        // lacks the usage description required to request access.
        if (![[NSBundle mainBundle] objectForInfoDictionaryKey:@"NSMicrophoneUsageDescription"]) return 0;
        [AVCaptureDevice requestAccessForMediaType:AVMediaTypeAudio completionHandler:^(BOOL granted) {}];
        return 1;
    }
}

static void recording_input(void *userData, AudioQueueRef queue, AudioQueueBufferRef buffer,
    const AudioTimeStamp *time, UInt32 packets, const AudioStreamPacketDescription *descriptions) {
    Capture *capture = userData;
    if (buffer->mAudioDataByteSize) {
        bool estimated = !time || !(time->mFlags & kAudioTimeStampHostTimeValid);
        int64_t offset = estimated
            ? -(int64_t)(buffer->mAudioDataByteSize / capture->frame_bytes) * 1000000000 / capture->sample_rate
            : (int64_t)AudioConvertHostTimeToNanos(time->mHostTime) - (int64_t)AudioConvertHostTimeToNanos(AudioGetCurrentHostTime());
        recordingConsume(capture->handle, buffer->mAudioData, buffer->mAudioDataByteSize, offset, estimated);
    }
    if (atomic_load(&capture->requeue)) {
        OSStatus status = AudioQueueEnqueueBuffer(queue, buffer, 0, NULL);
        if (status != noErr && atomic_load(&capture->requeue)) recordingFailure(capture->handle, status);
    }
}

Capture *recording_open(const char *uid, int sample_rate, int channels, uintptr_t handle, int32_t *status) {
    @autoreleasepool {
        Capture *capture = calloc(1, sizeof(Capture));
        if (!capture) { *status = kAudio_MemFullError; return NULL; }
        capture->handle = handle;
        atomic_init(&capture->requeue, true);
        AudioStreamBasicDescription format = {0};
        format.mSampleRate = sample_rate;
        format.mFormatID = kAudioFormatLinearPCM;
        format.mFormatFlags = kAudioFormatFlagIsSignedInteger | kAudioFormatFlagIsPacked;
        format.mFramesPerPacket = 1;
        format.mChannelsPerFrame = channels;
        format.mBitsPerChannel = 16;
        format.mBytesPerFrame = channels * 2;
        format.mBytesPerPacket = format.mBytesPerFrame;
        capture->sample_rate = sample_rate;
        capture->frame_bytes = format.mBytesPerFrame;
        *status = AudioQueueNewInput(&format, recording_input, capture, NULL, NULL, 0, &capture->queue);
        if (*status != noErr) { free(capture); return NULL; }
        capture->uid = CFStringCreateWithCString(kCFAllocatorDefault, uid, kCFStringEncodingUTF8);
        if (!capture->uid) { *status = kAudio_ParamError; goto failed; }
        capture->device = device_for_uid(capture->uid);
        *status = capture->device == kAudioObjectUnknown ? kAudioQueueErr_InvalidDevice :
            AudioQueueSetProperty(capture->queue, kAudioQueueProperty_CurrentDevice, &capture->uid, sizeof(capture->uid));
        if (*status != noErr) goto failed;
        *status = recording_check_route(capture);
        if (*status != noErr) goto failed;
        UInt32 deviceChannels = 0;
        UInt32 channelSize = sizeof(deviceChannels);
        *status = AudioQueueGetProperty(capture->queue, kAudioQueueDeviceProperty_NumberChannels, &deviceChannels, &channelSize);
        if (*status != noErr) goto failed;
        if (deviceChannels != channels) { *status = kAudio_ParamError; goto failed; }
        AudioStreamBasicDescription actual = {0};
        UInt32 actualSize = sizeof(actual);
        *status = AudioQueueGetProperty(capture->queue, kAudioQueueProperty_StreamDescription, &actual, &actualSize);
        if (*status != noErr) goto failed;
        if (actual.mSampleRate != sample_rate || actual.mChannelsPerFrame != channels ||
            actual.mBytesPerFrame != format.mBytesPerFrame || actual.mBitsPerChannel != 16 || actual.mFormatID != kAudioFormatLinearPCM) {
            *status = kAudio_ParamError;
            goto failed;
        }
        // 20 ms blocks keep monitoring responsive and limit the loss of a
        // partially filled final block on a synchronous stop.
        UInt32 bytes = (UInt32)(sample_rate / 50) * format.mBytesPerFrame;
        for (int i = 0; i < 3; ++i) {
            AudioQueueBufferRef buffer = NULL;
            *status = AudioQueueAllocateBuffer(capture->queue, bytes, &buffer);
            if (*status != noErr) goto failed;
            *status = AudioQueueEnqueueBuffer(capture->queue, buffer, 0, NULL);
            if (*status != noErr) goto failed;
        }
        *status = AudioQueueStart(capture->queue, NULL);
        if (*status != noErr) goto failed;
        return capture;
    failed:
        atomic_store(&capture->requeue, false);
        AudioQueueDispose(capture->queue, true);
        if (capture->uid) CFRelease(capture->uid);
        free(capture);
        return NULL;
    }
}

int32_t recording_pause(Capture *capture) { return AudioQueuePause(capture->queue); }
int32_t recording_resume(Capture *capture) { return AudioQueueStart(capture->queue, NULL); }

int32_t recording_close(Capture *capture, int *disposed) {
    atomic_store(&capture->requeue, false);
    OSStatus stopped = AudioQueueStop(capture->queue, true);
    OSStatus status = AudioQueueDispose(capture->queue, true);
    *disposed = status == noErr;
    if (*disposed) {
        CFRelease(capture->uid);
        free(capture);
    }
    return status != noErr ? status : stopped;
}
