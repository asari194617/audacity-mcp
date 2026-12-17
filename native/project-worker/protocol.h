// SPDX-License-Identifier: GPL-3.0-only
#pragma once

#include <QString>

#include <optional>
#include <string>
#include <vector>

namespace project_worker {
// See docs/project-worker-protocol.md for compatibility rules.
inline constexpr int protocolVersion = 1;

struct Edit {
    int track;
    std::optional<QString> name;
    std::optional<double> gainDB;
    std::optional<double> pan;
    std::optional<bool> mute;
    std::optional<double> splitAtSeconds;
};

struct Request {
    QString input;
    QString stagedProject;
    QString stagedWave;
    bool saveProject = false;
    bool recoverAutosave = false;
    std::vector<Edit> edits;
    bool includeClipIntervals = false;
    bool reportExportProgress = false;
};

struct ClipInterval {
    double startSeconds;
    double endSeconds;
};

struct Track {
    int index;
    QString name;
    int channels;
    int clipCount;
    double gainLinear;
    double pan;
    bool mute;
    double startSeconds;
    double endSeconds;
    std::optional<std::vector<ClipInterval>> clipIntervals;
    bool clipIntervalsTruncated = false;
};

struct OutputBlocker {
    const char* reason;
    std::string message;
};

struct Eligibility {
    std::optional<OutputBlocker> saveProject;
    std::optional<OutputBlocker> exportWave;
};

struct Response {
    double sampleRate;
    std::vector<Track> tracks;
    int labelCount;
    Eligibility eligibility;
};

Request readRequest(const QString& path);
void writeExportProgress(int percent);
void writeResponse(const QString& path, const Response& response);
} // namespace project_worker
