// SPDX-License-Identifier: GPL-3.0-only
#pragma once

#include <QString>

#include "labels.h"

#include "realtime-effects.h"

#include <cstddef>
#include <optional>
#include <stdexcept>
#include <string>
#include <vector>

#include "clip_edits.h"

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

struct ClipPitchEdit {
    int index;
    std::optional<double> pitchSemitones;
    std::optional<double> tempoRatio;
    std::optional<double> speedRatio;
};

struct RangeEdit {
    QString type;
    std::optional<double> start;
    std::optional<double> end;
    std::optional<double> at;
    std::optional<double> duration;
    std::vector<int> additionalTracks;
    std::optional<int> sourceTrack;
    std::vector<int> syncLabelTracks;
};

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
    std::optional<RealtimeEffectEdit> realtimeEffect;
    std::optional<ClipEdit> clipEdit;
    std::optional<ClipPitchEdit> clipPitch;
    std::optional<EnvelopeEdit> envelopeEdit;
    std::optional<RangeEdit> rangeEdit;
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
    bool includeRealtimeEffects = false;
    bool includeClipDetails = false;
    bool includeEnvelopes = false;
    bool includeLabels = false;
    std::optional<int> labelTrack = std::nullopt;
    int labelOffset = 0;
    std::optional<int> labelLimit = std::nullopt;
    bool labelDryRun = false;
    std::vector<LabelEdit> labelEdits{};
    QString stagedLabels{};
    std::optional<int> exportLabelTrack = std::nullopt;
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
    std::optional<int> index;
    QString clipId;
    QString name;
    std::optional<double> sequenceStartSeconds;
    std::optional<double> sequenceEndSeconds;
    QString groupId;
    double pitchSemitones = 0;
    double stretchRatio = 1;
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
    bool solo = false;
    std::optional<QJsonObject> realtimeEffects;
};

struct OutputBlocker {
    const char* reason;
    std::string message;
};

struct ExportError final : std::runtime_error {
    explicit ExportError(const OutputBlocker& blocker)
        : std::runtime_error(blocker.message), reason{blocker.reason} {}

    const char* reason;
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
    std::optional<QJsonObject> masterRealtimeEffects;
    std::optional<std::vector<LabelTrackDescription>> labelTracks = std::nullopt;
    bool labelTracksTruncated = false;
};

Request readRequest(const QString& path);
void writeExportProgress(int percent);
void writeResponse(const QString& path, const Response& response);
void writeEditError(const QString& path, const EditError& error);
void writeImportError(const QString& path, const ImportError& error);
void writeExportError(const QString& path, const ExportError& error);
} // namespace project_worker
