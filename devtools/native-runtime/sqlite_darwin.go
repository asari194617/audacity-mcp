//go:build cgo

package main

/*
#include <dlfcn.h>
#include <stdlib.h>

static const char *sqlite_text(void *library, const char *symbol) {
	const char *(*get_text)(void) = dlsym(library, symbol);
	if (get_text == NULL) {
		return NULL;
	}
	return get_text();
}

static int sqlite_has_compile_option(void *library, const char *option) {
	int (*option_used)(const char *) = dlsym(library, "sqlite3_compileoption_used");
	return option_used != NULL && option_used(option);
}
*/
import "C"

import (
	"fmt"
	"runtime"
	"unsafe"
)

func sqliteLibraryInfo(path string) (string, string, error) {
	// dlerror reports the calling thread's latest loader error.
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	filename := C.CString(path)
	defer C.free(unsafe.Pointer(filename))
	library := C.dlopen(filename, C.RTLD_LOCAL|C.RTLD_NOW)
	if library == nil {
		return "", "", fmt.Errorf("load SQLite %s: %s", path, C.GoString(C.dlerror()))
	}
	defer C.dlclose(library)
	option := C.CString(fmt.Sprintf("MAX_EXPR_DEPTH=%d", sqliteMaxExpressionDepth))
	defer C.free(unsafe.Pointer(option))
	if C.sqlite_has_compile_option(library, option) == 0 {
		return "", "", fmt.Errorf("loaded SQLite does not enforce the default expression-depth limit of %d", sqliteMaxExpressionDepth)
	}
	version, err := sqliteSymbol(library, "sqlite3_libversion")
	if err != nil {
		return "", "", err
	}
	sourceID, err := sqliteSymbol(library, "sqlite3_sourceid")
	return version, sourceID, err
}

func sqliteSymbol(library unsafe.Pointer, name string) (string, error) {
	symbol := C.CString(name)
	defer C.free(unsafe.Pointer(symbol))
	value := C.sqlite_text(library, symbol)
	if value == nil {
		return "", fmt.Errorf("read SQLite symbol %s: %s", name, C.GoString(C.dlerror()))
	}
	return C.GoString(value), nil
}
