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

struct Edit {
    int track;
    std::optional<QString> name;
    std::optional<double> gainDB;
    std::optional<double> pan;
    std::optional<bool> mute;
    std::optional<double> splitAtSeconds;
    std::optional<bool> solo;
    std::optional<int> createChannels;
    bool deleteTrack = false;
    bool duplicateTrack = false;
    std::optional<int> moveTo;
};

struct EditError final : std::runtime_error {
    EditError(const char* reason, std::size_t index, const char* diagnostic)
        : std::runtime_error(diagnostic), reason{reason}, index{index} {}

    const char* reason;
    std::size_t index;
};

struct AudioImport {
    QString input;
    std::optional<int> track;
    double startSeconds;
    QString name;
};

struct ImportError final : std::runtime_error {
    ImportError(const char* reason, std::size_t index, const char* diagnostic)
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
    std::optional<int> createSampleRate;
    std::vector<AudioImport> imports;
    bool floatWave = false;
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
    bool solo = false;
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
    std::optional<StemFormat> exportSource;
};

Request readRequest(const QString& path);
void writeExportProgress(int percent);
void writeResponse(const QString& path, const Response& response);
void writeEditError(const QString& path, const EditError& error);
void writeImportError(const QString& path, const ImportError& error);
} // namespace project_worker
