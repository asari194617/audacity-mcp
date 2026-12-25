// SPDX-License-Identifier: GPL-3.0-only
#pragma once

#include <QString>

#include <cstddef>
#include <optional>
#include <stdexcept>
#include <vector>

class AudacityProject;
class QJsonObject;

namespace project_worker {
struct Request;
struct Response;

struct LabelRecord {
    double startSeconds;
    double endSeconds;
    QString text;
    std::optional<double> lowHz;
    std::optional<double> highHz;
    std::optional<int> index = std::nullopt;
    bool textOmitted = false;
};

struct LabelEdit {
    QString operation;
    std::optional<int> track;
    std::optional<int> labelIndex;
    std::optional<QString> name;
    std::vector<LabelRecord> records;
};

struct LabelTrackDescription {
    int index;
    QString name;
    int labelCount;
    std::vector<LabelRecord> labels;
    std::optional<int> nextLabelOffset = std::nullopt;
    bool nameOmitted = false;
};

struct LabelError final : std::runtime_error {
    LabelError(const char* reason, std::optional<std::size_t> index, const char* diagnostic)
        : std::runtime_error(diagnostic), reason{reason}, index{index} {}

    const char* reason;
    std::optional<std::size_t> index;
};

void parseLabelRequest(const QJsonObject& object, Request& request);
void encodeLabelResponse(const Response& response, QJsonObject& result);
void writeLabelError(const QString& path, const LabelError& error);
void applyLabelOperations(AudacityProject& project, const Request& request);
void describeLabels(AudacityProject& project, const Request& request, Response& response);
} // namespace project_worker
