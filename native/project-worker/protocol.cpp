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
    return edit;
}

Edit parseEdit(const QJsonValue& field)
{
    if (!field.isObject()) {
        throw std::runtime_error("each edit must be an object");
    }
    const auto object = field.toObject();
    const auto track = object.value("track").toInt(-1);
    if (track < 0) {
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
    std::optional<RangeEdit> rangeEdit;
    if (object.contains("range_edit")) {
        if (name || gain || pan || mute || split) {
            throw std::runtime_error("range_edit must be a separate edit operation");
        }
        rangeEdit = parseRangeEdit(object.value("range_edit"), track);
    }
    if (!name && !gain && !pan && !mute && !split && !rangeEdit) {
        throw std::runtime_error("each edit requires at least one operation");
    }
    return {track, name, gain, pan, mute, split, rangeEdit};
}

Request parseRequest(const QJsonObject& object)
{
    Request request{
        pathField(object, "input", true),
        pathField(object, "staged_project", true),
        pathField(object, "staged_wave", false),
        booleanField(object, "save_project").value_or(false),
        booleanField(object, "recover_autosave").value_or(false),
        {},
        booleanField(object, "include_clip_intervals").value_or(false),
        booleanField(object, "report_export_progress").value_or(false),
        pathField(object, "stem_snapshot", false),
        std::nullopt,
    };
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
        || ((!request.stemSnapshot.isEmpty() || request.stemTrack) && (request.saveProject || !edits.toArray().isEmpty()))) {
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
        {"supports_range_edits", true},
        {"tracks", tracks},
    };
    if (!response.stem || !response.stem->track) {
        result.insert("label_count", response.labelCount);
        result.insert("eligibility", QJsonObject{
            {"save_project", encodeEligibility(response.eligibility.saveProject)},
            {"export_wav", encodeEligibility(response.eligibility.exportWave)},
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
} // namespace project_worker
