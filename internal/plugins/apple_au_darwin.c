//go:build darwin && cgo

#include "apple_au.h"

#include <AudioToolbox/AudioToolbox.h>
#include <CoreFoundation/CoreFoundation.h>
#include <stdlib.h>
#include <string.h>

#define BLOCK_FRAMES 4096
#define MAX_CHANNELS 2
#define MAX_PARAMETERS 256

struct MCPAU {
    AudioUnit unit;
    UInt32 channels;
    UInt32 frames;
    Float64 sampleTime;
    int initialized;
    float input[MAX_CHANNELS][BLOCK_FRAMES];
    float output[MAX_CHANNELS][BLOCK_FRAMES];
};

static OSStatus inputCallback(void *context, AudioUnitRenderActionFlags *flags,
                              const AudioTimeStamp *timestamp, UInt32 bus,
                              UInt32 frames, AudioBufferList *data) {
    MCPAU *host = context;
    if (bus != 0 || !data || data->mNumberBuffers != host->channels || frames > host->frames) {
        return kAudio_ParamError;
    }
    UInt32 offset = 0;
    if (timestamp->mFlags & kAudioTimeStampSampleTimeValid) {
        Float64 sampleOffset = timestamp->mSampleTime - host->sampleTime;
        if (sampleOffset < 0 || sampleOffset > host->frames - frames) {
            return kAudio_ParamError;
        }
        offset = (UInt32)sampleOffset;
    }
    for (UInt32 channel = 0; channel < host->channels; channel++) {
        AudioBuffer *buffer = &data->mBuffers[channel];
        UInt32 bytes = frames * sizeof(float);
        if (buffer->mData) {
            if (buffer->mDataByteSize < bytes) return kAudio_ParamError;
            memcpy(buffer->mData, host->input[channel] + offset, bytes);
        } else {
            buffer->mData = host->input[channel] + offset;
        }
        buffer->mDataByteSize = bytes;
        buffer->mNumberChannels = 1;
    }
    return noErr;
}

int32_t mcp_au_open(uint32_t manufacturer, uint32_t subtype, double rate, uint32_t channels, MCPAU **out) {
    *out = NULL;
    if (channels < 1 || channels > MAX_CHANNELS) return kAudio_ParamError;
    AudioComponentDescription description = {kAudioUnitType_Effect, subtype, manufacturer, 0, 0};
    AudioComponent component = AudioComponentFindNext(NULL, &description);
    if (!component) return kAudioUnitErr_InvalidProperty;
    // Avoid silently selecting one of multiple installed custom components.
    if (manufacturer != kAudioUnitManufacturer_Apple && AudioComponentFindNext(component, &description)) return kAudio_ParamError;
    MCPAU *host = calloc(1, sizeof(*host));
    if (!host) return kAudio_ParamError;
    host->channels = channels;
    OSStatus status = AudioComponentInstanceNew(component, &host->unit);
    if (status) goto fail;
    AudioStreamBasicDescription format = {
        .mSampleRate = rate,
        .mFormatID = kAudioFormatLinearPCM,
        .mFormatFlags = kAudioFormatFlagIsFloat | kAudioFormatFlagIsPacked | kAudioFormatFlagsNativeEndian | kAudioFormatFlagIsNonInterleaved,
        .mBytesPerPacket = sizeof(float),
        .mFramesPerPacket = 1,
        .mBytesPerFrame = sizeof(float),
        .mChannelsPerFrame = channels,
        .mBitsPerChannel = 32,
    };
    status = AudioUnitSetProperty(host->unit, kAudioUnitProperty_StreamFormat, kAudioUnitScope_Input, 0, &format, sizeof(format));
    if (status) goto fail;
    status = AudioUnitSetProperty(host->unit, kAudioUnitProperty_StreamFormat, kAudioUnitScope_Output, 0, &format, sizeof(format));
    if (status) goto fail;
    UInt32 maxFrames = BLOCK_FRAMES;
    status = AudioUnitSetProperty(host->unit, kAudioUnitProperty_MaximumFramesPerSlice, kAudioUnitScope_Global, 0, &maxFrames, sizeof(maxFrames));
    if (status) goto fail;
    AURenderCallbackStruct callback = {inputCallback, host};
    status = AudioUnitSetProperty(host->unit, kAudioUnitProperty_SetRenderCallback, kAudioUnitScope_Input, 0, &callback, sizeof(callback));
    if (status) goto fail;
    status = AudioUnitInitialize(host->unit);
    if (status) goto fail;
    host->initialized = 1;
    *out = host;
    return noErr;
fail:
    mcp_au_close(host);
    return status;
}

void mcp_au_close(MCPAU *host) {
    if (!host) return;
    if (host->initialized) AudioUnitUninitialize(host->unit);
    if (host->unit) AudioComponentInstanceDispose(host->unit);
    free(host);
}

int32_t mcp_au_parameter_count(MCPAU *host, uint32_t *count) {
    UInt32 size = 0;
    OSStatus status = AudioUnitGetPropertyInfo(host->unit, kAudioUnitProperty_ParameterList, kAudioUnitScope_Global, 0, &size, NULL);
    if (status) return status;
    if (size % sizeof(AudioUnitParameterID) != 0 || size / sizeof(AudioUnitParameterID) > MAX_PARAMETERS) return kAudio_ParamError;
    *count = size / sizeof(AudioUnitParameterID);
    return noErr;
}

