#pragma once

#include <stddef.h>

#ifdef __cplusplus
extern "C" {
#endif
typedef struct AudacityFilterBank AudacityFilterBank;
AudacityFilterBank *audacity_filter_new(int channels, int order, double rate, double cutoff, int highpass);
void audacity_filter_process(AudacityFilterBank *bank, float *samples, size_t frames);
void audacity_filter_free(AudacityFilterBank *bank);
#ifdef __cplusplus
}
#endif
