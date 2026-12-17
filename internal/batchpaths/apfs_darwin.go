//go:build cgo

package batchpaths

/*
#cgo LDFLAGS: -framework CoreFoundation
#include <CoreFoundation/CoreFoundation.h>
#include <stdbool.h>
#include <stdlib.h>

static char *normalized_name(const char *bytes, CFIndex size, bool fold_case) {
	CFStringRef source = CFStringCreateWithBytes(NULL, (const UInt8 *)bytes, size, kCFStringEncodingUTF8, false);
	if (source == NULL) {
		return NULL;
	}
	CFMutableStringRef name = CFStringCreateMutableCopy(NULL, 0, source);
	CFRelease(source);
	if (name == NULL) {
		return NULL;
	}
	CFStringNormalize(name, kCFStringNormalizationFormD);
	if (fold_case) {
		CFStringFold(name, kCFCompareCaseInsensitive, NULL);
		CFStringNormalize(name, kCFStringNormalizationFormD);
	}

	CFIndex capacity = CFStringGetMaximumSizeForEncoding(CFStringGetLength(name), kCFStringEncodingUTF8) + 1;
	char *result = malloc(capacity);
	if (result != NULL && !CFStringGetCString(name, result, capacity, kCFStringEncodingUTF8)) {
		free(result);
		result = NULL;
	}
	CFRelease(name);
	return result;
}
*/
import "C"

import "unsafe"

func apfsName(name string, foldCase bool) (string, bool) {
	bytes := C.CString(name)
	defer C.free(unsafe.Pointer(bytes))
	normalized := C.normalized_name(bytes, C.CFIndex(len(name)), C.bool(foldCase))
	if normalized == nil {
		return "", false
	}
	defer C.free(unsafe.Pointer(normalized))
	return C.GoString(normalized), true
}
