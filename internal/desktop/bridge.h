#pragma once

#include <stddef.h>
#include <stdint.h>

typedef struct {
    int error;
    uintptr_t value;
} AudacityAXResult;

int audacity_trusted(int prompt);
char *audacity_metadata(void);
uintptr_t audacity_root(int pid);
int audacity_timeout(uintptr_t node, float seconds);
AudacityAXResult audacity_attribute(uintptr_t node, const char *attribute);
void audacity_retain(uintptr_t value);
void audacity_release(uintptr_t value);
int audacity_equal(uintptr_t lhs, uintptr_t rhs);
int audacity_is_element(uintptr_t value);
size_t audacity_count(uintptr_t array);
uintptr_t audacity_item(uintptr_t array, size_t index);
char *audacity_string(uintptr_t value);
int audacity_boolean(uintptr_t value);
int audacity_press(uintptr_t node, int pid, int *outcome_unknown);
