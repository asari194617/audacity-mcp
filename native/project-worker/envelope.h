// SPDX-License-Identifier: GPL-3.0-only
#pragma once

#include "protocol.h"

class WaveTrack;
class WaveClip;

namespace project_worker {
void applyEnvelopeEdit(WaveTrack& track, const EnvelopeEdit& edit, size_t editIndex);
EnvelopeDescription describeEnvelope(const WaveClip& clip, size_t limit);
} // namespace project_worker
