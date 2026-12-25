// SPDX-License-Identifier: GPL-3.0-only
#pragma once

#include <QString>

#include <cstddef>
#include <optional>
#include <vector>

class QJsonValue;
class WaveTrack;

namespace project_worker {

enum class ClipOperation { Move, Trim, Duplicate, Join, Delete, Group, Ungroup, Rename };

struct ClipReference {
    int track;
    int index;
};

struct ClipEdit {
    ClipOperation operation;
    int index;
    std::optional<int> destinationTrack;
    std::optional<double> startSeconds;
    std::optional<double> endSeconds;
    std::optional<int> lastIndex;
    bool replaceOverlap = false;
    std::vector<ClipReference> members;
    QString name;
};

std::optional<ClipEdit> parseClipEdit(const QJsonValue& value);
void applyClipEdit(const std::vector<WaveTrack*>& tracks, int trackIndex, const ClipEdit& edit, std::size_t editIndex);

} // namespace project_worker
