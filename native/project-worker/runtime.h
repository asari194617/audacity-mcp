// SPDX-License-Identifier: GPL-3.0-only
#pragma once

#include "protocol.h"

class wxString;

namespace project_worker {
wxString wxPath(const QString& value);
Response runWithAudacity(const Request& request, const QString& settings);
} // namespace project_worker
