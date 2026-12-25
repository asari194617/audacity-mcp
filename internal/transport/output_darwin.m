//go:build darwin && cgo

#import <AudioToolbox/AudioToolbox.h>
#import <CoreAudio/CoreAudio.h>
#import <Foundation/Foundation.h>
#include <math.h>
#include <stdatomic.h>
#include <stdlib.h>
#include <string.h>
#include "output_darwin.h"

static AudioObjectPropertyAddress property(AudioObjectPropertySelector selector, AudioObjectPropertyScope scope) {
    return (AudioObjectPropertyAddress){selector, scope, kAudioObjectPropertyElementMain};
}

static NSString *string_property(AudioDeviceID device, AudioObjectPropertySelector selector) {
    AudioObjectPropertyAddress address = property(selector, kAudioObjectPropertyScopeGlobal);
    CFStringRef value = NULL;
    UInt32 size = sizeof(value);
    if (AudioObjectGetPropertyData(device, &address, 0, NULL, &size, &value) != noErr) return nil;
    return [(NSString *)value autorelease];
}

static AudioDeviceID device_for_uid(CFStringRef uid) {
    AudioDeviceID device = kAudioObjectUnknown;
    UInt32 size = sizeof(device);
    AudioObjectPropertyAddress address = property(kAudioHardwarePropertyTranslateUIDToDevice, kAudioObjectPropertyScopeGlobal);
    AudioObjectGetPropertyData(kAudioObjectSystemObject, &address, sizeof(uid), &uid, &size, &device);
    return device;
}

static bool device_alive(AudioDeviceID device) {
    UInt32 alive = 0;
    UInt32 size = sizeof(alive);
    AudioObjectPropertyAddress address = property(kAudioDevicePropertyDeviceIsAlive, kAudioObjectPropertyScopeGlobal);
    return device != kAudioObjectUnknown &&
        AudioObjectGetPropertyData(device, &address, 0, NULL, &size, &alive) == noErr && alive;
}

static UInt32 output_channels(AudioDeviceID device) {
    AudioObjectPropertyAddress address = property(kAudioDevicePropertyStreamConfiguration, kAudioObjectPropertyScopeOutput);
    UInt32 size = 0;
    if (AudioObjectGetPropertyDataSize(device, &address, 0, NULL, &size) != noErr || size < sizeof(UInt32)) return 0;
    AudioBufferList *buffers = malloc(size);
    if (!buffers) return 0;
    UInt32 channels = 0;
    if (AudioObjectGetPropertyData(device, &address, 0, NULL, &size, buffers) == noErr) {
        for (UInt32 i = 0; i < buffers->mNumberBuffers; ++i) channels += buffers->mBuffers[i].mNumberChannels;
    }
    free(buffers);
    return channels;
}

