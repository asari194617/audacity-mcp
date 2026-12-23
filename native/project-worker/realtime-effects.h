// SPDX-License-Identifier: GPL-3.0-only
#pragma once

#include <QJsonObject>
#include <QJsonValue>
#include <cstddef>
#include <optional>

class RealtimeEffectList;

namespace project_worker {
struct RealtimeEffectEdit {
    QString action;
    bool master = false;
    QString effectID;
    std::optional<int> index;
    std::optional<int> toIndex;
    std::optional<bool> enabled;
    QJsonObject parameters;
};

std::optional<RealtimeEffectEdit> parseRealtimeEffect(const QJsonValue& field);
void editRealtimeEffect(RealtimeEffectList& chain, const RealtimeEffectEdit& edit, std::size_t editIndex);
QJsonObject describeRealtimeEffects(const RealtimeEffectList& chain, std::size_t& remaining);
} // namespace project_worker
