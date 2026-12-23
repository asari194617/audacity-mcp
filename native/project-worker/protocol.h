// SPDX-License-Identifier: GPL-3.0-only
#pragma once

#include <QString>

#include <cstddef>
#include <optional>
#include <stdexcept>
#include <string>
#include <vector>

namespace project_worker {
// See docs/project-worker-protocol.md for compatibility rules.
inline constexpr int protocolVersion = 1;

struct EnvelopeEdit {
    int clipIndex;
    QString operation;
    double timeSeconds;
    std::optional<double> gainLinear;
    std::optional<double> toTimeSeconds;
};

struct Edit {
    int track;
    std::optional<QString> name;
    std::optional<double> gainDB;
    std::optional<double> pan;
    std::optional<bool> mute;
    std::optional<double> splitAtSeconds;
    std::optional<EnvelopeEdit> envelopeEdit;
};

struct EditError final : std::runtime_error {
    EditError(const char* reason, std::size_t index, const char* diagnostic)
        : std::runtime_error(diagnostic), reason{reason}, index{index} {}

    const char* reason;
    std::size_t index;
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
    QString stemSnapshot;
    std::optional<int> stemTrack;
    bool includeEnvelopes = false;
};

struct EnvelopePoint {
    double timeSeconds;
    double gainLinear;
};

struct EnvelopeDescription {
    std::vector<EnvelopePoint> points;
    bool truncated;
    double durationSeconds;
    double defaultGain;
    bool exponential;
};

struct ClipInterval {
    double startSeconds;
    double endSeconds;
    std::optional<EnvelopeDescription> envelope;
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

struct StemFormat {
    qint64 frames;
    int channels;
    std::optional<int> track;
};

struct Response {
    double sampleRate;
    std::vector<Track> tracks;
    int labelCount;
    Eligibility eligibility;
    std::optional<StemFormat> stem;
};

Request readRequest(const QString& path);
void writeExportProgress(int percent);
void writeResponse(const QString& path, const Response& response);
void writeEditError(const QString& path, const EditError& error);
} // namespace project_worker
