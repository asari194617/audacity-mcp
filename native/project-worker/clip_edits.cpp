// SPDX-License-Identifier: GPL-3.0-only
#include "clip_edits.h"

#include <QJsonArray>
#include <QJsonObject>
#include <QJsonValue>

#include <algorithm>
#include <cmath>
#include <cstdint>
#include <limits>
#include <stdexcept>

#include "au3-wave-track/WaveClip.h"
#include "au3-wave-track/WaveTrack.h"

#include "protocol.h"
#include "runtime.h"

namespace project_worker {
namespace {

std::optional<int> indexField(const QJsonObject& object, const char* key)
{
    const auto value = object.value(QLatin1String(key));
    if (value.isUndefined()) {
        return std::nullopt;
    }
    const auto index = value.toInt(-1);
    if (index < 0) {
        throw std::runtime_error("clip_edit indices must be nonnegative integers");
    }
    return index;
}

std::optional<double> timeField(const QJsonObject& object, const char* key)
{
    const auto value = object.value(QLatin1String(key));
    if (value.isUndefined()) {
        return std::nullopt;
    }
    const auto time = value.toDouble(-1.0);
    if (!std::isfinite(time) || time < 0) {
        throw std::runtime_error("clip_edit times must be finite nonnegative numbers");
    }
    return time;
}

ClipOperation operationField(const QJsonObject& object)
{
    const auto value = object.value("operation").toString();
    if (value == "move") {
        return ClipOperation::Move;
    }
    if (value == "trim") {
        return ClipOperation::Trim;
    }
    if (value == "duplicate") {
        return ClipOperation::Duplicate;
    }
    if (value == "join") {
        return ClipOperation::Join;
    }
    if (value == "delete") {
        return ClipOperation::Delete;
    }
    if (value == "group") {
        return ClipOperation::Group;
    }
    if (value == "ungroup") {
        return ClipOperation::Ungroup;
    }
    if (value == "rename") {
        return ClipOperation::Rename;
    }
    throw std::runtime_error("unsupported clip_edit operation");
}

bool overlaps(double leftStart, double leftEnd, double rightStart, double rightEnd)
{
    return leftStart < rightEnd && rightStart < leftEnd;
}

struct LocatedClip {
    int track;
    WaveTrack::IntervalHolder clip;
};

LocatedClip locate(const std::vector<WaveTrack*>& tracks, ClipReference reference, std::size_t editIndex)
{
    if (static_cast<std::size_t>(reference.track) >= tracks.size()) {
        throw EditError{"track_not_found", editIndex, "clip edit refers to a missing audio track"};
    }
    const auto sorted = tracks[reference.track]->SortedIntervalArray();
    if (static_cast<std::size_t>(reference.index) >= sorted.size()) {
        throw EditError{"clip_not_found", editIndex, "clip edit refers to a missing clip index"};
    }
    return {reference.track, sorted[reference.index]};
}

std::vector<LocatedClip> groupMembers(const std::vector<WaveTrack*>& tracks, const LocatedClip& selected)
{
    const auto groupId = selected.clip->GetGroupId();
    if (groupId < 0) {
        return {selected};
    }
    std::vector<LocatedClip> result;
    for (std::size_t track = 0; track < tracks.size(); ++track) {
        for (const auto& clip : tracks[track]->Intervals()) {
            if (clip->GetGroupId() == groupId) {
                result.push_back({static_cast<int>(track), clip});
            }
        }
    }
    return result;
}

int64_t newGroupId(const std::vector<WaveTrack*>& tracks, std::size_t index)
{
    int64_t maxId = -1;
    for (const auto* track : tracks) {
        for (const auto& clip : track->Intervals()) {
            maxId = std::max(maxId, clip->GetGroupId());
        }
    }
    if (maxId == std::numeric_limits<int64_t>::max()) {
        throw EditError{"invalid_clip_edit", index, "no unused clip group identity remains"};
    }
    return maxId + 1;
}

// Bound positions before multiplication so sample-grid rounding remains finite
// and every consecutive sample still has a distinct floating-point position.
double snap(double time, double rate, std::size_t index)
{
    constexpr double maxExactSample = 4503599627370496.0;
    if (!std::isfinite(time) || !std::isfinite(rate) || rate <= 0 || std::abs(time) > maxExactSample / rate) {
        throw EditError{"invalid_clip_edit", index, "clip position exceeds the track sample grid"};
    }
    return std::round(time * rate) / rate;
}

struct Placement {
    LocatedClip source;
    int track;
    double start;
    double end;
};

std::vector<Placement> placements(const std::vector<WaveTrack*>& tracks, const LocatedClip& selected,
                                  const std::vector<LocatedClip>& members, const ClipEdit& edit,
                                  std::size_t editIndex)
{
    const auto trackDelta = static_cast<int64_t>(edit.destinationTrack.value_or(selected.track)) - selected.track;
    const auto requestedStart = snap(*edit.startSeconds, selected.clip->GetRate(), editIndex);
    const auto timeDelta = requestedStart - selected.clip->GetPlayStartTime();
    std::vector<Placement> result;
    result.reserve(members.size());
    for (const auto& member : members) {
        const auto target = member.track + trackDelta;
        if (target < 0 || static_cast<uint64_t>(target) >= tracks.size()) {
            throw EditError{"track_not_found", editIndex, "clip group placement refers to a missing audio track"};
        }
        const auto* destination = tracks[target];
        const auto& clip = *member.clip;
        if (clip.NChannels() != destination->NChannels() || clip.GetRate() != destination->GetRate()) {
            throw EditError{"invalid_clip_edit", editIndex, "destination track must have the same channels and sample rate as the clip"};
        }
        const auto start = snap(clip.GetPlayStartTime() + timeDelta, clip.GetRate(), editIndex);
        const auto end = snap(start + clip.GetPlayDuration(), clip.GetRate(), editIndex);
        if (start < 0 || end <= start || clip.IsEmpty()) {
            throw EditError{"invalid_clip_edit", editIndex, "clip placement would be negative or empty"};
        }
        for (const auto& other : result) {
            if (other.track == target && overlaps(start, end, other.start, other.end)) {
                throw EditError{"clip_overlap", editIndex, "clips in the selected group would overlap"};
            }
        }
        result.push_back({member, static_cast<int>(target), start, end});
    }
    return result;
}

bool containsClip(const std::vector<LocatedClip>& members, const WaveTrack::IntervalHolder& clip)
{
    return std::any_of(members.begin(), members.end(), [&](const auto& member) { return member.clip == clip; });
}

void placeClips(const std::vector<WaveTrack*>& tracks, const LocatedClip& selected,
                const std::vector<LocatedClip>& members, const ClipEdit& edit, std::size_t index)
{
    const auto targets = placements(tracks, selected, members, edit, index);
    const auto duplicate = edit.operation == ClipOperation::Duplicate;
    // Check every target before modifying the snapshot. A move may occupy a
    // member's own former location. A duplicate must leave its sources intact.
    for (const auto& target : targets) {
        for (const auto& existing : tracks[target.track]->Intervals()) {
            if (!overlaps(target.start, target.end, existing->GetPlayStartTime(), existing->GetPlayEndTime())) {
                continue;
            }
            const auto source = containsClip(members, existing);
            if (source && !duplicate) {
                continue;
            }
            if (!edit.replaceOverlap || source || existing->GetGroupId() >= 0) {
                throw EditError{"clip_overlap", index, "clip placement overlaps an existing clip"};
            }
        }
    }
    int64_t duplicateGroupId = -1;
    if (duplicate && selected.clip->GetGroupId() >= 0) {
        duplicateGroupId = newGroupId(tracks, index);
    }
    if (!duplicate) {
        for (const auto& member : members) {
            tracks[member.track]->RemoveInterval(member.clip);
        }
    }
    // Trim/split overlapped destination audio using the native split-delete
    // implementation. Subsequent clips stay in place and hidden audio remains
    // available to surviving trimmed pieces.
    if (edit.replaceOverlap) {
        for (const auto& target : targets) {
            tracks[target.track]->SplitDelete(target.start, target.end);
        }
    }
    for (const auto& target : targets) {
        auto& track = *tracks[target.track];
        auto clip = duplicate ? track.CopyClip(*target.source.clip, true) : target.source.clip;
        if (duplicate) {
            clip->SetGroupId(duplicateGroupId);
        }
        clip->ShiftBy(target.start - clip->GetPlayStartTime());
        if (clip->GetPlayStartTime() != target.start || clip->GetPlayEndTime() != target.end) {
            throw EditError{"invalid_clip_edit", index, "clip position changed unexpectedly during sample snapping"};
        }
        const auto before = track.GetNumClips();
        track.InsertInterval(clip, false);
        if (track.GetNumClips() != before + 1 || !track.NoPlayRegionsOverlap()) {
            throw EditError{"invalid_clip_edit", index, "Audacity could not insert the clip at the requested sample boundaries"};
        }
    }
}

void trimClips(const std::vector<WaveTrack*>& tracks, const LocatedClip& selected,
               const std::vector<LocatedClip>& members, const ClipEdit& edit, std::size_t index)
{
    const auto rate = selected.clip->GetRate();
    const auto leftDelta = edit.startSeconds ? snap(*edit.startSeconds, rate, index) - selected.clip->GetPlayStartTime() : 0;
    const auto rightDelta = edit.endSeconds ? snap(*edit.endSeconds, rate, index) - selected.clip->GetPlayEndTime() : 0;
    std::vector<Placement> targets;
    targets.reserve(members.size());
    for (const auto& member : members) {
        const auto& clip = *member.clip;
        const auto clipRate = clip.GetRate();
        const auto start = snap(clip.GetPlayStartTime() + leftDelta, clipRate, index);
        const auto end = snap(clip.GetPlayEndTime() + rightDelta, clipRate, index);
        if (start < snap(clip.GetSequenceStartTime(), clipRate, index)
            || end > snap(clip.GetSequenceEndTime(), clipRate, index) || start >= end
            || (edit.startSeconds && start < 0)) {
            throw EditError{"invalid_clip_edit", index, "trim must leave a nonempty interval inside each underlying sequence"};
        }
        for (const auto& other : targets) {
            if (other.track == member.track && overlaps(start, end, other.start, other.end)) {
                throw EditError{"clip_overlap", index, "trimming the group would make its clips overlap"};
            }
        }
        for (const auto& other : tracks[member.track]->Intervals()) {
            if (!containsClip(members, other)
                && overlaps(start, end, other->GetPlayStartTime(), other->GetPlayEndTime())) {
                throw EditError{"clip_overlap", index, "trim would overlap another clip"};
            }
        }
        targets.push_back({member, member.track, start, end});
    }
    for (const auto& target : targets) {
        auto& clip = *target.source.clip;
        if (edit.startSeconds) {
            clip.SetTrimLeft(target.start - clip.GetSequenceStartTime());
        }
        if (edit.endSeconds) {
            clip.SetTrimRight(clip.GetSequenceEndTime() - target.end);
        }
        if (clip.IsEmpty() || clip.GetPlayStartTime() != target.start || clip.GetPlayEndTime() != target.end) {
            throw EditError{"invalid_clip_edit", index, "trim must leave at least two visible samples in each clip"};
        }
    }
}

void joinClips(WaveTrack& track, const ClipEdit& edit, std::size_t index)
{
    const auto clips = track.SortedIntervalArray();
    const auto last = static_cast<std::size_t>(*edit.lastIndex);
    if (last >= clips.size()) {
        throw EditError{"clip_not_found", index, "join refers to a missing last clip index"};
    }
    const auto first = static_cast<std::size_t>(edit.index);
    for (auto i = first; i <= last; ++i) {
        if (clips[i]->GetGroupId() >= 0) {
            throw EditError{"invalid_clip_edit", index, "ungroup clips before joining"};
        }
    }
    track.Join(clips[first]->GetPlayStartTime(), clips[last]->GetPlayEndTime(), {}, false);
    if (track.GetNumClips() != static_cast<int>(clips.size() - (last - first))) {
        throw EditError{"invalid_clip_edit", index, "Audacity could not join clips with different pitch or speed"};
    }
}

} // namespace

std::optional<ClipEdit> parseClipEdit(const QJsonValue& value)
{
    if (value.isUndefined()) {
        return std::nullopt;
    }
    if (!value.isObject()) {
        throw std::runtime_error("clip_edit must be an object");
    }
    const auto object = value.toObject();
    const auto index = indexField(object, "index");
    if (!index) {
        throw std::runtime_error("clip_edit requires an index");
    }
    ClipEdit edit{operationField(object), *index, indexField(object, "destination_track"),
                  timeField(object, "start_seconds"), timeField(object, "end_seconds"),
                  indexField(object, "last_index"), false, {}, {}};
    const auto name = object.value("name");
    if (edit.operation == ClipOperation::Rename) {
        constexpr qsizetype maxClipNameBytes = 1024;
        edit.name = name.toString();
        if (!name.isString() || edit.name.contains(QChar::Null)
            || edit.name.toUtf8().size() > maxClipNameBytes) {
            throw std::runtime_error("invalid clip name");
        }
    } else if (!name.isUndefined()) {
        throw std::runtime_error("clip_edit name requires the rename operation");
    }
    const auto overlap = object.value("overlap");
    if (!overlap.isUndefined()) {
        if (!overlap.isString() || (overlap.toString() != "reject" && overlap.toString() != "replace")) {
            throw std::runtime_error("clip_edit overlap must be reject or replace");
        }
        edit.replaceOverlap = overlap.toString() == "replace";
    }
    const auto members = object.value("members");
    if (!members.isUndefined()) {
        if (!members.isArray() || members.toArray().size() > 127) {
            throw std::runtime_error("clip_edit members must be an array of at most 127 references");
        }
        for (const auto& member : members.toArray()) {
            const auto reference = member.toObject();
            const auto track = indexField(reference, "track");
            const auto clip = indexField(reference, "index");
            if (!track || !clip) {
                throw std::runtime_error("clip_edit members require track and index");
            }
            edit.members.push_back({*track, *clip});
        }
    }
    const auto plain = !edit.destinationTrack && overlap.isUndefined();
    const auto noRange = !edit.startSeconds && !edit.endSeconds;
    const auto noJoinOrGroup = !edit.lastIndex && edit.members.empty();
    bool valid = false;
    switch (edit.operation) {
    case ClipOperation::Move:
    case ClipOperation::Duplicate:
        valid = edit.startSeconds && !edit.endSeconds && noJoinOrGroup;
        break;
    case ClipOperation::Trim:
        valid = plain && !noRange && noJoinOrGroup
            && (!edit.startSeconds || !edit.endSeconds || *edit.startSeconds < *edit.endSeconds);
        break;
    case ClipOperation::Join:
        valid = plain && noRange && edit.members.empty() && edit.lastIndex && *edit.lastIndex > *index;
        break;
    case ClipOperation::Delete:
    case ClipOperation::Ungroup:
        valid = plain && noRange && noJoinOrGroup;
        break;
    case ClipOperation::Rename:
        valid = plain && noRange && !edit.lastIndex && members.isUndefined();
        break;
    case ClipOperation::Group:
        valid = plain && noRange && !edit.lastIndex && !edit.members.empty();
        break;
    }
    if (!valid) {
        throw std::runtime_error("clip_edit has invalid fields for the selected operation");
    }
    return edit;
}

void applyClipEdit(const std::vector<WaveTrack*>& tracks, int trackIndex, const ClipEdit& edit, std::size_t index)
{
    const auto selected = locate(tracks, {trackIndex, edit.index}, index);
    switch (edit.operation) {
    case ClipOperation::Move:
    case ClipOperation::Duplicate:
        placeClips(tracks, selected, groupMembers(tracks, selected), edit, index);
        break;
    case ClipOperation::Trim:
        trimClips(tracks, selected, groupMembers(tracks, selected), edit, index);
        break;
    case ClipOperation::Join:
        joinClips(*tracks[trackIndex], edit, index);
        break;
    case ClipOperation::Rename:
        selected.clip->SetName(wxPath(edit.name));
        break;
    case ClipOperation::Delete:
        for (const auto& member : groupMembers(tracks, selected)) {
            tracks[member.track]->RemoveInterval(member.clip);
        }
        break;
    case ClipOperation::Group: {
        std::vector<LocatedClip> members{selected};
        for (const auto& reference : edit.members) {
            auto member = locate(tracks, reference, index);
            if (containsClip(members, member.clip)) {
                throw EditError{"invalid_clip_edit", index, "clip group contains duplicate references"};
            }
            members.push_back(std::move(member));
        }
        const auto groupId = newGroupId(tracks, index);
        for (const auto& member : members) {
            if (member.clip->GetGroupId() >= 0) {
                throw EditError{"invalid_clip_edit", index, "ungroup existing groups before creating a new group"};
            }
        }
        for (const auto& member : members) {
            member.clip->SetGroupId(groupId);
        }
        break;
    }
    case ClipOperation::Ungroup:
        for (const auto& member : groupMembers(tracks, selected)) {
            member.clip->SetGroupId(-1);
        }
        break;
    }
}

} // namespace project_worker
