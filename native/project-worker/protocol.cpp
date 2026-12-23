// SPDX-License-Identifier: GPL-3.0-only
#include "protocol.h"

#include <QFile>
#include <QJsonArray>
#include <QJsonDocument>
#include <QJsonObject>
#include <QSaveFile>

#include <cmath>
#include <iostream>
#include <limits>
#include <stdexcept>
#include <string>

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

Edit parseEdit(const QJsonValue& field)
{
    if (!field.isObject()) {
        throw std::runtime_error("each edit must be an object");
    }
    const auto object = field.toObject();
    const auto trackField = object.value("track");
    const auto track = trackField.isUndefined() ? -1 : trackField.toInt(-2);
    if (track < -1) {
        throw std::runtime_error("each edit requires a nonnegative integer track index");
    }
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
    const auto solo = booleanField(object, "solo");
    const auto create = integerEditField(object, "create_channels", 1, 2);
    const auto deleting = booleanField(object, "delete").value_or(false);
    const auto duplicate = booleanField(object, "duplicate").value_or(false);
    const auto moveTo = integerEditField(object, "move_to", 0, std::numeric_limits<int>::max());
    const auto indexedOperations = int(deleting) + int(duplicate) + int(moveTo.has_value());
    const bool properties = name || gain || pan || mute || split || solo;
    if (create) {
        if (track != -1 || indexedOperations || split) {
            throw std::runtime_error("create_channels requires no track index and only optional track properties");
        }
    } else if (track < 0) {
        throw std::runtime_error("each edit requires a nonnegative integer track index");
    } else if (!(indexedOperations || properties)) {
        throw std::runtime_error("each edit requires at least one operation");
    } else if (indexedOperations > 1 || (indexedOperations && properties)) {
        throw std::runtime_error("delete, duplicate and move_to require separate edits");
    }
    return {track, name, gain, pan, mute, split, solo, create, deleting, duplicate, moveTo};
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
    // An older v1 worker sees an ordinary inspection with no output paths.
    // Never allow preflight operations to be mixed with a real save or export.
    const auto preflight = object.contains("preflight_edits");
    auto edits = object.value("edits");
    if (preflight) {
        if (request.saveProject || !request.stagedWave.isEmpty() || object.contains("stem_snapshot")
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
            for (const auto& [start, end] : *track.clipIntervals) {
                intervals.append(QJsonObject{{"start_seconds", start}, {"end_seconds", end}});
            }
            description.insert("clip_intervals", intervals);
            if (track.clipIntervalsTruncated) {
                description.insert("clip_intervals_truncated", true);
            }
        }
        tracks.append(description);
    }
    QJsonObject result{
        {"sample_rate", response.sampleRate},
        {"supports_preflight_edits", true},
        {"supports_project_imports", true},
        {"supports_track_edits", true},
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
    if (response.stem) {
        const auto& stem = *response.stem;
        QJsonObject format{{"frames", stem.frames}, {"channels", stem.channels}};
        if (stem.track) {
            format.insert("track", *stem.track);
        }
        result.insert("stem", format);
    }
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
} // namespace project_worker
