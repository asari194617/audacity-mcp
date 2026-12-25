package testworkflow

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"runtime"
	"slices"
)

// Check aborts a standalone integration check while still running deferred cleanup.
func Check(condition bool, format string, args ...any) {
	if !condition {
		fail(fmt.Errorf(format, args...))
	}
}

func Must[T any](value T, err error) T {
	if err != nil {
		fail(err)
	}
	return value
}

func MustDo(err error) {
	if err != nil {
		fail(err)
	}
}

func fail(err error) {
	_, file, line, ok := runtime.Caller(2)
	if ok {
		panic(fmt.Errorf("%s:%d: %w", file, line, err))
	}
	panic(err)
}

func JSON(value any) string {
	return string(Must(json.Marshal(value)))
}

func Field(record map[string]any, keys ...string) any {
	var value any = record
	for _, key := range keys {
		object, ok := value.(map[string]any)
		if !ok {
			return nil
		}
		value = object[key]
	}
	return value
}

func Object(value any) map[string]any {
	object, ok := value.(map[string]any)
	Check(ok, "expected JSON object, got %v", value)
	return object
}

func Objects(value any) []map[string]any {
	list, ok := value.([]any)
	Check(ok, "expected JSON array, got %v", value)
	result := make([]map[string]any, len(list))
	for i, item := range list {
		result[i] = Object(item)
	}
	return result
}

func Strings(value any) []string {
	list, ok := value.([]any)
	Check(ok, "expected JSON array, got %v", value)
	result := make([]string, len(list))
	for i, item := range list {
		text, ok := item.(string)
		Check(ok, "expected JSON string, got %v", item)
		result[i] = text
	}
	return result
}

func ContainsAll(values []string, required ...string) bool {
	for _, value := range required {
		if !slices.Contains(values, value) {
			return false
		}
	}
	return true
}

func Exists(path string) bool {
	_, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return false
	}
	MustDo(err)
	return true
}
