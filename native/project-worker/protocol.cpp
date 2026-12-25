// SPDX-License-Identifier: GPL-3.0-only
#include "protocol.h"

#include <QFile>
#include <QJsonArray>
#include <QJsonDocument>
#include <QJsonObject>
#include <QSaveFile>

#include <algorithm>
#include <cmath>
#include <iostream>
#include <limits>
#include <stdexcept>
#include <string>
#include <utility>

namespace project_worker {
namespace {
constexpr qsizetype maxRequestBytes = 1024 * 1024;
constexpr qsizetype maxResponseBytes = 256 * 1024;
constexpr qsizetype maxEdits = 128;
constexpr qsizetype maxNameBytes = 1024;

QString pathField(const QJsonObject& object, const char* key, bool required)
{
    const auto field = object.value(QLatin1String(key));
    if (!required && field.isUndefined()) {
        return {};
    }
    const auto path = field.toString();
    if (!field.isString() || (required && path.isEmpty()) || path.contains(QChar::Null)) {
        throw std::runtime_error(std::string("invalid worker path field ") + key);
    }
    return path;
}

std::optional<bool> booleanField(const QJsonObject& object, const char* key)
{
    const auto field = object.value(QLatin1String(key));
    if (field.isUndefined()) {
        return std::nullopt;
    }
    if (!field.isBool()) {
        throw std::runtime_error(std::string(key) + " must be a boolean");
    }
    return field.toBool();
}

std::optional<double> numericEditField(const QJsonObject& object, const char* key, double low, double high)
{
    const auto field = object.value(QLatin1String(key));
    if (field.isUndefined()) {
        return std::nullopt;
    }
    const auto value = field.toDouble();
    if (!field.isDouble() || !std::isfinite(value) || value < low || value > high) {
        throw std::runtime_error(std::string("invalid numeric edit parameter ") + key);
    }
    return value;
}

std::optional<int> integerEditField(const QJsonObject& object, const char* key, int low, int high)
{
    const auto field = numericEditField(object, key, low, high);
    if (!field) {
        return std::nullopt;
    }
    if (std::floor(*field) != *field) {
        throw std::runtime_error(std::string("invalid integer edit parameter ") + key);
    }
    return static_cast<int>(*field);
}

std::optional<EnvelopeEdit> parseEnvelopeEdit(const QJsonObject& edit)
{
    if (!edit.contains("envelope_edit")) {
        return std::nullopt;
    }
    const auto field = edit.value("envelope_edit");
    if (!field.isObject()) {
        throw std::runtime_error("envelope_edit must be an object");
    }
    const auto object = field.toObject();
    const auto clipIndex = object.value("clip_index").toInt(-1);
    const auto operation = object.value("operation").toString();
    const auto time = numericEditField(object, "time_seconds", 0, std::numeric_limits<double>::max());
    const auto gain = numericEditField(object, "gain_linear", 1e-7, 4.0);
    const auto destination = numericEditField(object, "to_time_seconds", 0, std::numeric_limits<double>::max());
    if (clipIndex < 0 || !time
        || !((operation == "set" && gain && !destination)
            || (operation == "remove" && !gain && !destination)
            || (operation == "move" && !gain && destination))) {
        throw std::runtime_error("invalid envelope_edit operation or parameters");
    }
    return EnvelopeEdit{clipIndex, operation, *time, gain, destination};
}

std::optional<ClipPitchEdit> parseClipPitch(const QJsonObject& edit)
{
    if (!edit.contains("clip_pitch")) {
        return std::nullopt;
    }
    const auto field = edit.value("clip_pitch");
    if (!field.isObject()) {
        throw std::runtime_error("clip_pitch must be an object");
    }
    const auto object = field.toObject();
    const auto index = integerEditField(object, "index", 0, std::numeric_limits<int>::max());
    if (!index) {
        throw std::runtime_error("clip_pitch requires a nonnegative integer index");
    }
    const auto pitch = numericEditField(object, "pitch_semitones", -12, 12);
    const auto tempo = numericEditField(object, "tempo_ratio", 0.5, 2);
    const auto speed = numericEditField(object, "speed_ratio", 0.5, 2);
    if ((!pitch && !tempo && !speed) || (speed && (pitch || tempo))) {
        throw std::runtime_error("clip_pitch requires a pitch or rate parameter; speed_ratio is exclusive");
    }
    return ClipPitchEdit{*index, pitch, tempo, speed};
}

RangeEdit parseRangeEdit(const QJsonValue& field, int track)
{
    if (!field.isObject()) {
        throw std::runtime_error("range_edit must be an object");
    }
    const auto object = field.toObject();
    const auto maximum = std::numeric_limits<double>::max();
    RangeEdit edit{
        object.value("type").toString(),
        numericEditField(object, "start_seconds", 0, maximum),
        numericEditField(object, "end_seconds", 0, maximum),
        numericEditField(object, "at_seconds", 0, maximum),
        numericEditField(object, "duration_seconds", 0, maximum),
        {},
        std::nullopt,
        {},
    };
    const auto rangeOnly = edit.type == "delete" || edit.type == "split_delete" || edit.type == "silence";
    const auto insert = edit.type == "insert_silence";
    const auto transfer = edit.type == "copy_from_range" || edit.type == "cut_and_paste";
    if ((!rangeOnly && !insert && !transfer)
        || ((rangeOnly || transfer) && (!edit.start || !edit.end || *edit.start >= *edit.end || edit.duration))
        || (rangeOnly && edit.at) || (transfer && !edit.at)
        || (insert && (edit.start || edit.end || !edit.at || !edit.duration || *edit.duration <= 0))) {
        throw std::runtime_error("invalid range edit parameters");
    }
    if (object.contains("additional_tracks")) {
        const auto targets = object.value("additional_tracks");
        if (!targets.isArray() || targets.toArray().size() >= maxEdits) {
            throw std::runtime_error("invalid additional_tracks");
        }
        for (const auto value : targets.toArray()) {
            const auto target = value.toInt(-1);
            if (target < 0 || target == track || std::find(edit.additionalTracks.begin(),
                    edit.additionalTracks.end(), target) != edit.additionalTracks.end()) {
                throw std::runtime_error("additional_tracks must be distinct nonnegative indices");
            }
            edit.additionalTracks.push_back(target);
        }
    }
    if (object.contains("source_track")) {
        edit.sourceTrack = object.value("source_track").toInt(-1);
        if (edit.type != "copy_from_range" || *edit.sourceTrack < 0) {
            throw std::runtime_error("invalid copy source track");
        }
    }
    if (object.contains("sync_label_tracks")) {
        const auto targets = object.value("sync_label_tracks");
        const auto indices = targets.toArray();
        if (!targets.isArray() || indices.size() > maxEdits
            || (!indices.isEmpty() && (edit.type == "split_delete" || edit.type == "silence"))) {
            throw std::runtime_error("sync_label_tracks requires a ripple deletion or insertion");
        }
        for (const auto value : indices) {
            const auto target = value.toInt(-1);
            if (target < 0 || std::find(edit.syncLabelTracks.begin(), edit.syncLabelTracks.end(), target)
                    != edit.syncLabelTracks.end()) {
                throw std::runtime_error("sync_label_tracks must be distinct nonnegative indices");
            }
            edit.syncLabelTracks.push_back(target);
        }
    }
    return edit;
}

Edit parseEdit(const QJsonValue& field)
{
    if (!field.isObject()) {
        throw std::runtime_error("each edit must be an object");
    }
    const auto object = field.toObject();
    const auto trackField = object.value("track");
    const auto track = trackField.toInt(-1);
    if (!trackField.isUndefined() && (!trackField.isDouble() || trackField.toDouble() != track)) {
        throw std::runtime_error("each edit requires a nonnegative integer track index");
    }
    auto realtimeEffect = parseRealtimeEffect(object.value("realtime_effect"));
    std::optional<QString> name;
    if (object.contains("name")) {
        name = object.value("name").toString();
        if (name->trimmed().isEmpty() || name->toUtf8().size() > maxNameBytes || name->contains(QChar::Null)) {
            throw std::runtime_error("a track name must be nonblank, NUL-free and at most 1024 bytes");
        }
    }
    const auto gain = numericEditField(object, "gain_db", -60, 36);
    const auto pan = numericEditField(object, "pan", -1, 1);
    const auto mute = booleanField(object, "mute");
    const auto split = numericEditField(object, "split_at_seconds", 0, std::numeric_limits<double>::max());
    auto clipEdit = parseClipEdit(object.value("clip_edit"));
    const auto clipPitch = parseClipPitch(object);
    const auto envelope = parseEnvelopeEdit(object);
    if (envelope && clipEdit) {
        throw std::runtime_error("envelope_edit and clip_edit require separate edits");
    }
    if (clipPitch && (clipEdit || split || envelope)) {
        throw std::runtime_error("clip_pitch and other clip operations require separate edits");
    }
    const auto solo = booleanField(object, "solo");
    const auto create = integerEditField(object, "create_channels", 1, 2);
    const auto deleting = booleanField(object, "delete").value_or(false);
    const auto duplicate = booleanField(object, "duplicate").value_or(false);
    const auto moveTo = integerEditField(object, "move_to", 0, std::numeric_limits<int>::max());
    const auto indexedOperations = int(deleting) + int(duplicate) + int(moveTo.has_value());
    const bool properties = name || gain || pan || mute || split || solo || clipEdit || clipPitch || envelope;
    std::optional<RangeEdit> rangeEdit;
    if (object.contains("range_edit")) {
        if (track < 0 || properties || realtimeEffect || create || indexedOperations) {
            throw std::runtime_error("range_edit must be a separate edit operation");
        }
        rangeEdit = parseRangeEdit(object.value("range_edit"), track);
    } else if (realtimeEffect) {
        if (properties || create || indexedOperations || (realtimeEffect->master ? track != -1 : track < 0)) {
            throw std::runtime_error("realtime effects must be separate ordered edits; use a track index only for track effects");
        }
    } else if (create) {
        if (track != -1 || indexedOperations || split || clipEdit || clipPitch || envelope) {
            throw std::runtime_error("create_channels requires no track index and only optional track properties");
        }
    } else if (track < 0) {
        throw std::runtime_error("each edit requires a nonnegative integer track index");
    } else if (!(indexedOperations || properties)) {
        throw std::runtime_error("each edit requires at least one operation");
    } else if (indexedOperations > 1 || (indexedOperations && properties)) {
        throw std::runtime_error("delete, duplicate and move_to require separate edits");
    }
    return {track, name, gain, pan, mute, split, solo, create, deleting, duplicate, moveTo, std::move(realtimeEffect), std::move(clipEdit), clipPitch, envelope, std::move(rangeEdit)};
}

AudioImport parseImport(const QJsonValue& field)
{
    if (!field.isObject()) {
        throw std::runtime_error("each import must be an object");
    }
    const auto object = field.toObject();
    std::optional<int> track;
    if (object.contains("track")) {
        track = object.value("track").toInt(-1);
        if (*track < 0) {
            throw std::runtime_error("import track must be a nonnegative audio track index");
        }
    }
    const auto name = object.value("name").toString();
    if (name.trimmed().isEmpty() || name.toUtf8().size() > maxNameBytes || name.contains(QChar::Null)) {
        throw std::runtime_error("invalid import name");
    }
    const auto start = numericEditField(object, "start_seconds", 0, 1e9).value_or(0.0);
    return {pathField(object, "input", true), track, start, name};
}

Request parseRequest(const QJsonObject& object)
{
    Request request{
        pathField(object, "input", false),
        pathField(object, "staged_project", true),
        pathField(object, "staged_wave", false),
        booleanField(object, "save_project").value_or(false),
        booleanField(object, "recover_autosave").value_or(false),
        {},
        booleanField(object, "include_clip_intervals").value_or(false),
        booleanField(object, "report_export_progress").value_or(false),
        pathField(object, "stem_snapshot", false),
        std::nullopt,
        std::nullopt,
        {},
    };
    if (object.contains("create_sample_rate")) {
        request.createSampleRate = object.value("create_sample_rate").toInt(-1);
        if (*request.createSampleRate < 1000 || *request.createSampleRate > 768000
            || !request.input.isEmpty() || request.recoverAutosave) {
            throw std::runtime_error("invalid create_sample_rate or existing project options");
        }
    } else if (request.input.isEmpty()) {
        throw std::runtime_error("invalid worker path field input");
    }
    if (object.contains("imports")) {
        const auto imports = object.value("imports");
        if (!imports.isArray() || imports.toArray().size() > 128) {
            throw std::runtime_error("imports must be an array of at most 128 audio files");
        }
        for (const auto& item : imports.toArray()) {
            request.imports.push_back(parseImport(item));
        }
    }
    request.floatWave = booleanField(object, "float_wave").value_or(false);
    if (request.floatWave && request.stagedWave.isEmpty()) {
        throw std::runtime_error("float_wave requires a staged_wave");
    }
    request.includeRealtimeEffects = booleanField(object, "include_realtime_effects").value_or(false);
    request.includeEnvelopes = booleanField(object, "include_envelopes").value_or(false);
    request.includeClipDetails = booleanField(object, "include_clip_details").value_or(false) || request.includeEnvelopes;
    request.includeClipIntervals = request.includeClipIntervals || request.includeEnvelopes;
    // An older v1 worker sees an ordinary inspection with no output paths.
    // Never allow preflight operations to be mixed with a real save or export.
    const auto preflight = object.contains("preflight_edits");
    auto edits = object.value("edits");
    if (preflight) {
        if (request.saveProject || !request.stagedWave.isEmpty() || object.contains("staged_labels") || object.contains("stem_snapshot")
            || object.contains("stem_track") || (!edits.isNull() && !edits.isUndefined())) {
            throw std::runtime_error("preflight_edits requires an inspection without edits or outputs");
        }
        edits = object.value("preflight_edits");
        if (!edits.isArray()) {
            throw std::runtime_error("preflight_edits must be an array");
        }
    }
    if (object.contains("stem_track")) {
        request.stemTrack = object.value("stem_track").toInt(-1);
        if (*request.stemTrack < 0 || request.stagedWave.isEmpty()) {
            throw std::runtime_error("stem_track requires a nonnegative index and staged_wave");
        }
    }
    if ((!request.stemSnapshot.isEmpty() && !request.stagedWave.isEmpty())
        || ((!request.stemSnapshot.isEmpty() || request.stemTrack) && (request.saveProject || !edits.toArray().isEmpty() || request.createSampleRate || !request.imports.empty()))) {
        throw std::runtime_error("stem preparation and export must be separate from saves and edits");
    }
    parseLabelRequest(object, request);
    if (edits.isNull() || edits.isUndefined()) {
        return request;
    }
    if (!edits.isArray()) {
        throw std::runtime_error("edits must be an array or null");
    }
    const auto array = edits.toArray();
    if (array.size() > maxEdits || (!array.isEmpty() && !preflight && !request.saveProject && request.stagedWave.isEmpty())) {
        throw std::runtime_error("up to 128 edits are supported, and edits require an output path");
    }
    request.edits.reserve(array.size());
    for (const auto& edit : array) {
        request.edits.push_back(parseEdit(edit));
    }
    return request;
}

QJsonObject encodeEligibility(const std::optional<OutputBlocker>& blocker)
{
    QJsonObject result{{"supported", !blocker}};
    if (blocker) {
        result.insert("reason", QString::fromLatin1(blocker->reason));
        result.insert("message", QString::fromStdString(blocker->message));
    }
    return result;
}

void writeDocument(const QString& path, const QJsonDocument& document)
{
    const auto bytes = document.toJson(QJsonDocument::Compact);
    if (bytes.size() > maxResponseBytes) {
        throw std::runtime_error("Audacity worker response exceeds 256 KiB; use a less complex project");
    }
    QSaveFile output(path);
    if (!output.open(QIODevice::WriteOnly) || output.write(bytes) != bytes.size() || !output.commit()) {
        throw std::runtime_error("cannot write worker response");
    }
}
} // namespace

Request readRequest(const QString& path)
{
    QFile file(path);
    if (!file.open(QIODevice::ReadOnly)) {
        throw std::runtime_error("cannot read worker request");
    }
    const auto bytes = file.read(maxRequestBytes + 1);
    if (bytes.size() > maxRequestBytes || file.bytesAvailable() != 0) {
        throw std::runtime_error("worker request exceeds 1 MiB");
    }
    const auto data = QJsonDocument::fromJson(bytes);
    if (!data.isObject()) {
        throw std::runtime_error("invalid worker request");
    }
    return parseRequest(data.object());
}

void writeExportProgress(int percent)
{
    std::cout << "audacity-export-progress " << percent << std::endl;
}

void writeResponse(const QString& path, const Response& response)
{
    QJsonArray tracks;
    for (const auto& track : response.tracks) {
        QJsonObject description{
            {"index", track.index},
            {"name", track.name},
            {"channels", track.channels},
            {"clip_count", track.clipCount},
            {"gain_linear", track.gainLinear},
            {"pan", track.pan},
            {"mute", track.mute},
            {"solo", track.solo},
            {"start_seconds", track.startSeconds},
            {"end_seconds", track.endSeconds},
        };
        if (track.clipIntervals) {
            QJsonArray intervals;
            for (const auto& clip : *track.clipIntervals) {
                QJsonObject interval{{"start_seconds", clip.startSeconds}, {"end_seconds", clip.endSeconds}};
                if (clip.index) {
                    interval.insert("index", *clip.index);
                    interval.insert("clip_id", clip.clipId);
                    interval.insert("name", clip.name);
                    interval.insert("sequence_start_seconds", *clip.sequenceStartSeconds);
                    interval.insert("sequence_end_seconds", *clip.sequenceEndSeconds);
                    if (!clip.groupId.isEmpty()) {
                        interval.insert("group_id", clip.groupId);
                    }
                }
                if (clip.pitchSemitones != 0) {
                    interval.insert("pitch_semitones", clip.pitchSemitones);
                }
                if (clip.stretchRatio != 1) {
                    interval.insert("stretch_ratio", clip.stretchRatio);
                }
                if (clip.envelope) {
                    const auto& envelope = *clip.envelope;
                    QJsonArray points;
                    for (const auto& point : envelope.points) {
                        points.append(QJsonObject{
                            {"time_seconds", point.timeSeconds},
                            {"gain_linear", point.gainLinear},
                        });
                    }
                    interval.insert("envelope_points", points);
                    interval.insert("envelope_duration_seconds", envelope.durationSeconds);
                    interval.insert("envelope_default_gain", envelope.defaultGain);
                    interval.insert("envelope_interpolation", envelope.exponential ? "exponential" : "linear");
                    if (envelope.truncated) {
                        interval.insert("envelope_points_truncated", true);
                    }
                }
                intervals.append(interval);
            }
            description.insert("clip_intervals", intervals);
            if (track.clipIntervalsTruncated) {
                description.insert("clip_intervals_truncated", true);
            }
        }
        if (track.realtimeEffects) {
            description.insert("realtime_effects", *track.realtimeEffects);
        }
        tracks.append(description);
    }
    QJsonObject result{
        {"sample_rate", response.sampleRate},
        {"supports_preflight_edits", true},
        {"supports_project_imports", true},
        {"supports_range_edits", true},
        {"supports_range_edit_label_sync", true},
        {"supports_realtime_effects", true},
        {"supports_track_edits", true},
        {"supports_clip_edits", true},
        {"supports_clip_names", true},
        {"supports_clip_pitch_speed", true},
        {"supports_envelope_edits", true},
        {"tracks", tracks},
    };
    if (!response.stem || !response.stem->track) {
        result.insert("label_count", response.labelCount);
        result.insert("eligibility", QJsonObject{
            {"save_project", encodeEligibility(response.eligibility.saveProject)},
            {"export_wav", encodeEligibility(response.eligibility.exportWave)},
        });
    }
    if (response.exportSource) {
        result.insert("export_source", QJsonObject{
            {"frames", response.exportSource->frames},
            {"channels", response.exportSource->channels},
            {"sample_rate", static_cast<qint64>(std::llround(response.sampleRate))},
            {"encoding", "float32"},
        });
    }
    if (response.masterRealtimeEffects) {
        result.insert("master_realtime_effects", *response.masterRealtimeEffects);
    }
    if (response.stem) {
        const auto& stem = *response.stem;
        QJsonObject format{{"frames", stem.frames}, {"channels", stem.channels}};
        if (stem.track) {
            format.insert("track", *stem.track);
        }
        result.insert("stem", format);
    }
    encodeLabelResponse(response, result);
    writeDocument(path, QJsonDocument(result));
}

void writeEditError(const QString& path, const EditError& error)
{
    const QJsonObject detail{
        {"reason", QString::fromLatin1(error.reason)},
        {"edit_index", static_cast<int>(error.index)},
    };
    writeDocument(path, QJsonDocument(QJsonObject{{"error", detail}}));
}
void writeImportError(const QString& path, const ImportError& error)
{
    const QJsonObject detail{
        {"reason", QString::fromLatin1(error.reason)},
        {"import_index", static_cast<int>(error.index)},
    };
    writeDocument(path, QJsonDocument(QJsonObject{{"error", detail}}));
}

void writeExportError(const QString& path, const ExportError& error)
{
    const QJsonObject detail{{"reason", QString::fromLatin1(error.reason)}};
    writeDocument(path, QJsonDocument(QJsonObject{{"error", detail}}));
}
} // namespace project_worker