int32_t mcp_au_parameters(MCPAU *host, MCPAUParameter *parameters, uint32_t count) {
    if (!count) return noErr;
    if (count > MAX_PARAMETERS) return kAudio_ParamError;
    AudioUnitParameterID ids[MAX_PARAMETERS];
    UInt32 size = count * sizeof(AudioUnitParameterID);
    OSStatus status = AudioUnitGetProperty(host->unit, kAudioUnitProperty_ParameterList, kAudioUnitScope_Global, 0, ids, &size);
    if (status) return status;
    if (size != count * sizeof(AudioUnitParameterID)) return kAudio_ParamError;
    for (UInt32 index = 0; index < count; index++) {
        AudioUnitParameterInfo info = {0};
        size = sizeof(info);
        status = AudioUnitGetProperty(host->unit, kAudioUnitProperty_ParameterInfo, kAudioUnitScope_Global, ids[index], &info, &size);
        if (status) return status;
        MCPAUParameter *dest = &parameters[index];
        memset(dest, 0, sizeof(*dest));
        dest->id = ids[index];
        dest->minimum = info.minValue;
        dest->maximum = info.maxValue;
        dest->defaultValue = info.defaultValue;
        dest->unit = info.unit;
        dest->writable = (info.flags & kAudioUnitParameterFlag_IsWritable) != 0;
        if ((info.flags & kAudioUnitParameterFlag_HasCFNameString) && info.cfNameString) {
            CFStringGetCString(info.cfNameString, dest->name, sizeof(dest->name), kCFStringEncodingUTF8);
            if (info.flags & kAudioUnitParameterFlag_CFNameRelease) CFRelease(info.cfNameString);
        } else {
            memcpy(dest->name, info.name, sizeof(info.name));
        }
    }
    return noErr;
}

static OSStatus factoryPresets(MCPAU *host, CFArrayRef *array) {
    *array = NULL;
    UInt32 size = sizeof(*array);
    OSStatus status = AudioUnitGetProperty(host->unit, kAudioUnitProperty_FactoryPresets, kAudioUnitScope_Global, 0, array, &size);
    // Some Audio Units do not expose factory presets.
    if (status == kAudioUnitErr_InvalidProperty) return noErr;
    return status;
}

int32_t mcp_au_presets(MCPAU *host, MCPAUPreset *presets, uint32_t capacity, uint32_t *count) {
    *count = 0;
    CFArrayRef array = NULL;
    OSStatus status = factoryPresets(host, &array);
    if (status || !array) return status;
    CFIndex size = CFArrayGetCount(array);
    if (size < 0 || size > capacity) {
        CFRelease(array);
        return kAudio_ParamError;
    }
    for (CFIndex index = 0; index < size; index++) {
        const AUPreset *preset = CFArrayGetValueAtIndex(array, index);
        presets[index].number = preset->presetNumber;
        memset(presets[index].name, 0, sizeof(presets[index].name));
        if (preset->presetName) CFStringGetCString(preset->presetName, presets[index].name, sizeof(presets[index].name), kCFStringEncodingUTF8);
    }
    *count = (uint32_t)size;
    CFRelease(array);
    return noErr;
}

int32_t mcp_au_set_preset(MCPAU *host, int32_t number) {
    CFArrayRef array = NULL;
    OSStatus status = factoryPresets(host, &array);
    if (status) return status;
    if (!array) return kAudio_ParamError;
    status = kAudio_ParamError;
    for (CFIndex index = 0; index < CFArrayGetCount(array); index++) {
        const AUPreset *preset = CFArrayGetValueAtIndex(array, index);
        if (preset->presetNumber == number) {
            status = AudioUnitSetProperty(host->unit, kAudioUnitProperty_PresentPreset, kAudioUnitScope_Global, 0, preset, sizeof(*preset));
            break;
        }
    }
    CFRelease(array);
    return status;
}

int32_t mcp_au_set_parameter(MCPAU *host, uint32_t id, float value) {
    return AudioUnitSetParameter(host->unit, id, kAudioUnitScope_Global, 0, value, 0);
}

int32_t mcp_au_render(MCPAU *host, float *samples, uint32_t frames) {
    if (frames == 0 || frames > BLOCK_FRAMES) return kAudio_ParamError;
    host->frames = frames;
    for (UInt32 channel = 0; channel < host->channels; channel++) {
        for (UInt32 frame = 0; frame < frames; frame++) {
            host->input[channel][frame] = samples[frame * host->channels + channel];
        }
    }
    struct {
        UInt32 count;
        AudioBuffer buffers[MAX_CHANNELS];
    } output = {0};
    output.count = host->channels;
    for (UInt32 channel = 0; channel < host->channels; channel++) {
        output.buffers[channel].mNumberChannels = 1;
        output.buffers[channel].mDataByteSize = frames * sizeof(float);
        output.buffers[channel].mData = host->output[channel];
    }
    AudioTimeStamp timestamp = {0};
    timestamp.mFlags = kAudioTimeStampSampleTimeValid;
    timestamp.mSampleTime = host->sampleTime;
    AudioUnitRenderActionFlags flags = 0;
    OSStatus status = AudioUnitRender(host->unit, &flags, &timestamp, 0, frames, (AudioBufferList *)&output);
    if (status) return status;
    for (UInt32 channel = 0; channel < host->channels; channel++) {
        AudioBuffer buffer = output.buffers[channel];
        if (!buffer.mData || buffer.mNumberChannels != 1 || buffer.mDataByteSize < frames * sizeof(float)) return kAudio_ParamError;
        const float *data = buffer.mData;
        for (UInt32 frame = 0; frame < frames; frame++) {
            samples[frame * host->channels + channel] = (flags & kAudioUnitRenderAction_OutputIsSilence) ? 0.0f : data[frame];
        }
    }
    host->sampleTime += frames;
    return noErr;
}