char *transport_output_devices(void) {
    @autoreleasepool {
        AudioObjectPropertyAddress address = property(kAudioHardwarePropertyDevices, kAudioObjectPropertyScopeGlobal);
        UInt32 size = 0;
        if (AudioObjectGetPropertyDataSize(kAudioObjectSystemObject, &address, 0, NULL, &size) != noErr) return NULL;
        NSMutableArray *inventory = [NSMutableArray array];
        if (size > 0) {
            AudioDeviceID *devices = malloc(size);
            if (!devices) return NULL;
            if (AudioObjectGetPropertyData(kAudioObjectSystemObject, &address, 0, NULL, &size, devices) != noErr) {
                free(devices);
                return NULL;
            }
            AudioDeviceID defaultDevice = kAudioObjectUnknown;
            UInt32 defaultSize = sizeof(defaultDevice);
            AudioObjectPropertyAddress defaultAddress = property(kAudioHardwarePropertyDefaultOutputDevice, kAudioObjectPropertyScopeGlobal);
            AudioObjectGetPropertyData(kAudioObjectSystemObject, &defaultAddress, 0, NULL, &defaultSize, &defaultDevice);
            for (UInt32 i = 0; i < size / sizeof(AudioDeviceID); ++i) {
                AudioDeviceID device = devices[i];
                if (!device_alive(device)) continue;
                UInt32 channels = output_channels(device);
                if (!channels) continue;
                NSString *uid = string_property(device, kAudioDevicePropertyDeviceUID);
                NSString *name = string_property(device, kAudioObjectPropertyName);
                if (!uid || !name) continue;
                Float64 rate = 0;
                UInt32 rateSize = sizeof(rate);
                AudioObjectPropertyAddress rateAddress = property(kAudioDevicePropertyNominalSampleRate, kAudioObjectPropertyScopeGlobal);
                if (AudioObjectGetPropertyData(device, &rateAddress, 0, NULL, &rateSize, &rate) != noErr) continue;
                [inventory addObject:@{ @"id": uid, @"name": name, @"output_channels": @(channels),
                    @"nominal_sample_rate_hz": @((int)rate), @"default": device == defaultDevice ? @YES : @NO }];
            }
            free(devices);
        }
        NSData *json = [NSJSONSerialization dataWithJSONObject:inventory options:0 error:NULL];
        NSString *text = [[[NSString alloc] initWithData:json encoding:NSUTF8StringEncoding] autorelease];
        return text ? strdup([text UTF8String]) : NULL;
    }
}

struct RoutedPlayback {
    AudioQueueRef queue;
    AudioQueueBufferRef buffers[3];
    CFStringRef uid;
    AudioDeviceID device;
    float *pcm;
    UInt32 rate, channels;
    int64_t frames, cursor;
    atomic_int_fast64_t enqueued;
    uint64_t startNS;
    atomic_bool active, completed, loop, routeChanged;
    atomic_int failure;
    bool routeListener;
};

static OSStatus route_status(RoutedPlayback *output) {
    if (atomic_load(&output->routeChanged)) return kAudioQueueErr_InvalidDevice;
    if (device_for_uid(output->uid) != output->device || !device_alive(output->device)) return kAudioQueueErr_InvalidDevice;
    CFStringRef actual = NULL;
    UInt32 size = sizeof(actual);
    OSStatus status = AudioQueueGetProperty(output->queue, kAudioQueueProperty_CurrentDevice, &actual, &size);
    bool matches = actual && CFEqual(output->uid, actual);
    if (actual) CFRelease(actual);
    if (status != noErr) return status;
    return matches ? noErr : kAudioQueueErr_InvalidDevice;
}

static void output_route_changed(void *userData, AudioQueueRef queue, AudioQueuePropertyID propertyID) {
    RoutedPlayback *output = userData;
    if (route_status(output) != noErr) atomic_store(&output->routeChanged, true);
}

static OSStatus enqueue_output(RoutedPlayback *output, AudioQueueBufferRef buffer) {
    UInt32 capacity = buffer->mAudioDataBytesCapacity / (output->channels * sizeof(float));
    UInt32 written = 0;
    float *dst = buffer->mAudioData;
    int64_t offset = atomic_load(&output->enqueued);
    bool loop = atomic_load(&output->loop);
    while (written < capacity && offset < output->frames) {
        int64_t count = output->frames - offset;
        if (count > capacity - written) count = capacity - written;
        memcpy(dst + written * output->channels, output->pcm + offset * output->channels,
            count * output->channels * sizeof(float));
        written += (UInt32)count;
        offset += count;
        if (loop && offset == output->frames) offset = 0;
    }
    atomic_store(&output->enqueued, offset);
    buffer->mAudioDataByteSize = written * output->channels * sizeof(float);
    return written ? AudioQueueEnqueueBuffer(output->queue, buffer, 0, NULL) : noErr;
}

