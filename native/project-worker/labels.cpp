// SPDX-License-Identifier: GPL-3.0-only
#include "labels.h"

#include <QJsonArray>
#include <QJsonDocument>
#include <QJsonObject>
#include <QSaveFile>

#include <cmath>
#include <limits>
#include <utility>

#include "au3-label-track/LabelTrack.h"
#include "au3-project/Project.h"
#include "protocol.h"
#include "runtime.h"

namespace project_worker {
namespace {
constexpr qsizetype maxTextBytes = 8192;
constexpr qsizetype maxTrackNameBytes = 1024;
constexpr qsizetype maxEdits = 128;
constexpr qsizetype maxImportedRecords = 1024;
constexpr qsizetype maxImportedTextBytes = 128 * 1024;
constexpr qsizetype maxInspectedTracks = 128;
constexpr qsizetype maxInspectedRecords = 256;
constexpr qsizetype maxInspectionBytes = 16 * 1024;

bool optionalBool(const QJsonObject& object, const char* key)
{
    const auto value = object.value(key);
    if (!value.isUndefined() && !value.isBool()) {
        throw std::runtime_error("invalid label request boolean");
    }
    return value.toBool();
}

std::optional<int> optionalIndex(const QJsonObject& object, const char* key)
{
    const auto value = object.value(key);
    if (value.isUndefined() || value.isNull()) {
        return std::nullopt;
    }
    if (value.toInt(-1) < 0) {
        throw std::runtime_error("invalid label index");
    }
    return value.toInt();
}

bool validText(const QString& text)
{
    return text.toUtf8().size() <= maxTextBytes && !text.contains(QChar::Null)
        && !text.contains('\t') && !text.contains('\r') && !text.contains('\n');
}

std::optional<double> optionalFrequency(const QJsonObject& object, const char* key)
{
    const auto field = object.value(key);
    if (field.isUndefined()) {
        return std::nullopt;
    }
    const auto frequency = field.toDouble(-2);
    if (!std::isfinite(frequency) || (frequency < 0 && frequency != -1)) {
        throw std::runtime_error("invalid label frequency");
    }
    return frequency;
}

LabelRecord parseRecord(const QJsonObject& object)
{
    const auto start = object.value("start_seconds").toDouble(-1);
    const auto end = object.value("end_seconds").toDouble(-1);
    const auto text = object.value("text");
    if (!std::isfinite(start) || !std::isfinite(end) || start < 0 || end < start
        || !text.isString() || !validText(text.toString())) {
        throw std::runtime_error("invalid label time range or text");
    }
    const auto low = optionalFrequency(object, "low_hz");
    const auto high = optionalFrequency(object, "high_hz");
    if (low.has_value() != high.has_value() || (low && *low != -1 && *high != -1 && *low > *high)) {
        throw std::runtime_error("invalid label frequency range");
    }
    return {start, end, text.toString(), low, high};
}

LabelEdit parseLabelEdit(const QJsonObject& object)
{
    LabelEdit edit{object.value("operation").toString(), optionalIndex(object, "track"),
                   optionalIndex(object, "label_index"), std::nullopt, {}};
    if (object.contains("name")) {
        edit.name = object.value("name").toString();
        if (edit.name->trimmed().isEmpty() || edit.name->contains(QChar::Null)
            || edit.name->toUtf8().size() > maxTrackNameBytes) {
            throw std::runtime_error("invalid label track name");
        }
    }
    const bool noRecord = !object.contains("start_seconds") && !object.contains("end_seconds") && !object.contains("text");
    const bool noImport = !object.contains("records");
    if (edit.operation == "create_track" && !edit.track && !edit.labelIndex && edit.name && noRecord && noImport) {
        return edit;
    }
    if (edit.operation == "rename_track" && edit.track && !edit.labelIndex && edit.name && noRecord && noImport) {
        return edit;
    }
    if (edit.operation == "delete_track" && edit.track && !edit.labelIndex && !edit.name && noRecord && noImport) {
        return edit;
    }
    if ((edit.operation == "add_label" || edit.operation == "update_label") && edit.track && !edit.name && noImport
        && edit.labelIndex.has_value() == (edit.operation == "update_label")) {
        auto record = parseRecord(object);
        if (record.lowHz || record.highHz) {
            throw std::runtime_error("direct label edits accept only times and text");
        }
        edit.records.push_back(std::move(record));
        return edit;
    }
    if (edit.operation == "delete_label" && edit.track && edit.labelIndex && !edit.name && noRecord && noImport) {
        return edit;
    }
    if (edit.operation == "import_labels" && edit.track && !edit.labelIndex && !edit.name && noRecord) {
        const auto records = object.value("records");
        if ((!records.isUndefined() && !records.isArray()) || records.toArray().size() > maxImportedRecords) {
            throw std::runtime_error("invalid imported label array");
        }
        for (const auto& record : records.toArray()) {
            edit.records.push_back(parseRecord(record.toObject()));
        }
        return edit;
    }
    throw std::runtime_error("invalid label edit");
}

LabelTrack* findLabelTrack(AudacityProject& project, int index)
{
    for (auto* track : TrackList::Get(project).Any<LabelTrack>()) {
        if (index-- == 0) {
            return track;
        }
    }
    return nullptr;
}

LabelTrack& requireLabelTrack(AudacityProject& project, int track, std::optional<std::size_t> index)
{
    if (auto* found = findLabelTrack(project, track)) {
        return *found;
    }
    throw LabelError{"label_track_not_found", index, "label track index is outside the project's label tracks"};
}

void addRecord(LabelTrack& track, const LabelRecord& record)
{
    SelectedRegion region{record.startSeconds, record.endSeconds};
    if (record.lowHz) {
        region.setFrequencies(*record.lowHz, *record.highHz);
    }
    track.AddLabel(region, wxPath(record.text));
}

void applyLabelEdit(AudacityProject& project, const LabelEdit& edit, std::size_t index)
{
    if (edit.operation == "create_track") {
        LabelTrack::Create(TrackList::Get(project), wxPath(*edit.name));
        return;
    }
    auto& track = requireLabelTrack(project, *edit.track, index);
    if (edit.operation == "rename_track") {
        track.SetName(wxPath(*edit.name));
    } else if (edit.operation == "delete_track") {
        TrackList::Get(project).Remove(track);
    } else if (edit.operation == "add_label" || edit.operation == "import_labels") {
        for (const auto& record : edit.records) {
            addRecord(track, record);
        }
    } else {
        if (*edit.labelIndex >= track.GetNumLabels()) {
            throw LabelError{"label_not_found", index, "label index is outside the selected label track"};
        }
        if (edit.operation == "delete_label") {
            track.DeleteLabel(*edit.labelIndex);
        } else {
            // Retain the label ID, selection and spectral range when replacing
            // the text and times. Re-sort so future edits use current indices.
            auto changed = *track.GetLabel(*edit.labelIndex);
            const auto& record = edit.records.front();
            changed.selectedRegion.setTimes(record.startSeconds, record.endSeconds);
            changed.title = wxPath(record.text);
            track.SetLabel(*edit.labelIndex, changed);
            track.SortLabels();
        }
    }
}

LabelRecord describeLabel(const LabelStruct& label)
{
    LabelRecord result{label.getT0(), label.getT1(), QString::fromUtf8(label.title.utf8_str().data()), std::nullopt, std::nullopt};
    if (label.getLowFrequency() != SelectedRegion::UndefinedFrequency || label.getHighFrequency() != SelectedRegion::UndefinedFrequency) {
        result.lowHz = label.getLowFrequency();
        result.highHz = label.getHighFrequency();
    }
    return result;
}

QJsonObject encodeRecord(const LabelRecord& record)
{
    QJsonObject object{{"start_seconds", record.startSeconds}, {"end_seconds", record.endSeconds}, {"text", record.text}};
    if (record.index) {
        object.insert("index", *record.index);
    }
    if (record.lowHz) {
        object.insert("low_hz", *record.lowHz);
        object.insert("high_hz", *record.highHz);
    }
    if (record.textOmitted) {
        object.insert("text_omitted", true);
    }
    return object;
}

QJsonObject encodeLabelTrack(const LabelTrackDescription& track)
{
    QJsonArray labels;
    for (const auto& record : track.labels) {
        labels.append(encodeRecord(record));
    }
    QJsonObject object{{"index", track.index}, {"name", track.name}, {"label_count", track.labelCount},
                       {"labels", labels}, {"labels_truncated", track.nextLabelOffset.has_value()}};
    if (track.nextLabelOffset) {
        object.insert("next_label_offset", *track.nextLabelOffset);
    }
    if (track.nameOmitted) {
        object.insert("name_omitted", true);
    }
    return object;
}

std::optional<LabelTrackDescription> describeLabelTrack(const LabelTrack& track, int trackIndex,
    const Request& request, qsizetype& remaining, qsizetype& records)
{
    auto description = LabelTrackDescription{trackIndex,
        QString::fromUtf8(track.GetName().utf8_str().data()), track.GetNumLabels(), {}};
    auto index = request.labelOffset;
    if (index < description.labelCount) {
        // Reserve space for the largest possible continuation index.
        description.nextLabelOffset = description.labelCount;
    }
    auto trackBytes = QJsonDocument(encodeLabelTrack(description)).toJson(QJsonDocument::Compact).size() + 1;
    // On a fresh page leave room for at least one record's index and bounds.
    constexpr qsizetype labelWithoutTextBytes = 256;
    if (request.labelTrack && trackBytes + labelWithoutTextBytes > remaining) {
        description.name = QString{};
        description.nameOmitted = true;
        trackBytes = QJsonDocument(encodeLabelTrack(description)).toJson(QJsonDocument::Compact).size() + 1;
    }
    if (remaining < trackBytes) {
        return std::nullopt;
    }
    remaining -= trackBytes;
    for (; index < description.labelCount && records > 0; ++index) {
        auto record = describeLabel(*track.GetLabel(index));
        record.index = index;
        auto bytes = QJsonDocument(encodeRecord(record)).toJson(QJsonDocument::Compact).size() + 1;
        if (bytes > remaining && request.labelTrack && description.labels.empty()) {
            // The text cannot fit even on its own page. Keep the edit index
            // and boundaries so one oversized label cannot stall pagination.
            record.text = QString{};
            record.textOmitted = true;
            bytes = QJsonDocument(encodeRecord(record)).toJson(QJsonDocument::Compact).size() + 1;
        }
        if (bytes > remaining) {
            break;
        }
        remaining -= bytes;
        --records;
        description.labels.push_back(std::move(record));
    }
    description.nextLabelOffset = index < description.labelCount ? std::optional{index} : std::nullopt;
    return description;
}

void exportLabels(const LabelTrack& track, const QString& path)
{
    QSaveFile file(path);
    if (!path.isEmpty() && !file.open(QIODevice::WriteOnly)) {
        throw std::runtime_error("cannot open staged label output");
    }
    for (const auto& label : track.GetLabels()) {
        const auto record = describeLabel(label);
        if (record.text.contains('\t') || record.text.contains('\r') || record.text.contains('\n') || record.text.contains(QChar::Null)) {
            throw LabelError{"label_text_not_exportable", std::nullopt, "label text contains a delimiter or line break"};
        }
        if (path.isEmpty()) {
            continue;
        }
        // Use sufficient significant digits to round-trip the native double
        // timeline boundaries, in the locale-independent Audacity text format.
        auto row = QString::number(record.startSeconds, 'g', std::numeric_limits<double>::max_digits10)
            + QLatin1Char('\t') + QString::number(record.endSeconds, 'g', std::numeric_limits<double>::max_digits10)
            + QLatin1Char('\t') + record.text + QLatin1Char('\n');
        if (record.lowHz) {
            row += QStringLiteral("\\\t") + QString::number(*record.lowHz, 'g', std::numeric_limits<double>::max_digits10)
                + QLatin1Char('\t') + QString::number(*record.highHz, 'g', std::numeric_limits<double>::max_digits10) + QLatin1Char('\n');
        }
        const auto bytes = row.toUtf8();
        if (file.write(bytes) != bytes.size()) {
            throw std::runtime_error("cannot write staged label output");
        }
    }
    if (!path.isEmpty() && !file.commit()) {
        throw std::runtime_error("cannot finish label output");
    }
}
} // namespace

void parseLabelRequest(const QJsonObject& object, Request& request)
{
    request.includeLabels = optionalBool(object, "include_labels");
    request.labelTrack = optionalIndex(object, "label_track");
    const auto labelOffset = optionalIndex(object, "label_offset");
    request.labelOffset = labelOffset.value_or(0);
    request.labelLimit = optionalIndex(object, "label_limit");
    if ((request.labelTrack && !request.includeLabels)
        || ((labelOffset || request.labelLimit) && !request.labelTrack)
        || (request.labelLimit && (*request.labelLimit < 1 || *request.labelLimit > maxInspectedRecords))) {
        throw std::runtime_error("invalid label inspection page");
    }
    request.labelDryRun = optionalBool(object, "label_dry_run");
    request.exportLabelTrack = optionalIndex(object, "export_label_track");
    const auto output = object.value("staged_labels");
    if (!output.isUndefined()) {
        request.stagedLabels = output.toString();
        if (!output.isString() || request.stagedLabels.isEmpty() || request.stagedLabels.contains(QChar::Null)) {
            throw std::runtime_error("invalid staged label output path");
        }
    }
    const auto edits = object.value("label_edits");
    if ((!edits.isUndefined() && !edits.isArray()) || edits.toArray().size() > maxEdits) {
        throw std::runtime_error("invalid label edit array");
    }
    const bool outputRequested = !request.stagedLabels.isEmpty();
    const bool stem = !request.stemSnapshot.isEmpty() || request.stemTrack.has_value();
    const bool labelEdits = !edits.toArray().isEmpty();
    if ((outputRequested && !request.exportLabelTrack)
        || (request.exportLabelTrack && !(outputRequested || request.labelDryRun))
        || (request.labelDryRun && (request.saveProject || !request.stagedWave.isEmpty() || outputRequested))
        || (labelEdits && !(request.saveProject || outputRequested || request.labelDryRun))
        || (stem && (labelEdits || request.includeLabels || request.exportLabelTrack || request.labelDryRun))) {
        throw std::runtime_error("label edits and export require a separate project operation");
    }
    qsizetype totalImported = 0;
    qsizetype totalImportedTextBytes = 0;
    for (const auto& value : edits.toArray()) {
        auto edit = parseLabelEdit(value.toObject());
        if (edit.operation == "import_labels") {
            totalImported += static_cast<qsizetype>(edit.records.size());
            for (const auto& record : edit.records) {
                totalImportedTextBytes += record.text.toUtf8().size();
            }
            if (totalImported > maxImportedRecords || totalImportedTextBytes > maxImportedTextBytes) {
                throw std::runtime_error("combined label imports exceed their job limits");
            }
        }
        request.labelEdits.push_back(std::move(edit));
    }
}

void applyLabelOperations(AudacityProject& project, const Request& request)
{
    for (std::size_t index = 0; index < request.labelEdits.size(); ++index) {
        applyLabelEdit(project, request.labelEdits[index], index);
    }
    if (request.exportLabelTrack) {
        exportLabels(requireLabelTrack(project, *request.exportLabelTrack, std::nullopt), request.stagedLabels);
    }
}

void describeLabels(AudacityProject& project, const Request& request, Response& response)
{
    auto& descriptions = response.labelTracks.emplace();
    qsizetype remaining = maxInspectionBytes - 2; // label_tracks array delimiters
    qsizetype records = request.labelLimit.value_or(maxInspectedRecords);
    if (request.labelTrack) {
        const auto& track = requireLabelTrack(project, *request.labelTrack, std::nullopt);
        auto description = describeLabelTrack(track, *request.labelTrack, request, remaining, records);
        descriptions.push_back(std::move(description.value()));
        return;
    }
    for (const auto* track : TrackList::Get(project).Any<LabelTrack>()) {
        if (descriptions.size() == static_cast<std::size_t>(maxInspectedTracks)) {
            response.labelTracksTruncated = true;
            break;
        }
        auto description = describeLabelTrack(*track, static_cast<int>(descriptions.size()), request, remaining, records);
        if (!description) {
            response.labelTracksTruncated = true;
            break;
        }
        descriptions.push_back(std::move(*description));
    }
}

void encodeLabelResponse(const Response& response, QJsonObject& result)
{
    result.insert("supports_labels", true);
    result.insert("supports_label_pagination", true);
    if (!response.labelTracks) {
        return;
    }
    QJsonArray tracks;
    for (const auto& track : *response.labelTracks) {
        tracks.append(encodeLabelTrack(track));
    }
    result.insert("label_tracks", tracks);
    result.insert("label_tracks_truncated", response.labelTracksTruncated);
}

void writeLabelError(const QString& path, const LabelError& error)
{
    QJsonObject detail{{"reason", QString::fromLatin1(error.reason)}};
    if (error.index) {
        detail.insert("label_edit_index", static_cast<int>(*error.index));
    }
    const auto bytes = QJsonDocument(QJsonObject{{"error", detail}}).toJson(QJsonDocument::Compact);
    QSaveFile output(path);
    if (!output.open(QIODevice::WriteOnly) || output.write(bytes) != bytes.size() || !output.commit()) {
        throw std::runtime_error("cannot write label error response");
    }
}
} // namespace project_worker
