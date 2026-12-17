//go:build darwin && cgo

#import <AppKit/AppKit.h>
#import <ApplicationServices/ApplicationServices.h>
#include <libproc.h>
#include <stdlib.h>
#include <string.h>
#include "bridge.h"

static NSString *const bundleID = @"org.audacityteam.audacity4";

static id versionAtURL(NSURL *url) {
    if (!url) return [NSNull null];
    id version = [[NSBundle bundleWithURL:url] objectForInfoDictionaryKey:@"CFBundleShortVersionString"];
    return [version isKindOfClass:[NSString class]] ? version : [NSNull null];
}

static NSTimeInterval launchTime(NSRunningApplication *app) {
    // AppKit can omit launchDate for an executable started directly from a shell.
    // Prefer the kernel's process start time so observations still detect PID reuse.
    struct proc_bsdinfo info = {0};
    int size = (int)sizeof(info);
    if (proc_pidinfo(app.processIdentifier, PROC_PIDTBSDINFO, 0, &info, size) == size &&
        info.pbi_start_tvsec != 0) {
        return (NSTimeInterval)info.pbi_start_tvsec - NSTimeIntervalSince1970 +
               (NSTimeInterval)info.pbi_start_tvusec / 1000000.0;
    }
    return app.launchDate.timeIntervalSinceReferenceDate;
}

char *audacity_metadata(void) {
    @autoreleasepool {
        NSArray *instances = [NSRunningApplication runningApplicationsWithBundleIdentifier:bundleID];
        NSMutableArray *running = [NSMutableArray array];
        for (NSRunningApplication *app in instances) {
            if (!app.terminated) {
                [running addObject:@{
                    @"PID": @(app.processIdentifier),
                    @"Version": versionAtURL(app.bundleURL),
                    @"LaunchTime": @(launchTime(app)),
                    @"Active": @(app.active),
                }];
            }
        }
        NSURL *url = [[NSWorkspace sharedWorkspace] URLForApplicationWithBundleIdentifier:bundleID];
        NSDictionary *metadata = @{@"Version": versionAtURL(url), @"Apps": running};
        NSData *data = [NSJSONSerialization dataWithJSONObject:metadata options:0 error:NULL];
        if (!data) return NULL;
        char *buffer = malloc(data.length + 1);
        if (!buffer) return NULL;
        memcpy(buffer, data.bytes, data.length);
        buffer[data.length] = '\0';
        return buffer;
    }
}

int audacity_trusted(int prompt) {
    @autoreleasepool {
        if (prompt) {
            NSDictionary *options = @{(NSString *)kAXTrustedCheckOptionPrompt: @YES};
            return AXIsProcessTrustedWithOptions((CFDictionaryRef)options);
        }
        return AXIsProcessTrusted();
    }
}

uintptr_t audacity_root(int pid) {
    return (uintptr_t)AXUIElementCreateApplication(pid);
}

int audacity_timeout(uintptr_t node, float seconds) {
    return AXUIElementSetMessagingTimeout((AXUIElementRef)node, seconds);
}

AudacityAXResult audacity_attribute(uintptr_t node, const char *attribute) {
    CFStringRef name = CFStringCreateWithCString(NULL, attribute, kCFStringEncodingUTF8);
    if (!name) return (AudacityAXResult){kAXErrorIllegalArgument, 0};
    CFTypeRef value = NULL;
    AXError error = AXUIElementCopyAttributeValue((AXUIElementRef)node, name, &value);
    CFRelease(name);
    if (error == kAXErrorAttributeUnsupported || error == kAXErrorNoValue) {
        return (AudacityAXResult){kAXErrorSuccess, 0};
    }
    return (AudacityAXResult){error, (uintptr_t)value};
}

void audacity_retain(uintptr_t value) {
    CFRetain((CFTypeRef)value);
}

void audacity_release(uintptr_t value) {
    if (value) CFRelease((CFTypeRef)value);
}

int audacity_equal(uintptr_t lhs, uintptr_t rhs) {
    return CFEqual((CFTypeRef)lhs, (CFTypeRef)rhs);
}

int audacity_is_element(uintptr_t value) {
    return value && CFGetTypeID((CFTypeRef)value) == AXUIElementGetTypeID();
}

size_t audacity_count(uintptr_t array) {
    CFTypeRef type = (CFTypeRef)array;
    return type && CFGetTypeID(type) == CFArrayGetTypeID()
        ? (size_t)CFArrayGetCount((CFArrayRef)type) : 0;
}

uintptr_t audacity_item(uintptr_t array, size_t index) {
    return (uintptr_t)CFArrayGetValueAtIndex((CFArrayRef)array, (CFIndex)index);
}

char *audacity_string(uintptr_t value) {
    @autoreleasepool {
        CFTypeRef type = (CFTypeRef)value;
        if (!type || CFGetTypeID(type) != CFStringGetTypeID()) return NULL;
        const char *utf8 = [(NSString *)type UTF8String];
        return utf8 ? strdup(utf8) : NULL;
    }
}

int audacity_boolean(uintptr_t value) {
    CFTypeRef type = (CFTypeRef)value;
    if (!type || CFGetTypeID(type) != CFBooleanGetTypeID()) return -1;
    return CFBooleanGetValue((CFBooleanRef)type);
}

int audacity_press(uintptr_t node, int pid, int *outcome_unknown) {
    pid_t actualPID = 0;
    AXError error = AXUIElementGetPid((AXUIElementRef)node, &actualPID);
    if (error != kAXErrorSuccess) return error;
    if (actualPID != pid) return 1;
    error = AXUIElementPerformAction((AXUIElementRef)node, kAXPressAction);
    switch (error) {
        case kAXErrorSuccess:
        case kAXErrorActionUnsupported:
        case kAXErrorIllegalArgument:
        case kAXErrorInvalidUIElement:
        case kAXErrorAPIDisabled:
        case kAXErrorNotImplemented:
            break;
        default:
            // The caller may have timed out while the action was running.
            *outcome_unknown = 1;
    }
    return error;
}