static void output_returned(void *userData, AudioQueueRef queue, AudioQueueBufferRef buffer) {
    RoutedPlayback *output = userData;
    if (!atomic_load(&output->active) || atomic_load(&output->routeChanged)) return;
    if (atomic_load(&output->enqueued) == output->frames) {
        // No more data to enqueue. Drain buffers already handed to CoreAudio.
        if (!atomic_exchange(&output->completed, true)) {
            OSStatus status = AudioQueueStop(queue, false);
            if (status != noErr && atomic_load(&output->active)) atomic_store(&output->failure, status);
        }
        return;
    }
    OSStatus status = enqueue_output(output, buffer);
    if (status != noErr && atomic_load(&output->active)) atomic_store(&output->failure, status);
}

RoutedPlayback *transport_output_open(const char *uid, int rate, int channels,
    const int32_t *routing, int64_t frames, int32_t *status) {
    RoutedPlayback *output = calloc(1, sizeof(RoutedPlayback));
    if (!output) { *status = kAudio_MemFullError; return NULL; }
    atomic_init(&output->active, false);
    atomic_init(&output->completed, false);
    atomic_init(&output->loop, false);
    atomic_init(&output->routeChanged, false);
    atomic_init(&output->enqueued, 0);
    atomic_init(&output->failure, noErr);
    output->uid = CFStringCreateWithCString(kCFAllocatorDefault, uid, kCFStringEncodingUTF8);
    *status = kAudioQueueErr_InvalidDevice;
    if (!output->uid) goto failed;
    output->device = device_for_uid(output->uid);
    if (!device_alive(output->device) || output_channels(output->device) == 0) goto failed;
    output->rate = (UInt32)rate;
    output->channels = (UInt32)channels;
    output->frames = frames;
    AudioStreamBasicDescription format = {0};
    format.mSampleRate = rate;
    format.mFormatID = kAudioFormatLinearPCM;
    format.mFormatFlags = kAudioFormatFlagsNativeEndian | kAudioFormatFlagIsFloat | kAudioFormatFlagIsPacked;
    format.mFramesPerPacket = 1;
    format.mChannelsPerFrame = channels;
    format.mBitsPerChannel = 32;
    format.mBytesPerFrame = channels * sizeof(float);
    format.mBytesPerPacket = format.mBytesPerFrame;
    *status = AudioQueueNewOutput(&format, output_returned, output, NULL, NULL, 0, &output->queue);
    if (*status != noErr) goto failed;
    *status = AudioQueueSetProperty(output->queue, kAudioQueueProperty_CurrentDevice, &output->uid, sizeof(output->uid));
    if (*status != noErr) goto failed;
    if (routing) {
        AudioQueueChannelAssignment assignments[2] = {0};
        for (int i = 0; i < channels; ++i) {
            assignments[i].mDeviceUID = output->uid;
            assignments[i].mChannelNumber = (UInt32)routing[i] + 1;
        }
        *status = AudioQueueSetProperty(output->queue, kAudioQueueProperty_ChannelAssignments,
            assignments, channels * sizeof(AudioQueueChannelAssignment));
        if (*status != noErr) goto failed;
    }
    *status = route_status(output);
    if (*status != noErr) goto failed;
    *status = AudioQueueAddPropertyListener(output->queue, kAudioQueueProperty_CurrentDevice, output_route_changed, output);
    if (*status != noErr) goto failed;
    output->routeListener = true;
    for (int i = 0; i < 3; ++i) {
        *status = AudioQueueAllocateBuffer(output->queue, (UInt32)(rate / 50) * format.mBytesPerFrame, &output->buffers[i]);
        if (*status != noErr) goto failed;
    }
    output->pcm = malloc(frames * channels * sizeof(float));
    if (!output->pcm) { *status = kAudio_MemFullError; goto failed; }
    return output;
failed:
    transport_output_close(output);
    return NULL;
}

float *transport_output_pcm(RoutedPlayback *output) { return output->pcm; }

