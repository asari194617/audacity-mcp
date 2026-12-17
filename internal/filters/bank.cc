#include "bank.h"
#include "Biquad.h"
#include <vector>

struct AudacityFilterBank {
    std::vector<ArrayOf<Biquad>> filters;
    AudacityFilterBank(int channels, int order, double rate, double cutoff, int highpass)
        : filters(channels, Biquad::CalcButterworthFilter(order, rate / 2.0, cutoff,
              highpass ? Biquad::kHighPass : Biquad::kLowPass)) {}
};

AudacityFilterBank *audacity_filter_new(int channels, int order, double rate, double cutoff, int highpass) {
    try {
        return new AudacityFilterBank(channels, order, rate, cutoff, highpass);
    } catch (...) {
        return nullptr;
    }
}

void audacity_filter_process(AudacityFilterBank *bank, float *samples, size_t frames) {
    for (size_t frame = 0; frame < frames; ++frame) {
        for (auto &channel : bank->filters) {
            float sample = *samples;
            for (auto &section : channel) {
                sample = section.ProcessOne(sample);
            }
            *samples++ = sample;
        }
    }
}

void audacity_filter_free(AudacityFilterBank *bank) {
    delete bank;
}
