// SPDX-License-Identifier: GPL-3.0-only
#pragma once

#include <algorithm>
#include <cmath>
#include <cstdint>
#include <vector>

#include "au3-wave-track/WaveClip.h"
#include "au3-wave-track/WaveTrack.h"

#include "protocol.h"

namespace project_worker {
namespace range_edits {
inline constexpr std::int64_t maxFrames = std::int64_t{1} << 32;

inline void shiftAfter(WaveTrack& track, double at, double duration)
{
    for (const auto& clip : track.Intervals()) {
        if (clip->GetPlayStartTime() >= at - 0.25 / track.GetRate()) {
            clip->ShiftBy(duration);
        }
    }
}

inline void rippleDelete(WaveTrack& track, double start, double end)
{
    // SplitDelete preserves hidden samples. Shifting only the clips at or
    // beyond the right boundary removes the interval even when it spans gaps.
    track.SplitDelete(start, end);
    shiftAfter(track, end, start - end);
}

inline void insert(WaveTrack& track, const ::Track& selection, double at, double duration)
{
    track.SplitAt(at);
    shiftAfter(track, at, duration);
    // The copied selection may have trailing whitespace and no visible clip
    // there. Shift by the full requested duration independently of Paste.
    track.Paste(at, selection, false);
}

inline void apply(const std::vector<WaveTrack*>& tracks, int selected,
                  const RangeEdit& edit, std::size_t index)
{
    const auto invalid = [&] {
        throw EditError{"invalid_range_edit", index, "range edit bounds or track layout are invalid"};
    };
    const auto find = [&](int trackIndex) -> WaveTrack* {
        if (trackIndex < 0 || static_cast<std::size_t>(trackIndex) >= tracks.size()) {
            throw EditError{"track_not_found", index, "range edit track index is outside the project's audio tracks"};
        }
        return tracks[trackIndex];
    };
    std::vector<WaveTrack*> targets{find(selected)};
    for (const auto trackIndex : edit.additionalTracks) {
        targets.push_back(find(trackIndex));
    }
    const auto source = edit.sourceTrack ? find(*edit.sourceTrack) : nullptr;
    const auto rate = targets.front()->GetRate();
    double projectEnd = 0.0;
    for (const auto* track : tracks) {
        projectEnd = std::max(projectEnd, track->GetEndTime());
    }
    const auto frames = projectEnd * rate;
    if (!std::isfinite(rate) || rate <= 0 || !std::isfinite(frames)
        || frames < 0 || frames > maxFrames) {
        invalid();
    }
    const auto total = std::llround(frames);
    const auto ungrouped = [](const WaveTrack& track) {
        for (const auto& clip : track.Intervals()) {
            if (clip->GetGroupId() >= 0) {
                return false;
            }
        }
        return true;
    };
    if (source && !ungrouped(*source)) {
        invalid();
    }
    for (auto* track : targets) {
        if (!ungrouped(*track) || track->GetRate() != rate
            || (source && (source->GetRate() != rate || source->NChannels() != track->NChannels()))) {
            invalid();
        }
    }
    const auto round = [&](double seconds, std::int64_t bound) -> std::int64_t {
        if (seconds < 0 || seconds > static_cast<double>(bound) / rate) {
            invalid();
        }
        return std::llround(seconds * rate);
    };
    std::int64_t start = 0, end = 0, at = 0, duration = 0;
    if (edit.start) {
        start = round(*edit.start, total);
        end = round(*edit.end, total);
        duration = end - start;
    } else {
        duration = round(*edit.duration, maxFrames);
    }
    if (duration <= 0) {
        invalid();
    }
    if (edit.at) {
        at = round(*edit.at, total - (edit.type == "cut_and_paste" ? duration : 0));
    }
    if ((edit.type == "copy_from_range" || edit.type == "insert_silence") && duration > maxFrames - total) {
        invalid();
    }
    const auto t0 = start / rate, t1 = end / rate, dest = at / rate, length = duration / rate;
    // Copy each track's material before editing anything, so a source track
    // may also be one of several synchronized targets.
    std::vector<::Track::Holder> selections;
    if (edit.type == "copy_from_range" || edit.type == "cut_and_paste") {
        for (const auto* track : targets) {
            selections.push_back((source ? source : track)->Copy(t0, t1));
        }
    }
    for (std::size_t target = 0; target < targets.size(); ++target) {
        auto& track = *targets[target];
        if (edit.type == "delete") {
            rippleDelete(track, t0, t1);
        } else if (edit.type == "split_delete") {
            track.SplitDelete(t0, t1);
        } else if (edit.type == "silence") {
            track.Silence(t0, t1, {});
        } else if (edit.type == "insert_silence") {
            auto selection = std::static_pointer_cast<WaveTrack>(track.TrackEmptyCopy());
            selection->InsertSilence(0, length);
            insert(track, *selection, dest, length);
        } else if (edit.type == "copy_from_range") {
            insert(track, *selections[target], dest, length);
        } else if (edit.type == "cut_and_paste") {
            rippleDelete(track, t0, t1);
            insert(track, *selections[target], dest, length);
        }
    }
}
} // namespace range_edits
} // namespace project_worker