void transport_output_close(RoutedPlayback *output) {
    if (atomic_exchange(&output->active, false)) AudioQueueStop(output->queue, true);
    if (output->routeListener) {
        AudioQueueRemovePropertyListener(output->queue, kAudioQueueProperty_CurrentDevice, output_route_changed, output);
    }
    // On disposal failure, retain callback storage rather than allow a use-after-free.
    if (output->queue && AudioQueueDispose(output->queue, true) != noErr) return;
    if (output->uid) CFRelease(output->uid);
    free(output->pcm);
    free(output);
}

static uint64_t host_ns(void) { return AudioConvertHostTimeToNanos(AudioGetCurrentHostTime()); }

int32_t transport_output_start(RoutedPlayback *output, int64_t lead_ns) {
    uint64_t requested = host_ns() + (lead_ns > 0 ? (uint64_t)lead_ns : 0);
    OSStatus status = route_status(output);
    if (status != noErr) return status;
    atomic_store(&output->enqueued, output->cursor);
    atomic_store(&output->completed, false);
    atomic_store(&output->failure, noErr);
    for (int i = 0; i < 3 && atomic_load(&output->enqueued) < output->frames; ++i) {
        status = enqueue_output(output, output->buffers[i]);
        if (status != noErr) goto failed;
    }
    status = AudioQueuePrime(output->queue, 0, NULL);
    if (status != noErr) goto failed;
    status = route_status(output);
    if (status != noErr) goto failed;
    AudioTimeStamp start = {0};
    start.mHostTime = AudioConvertNanosToHostTime(requested);
    start.mFlags = kAudioTimeStampHostTimeValid;
    if (lead_ns > 0 && host_ns() >= requested) {
        status = kAudioQueueErr_CannotStart;
        goto failed;
    }
    output->startNS = requested;
    atomic_store(&output->active, true);
    status = AudioQueueStart(output->queue, lead_ns > 0 ? &start : NULL);
    if (status == noErr) return status;
failed:
    atomic_store(&output->active, false);
    atomic_store(&output->failure, status);
    AudioQueueStop(output->queue, true);
    return status;
}

static int64_t frame_position(RoutedPlayback *output) {
    int64_t frame = output->cursor;
    if (!atomic_load(&output->active)) return frame;
    AudioTimeStamp time = {0};
    if (AudioQueueGetCurrentTime(output->queue, NULL, &time, NULL) == noErr && (time.mFlags & kAudioTimeStampSampleTimeValid)) {
        if (time.mSampleTime > 0) frame += (int64_t)time.mSampleTime;
    }
    if (atomic_load(&output->loop)) return frame % output->frames;
    return frame < output->frames ? frame : output->frames;
}

void transport_output_pause(RoutedPlayback *output) {
    int64_t position = frame_position(output);
    if (atomic_exchange(&output->active, false)) {
        AudioQueueStop(output->queue, true);
    }
    output->cursor = position;
}

void transport_output_seek(RoutedPlayback *output, double seconds) {
    bool playing = transport_output_playing(output);
    transport_output_pause(output);
    output->cursor = (int64_t)llround(seconds * output->rate);
    if (playing) transport_output_start(output, 0);
}

void transport_output_loop(RoutedPlayback *output, int loop) { atomic_store(&output->loop, loop != 0); }

double transport_output_position(RoutedPlayback *output) { return (double)frame_position(output) / output->rate; }

int transport_output_playing(RoutedPlayback *output) {
    if (!atomic_load(&output->active)) return false;
    UInt32 running = 0;
    UInt32 size = sizeof(running);
    if (AudioQueueGetProperty(output->queue, kAudioQueueProperty_IsRunning, &running, &size) != noErr) return false;
    return running || (!atomic_load(&output->completed) && host_ns() < output->startNS + 100000000);
}

int32_t transport_output_check(RoutedPlayback *output) {
    OSStatus status = route_status(output);
    if (status != noErr) return status;
    status = atomic_load(&output->failure);
    if (status != noErr) return status;
    if (atomic_load(&output->active) && !atomic_load(&output->completed) && !transport_output_playing(output)) {
        return kAudioQueueErr_CannotStart;
    }
    return noErr;
}
