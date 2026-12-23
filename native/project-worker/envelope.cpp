// SPDX-License-Identifier: GPL-3.0-only
#include "envelope.h"

#include <algorithm>
#include <cmath>
#include <limits>
#include <utility>

#include "au3-mixer/Envelope.h"
#include "au3-wave-track/WaveClip.h"
#include "au3-wave-track/WaveTrack.h"

namespace project_worker {
namespace {
// Envelope stores control points in ascending sequence-local time order.
// Identical times may be present in legacy projects to represent a step.
std::pair<int, int> pointRange(const Envelope& envelope, double time)
{
    const auto count = static_cast<int>(envelope.GetNumberOfPoints());
    int start = 0;
    int end = count;
    while (start < end) {
        const auto middle = start + (end - start) / 2;
        if (envelope[middle].GetT() < time) {
            start = middle + 1;
        } else {
            end = middle;
        }
    }
    int after = start;
    while (after < count && envelope[after].GetT() == time) {
        ++after;
    }
    return {start, after};
}

bool validTime(const Envelope& envelope, double time)
{
    return std::isfinite(time) && time >= 0 && time <= envelope.GetTrackLen();
}
} // namespace

void applyEnvelopeEdit(WaveTrack& track, const EnvelopeEdit& edit, size_t editIndex)
{
    const auto clips = track.SortedIntervalArray();
    if (static_cast<size_t>(edit.clipIndex) >= clips.size()) {
        throw EditError{"invalid_envelope_point", editIndex, "envelope clip index is outside the selected track"};
    }
    auto& envelope = clips[edit.clipIndex]->GetEnvelope();
    if (!validTime(envelope, edit.timeSeconds)
        || envelope.GetNumberOfPoints() > static_cast<size_t>(std::numeric_limits<int>::max())) {
        throw EditError{"invalid_envelope_point", editIndex, "envelope point is outside the full clip sequence"};
    }
    const auto [first, after] = pointRange(envelope, edit.timeSeconds);
    if (after - first > 1) {
        throw EditError{"invalid_envelope_point", editIndex, "envelope point time is ambiguous"};
    }
    const bool exists = first != after;
    if (edit.operation == "set") {
        const auto gain = *edit.gainLinear;
        if (gain < envelope.GetMinValue() || gain > envelope.GetMaxValue()) {
            throw EditError{"invalid_envelope_point", editIndex, "gain is outside the clip envelope range"};
        }
        if (exists) {
            envelope.Delete(first);
        }
        envelope.Insert(first, EnvPoint{edit.timeSeconds, gain});
        return;
    }
    if (!exists) {
        throw EditError{"invalid_envelope_point", editIndex, "no envelope point at the specified time"};
    }
    if (edit.operation == "remove") {
        envelope.Delete(first);
        return;
    }
    const auto destination = *edit.toTimeSeconds;
    if (!validTime(envelope, destination)) {
        throw EditError{"invalid_envelope_point", editIndex, "destination is outside the full clip sequence"};
    }
    if (destination == edit.timeSeconds) {
        return;
    }
    const auto [target, targetEnd] = pointRange(envelope, destination);
    if (target != targetEnd) {
        throw EditError{"invalid_envelope_point", editIndex, "destination already has an envelope point"};
    }
    const auto gain = envelope[first].GetVal();
    envelope.Delete(first);
    const auto newIndex = target > first ? target - 1 : target;
    envelope.Insert(newIndex, EnvPoint{destination, gain});
}

EnvelopeDescription describeEnvelope(const WaveClip& clip, size_t limit)
{
    const auto& envelope = clip.GetEnvelope();
    const auto count = envelope.GetNumberOfPoints();
    const auto retained = std::min(count, limit);
    EnvelopeDescription result{
        {}, retained < count, envelope.GetTrackLen(), envelope.GetDefaultValue(), envelope.GetExponential(),
    };
    result.points.reserve(retained);
    for (size_t index = 0; index < retained; ++index) {
        const auto& point = envelope[static_cast<int>(index)];
        result.points.push_back({point.GetT(), point.GetVal()});
    }
    return result;
}
} // namespace project_worker
