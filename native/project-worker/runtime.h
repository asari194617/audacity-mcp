// SPDX-License-Identifier: GPL-3.0-only
#pragma once

#include "protocol.h"

#include <QJsonObject>

class wxString;

namespace project_worker {
wxString wxPath(const QString& value);
Response runWithAudacity(const Request& request, const QString& settings);
QJsonObject listRealtimeEffects(const QString& settings);
} // namespace project_worker
