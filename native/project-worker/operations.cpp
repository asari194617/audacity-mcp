// SPDX-License-Identifier: GPL-3.0-only
#include "operations.h"

#include <cmath>
#include <stdexcept>
#include <string>
#include <vector>

#include "au3-import-export/ExportPlugin.h"
#include "au3-import-export/ExportUtils.h"
#include "au3-label-track/LabelTrack.h"
#include "au3-project/Project.h"
#include "au3-project-file-io/ProjectFileIO.h"
#include "au3-project-rate/ProjectRate.h"
#include "au3-realtime-effects/RealtimeEffectList.h"
#include "au3-realtime-effects/RealtimeEffectState.h"
#include "au3-wave-track/WaveTrack.h"
#include "au3wrap/internal/au3project.h"
#include "framework/global/modularity/ioc.h"
#include "mod-pcm/ExportPCM.h"

#include "runtime.h"
#include "snapshot.h"

namespace project_worker {
namespace {
void requireEffects(const RealtimeEffectList& effects, const std::string& location, bool saving)
{
    effects.Visit([&](const RealtimeEffectState& state, bool listActive) {
        // An unresolved state cannot serialize its original parameters on save.
        if ((saving || (listActive && state.IsEnabled())) && !state.GetEffect()) {
            throw std::runtime_error("unavailable realtime effect on " + location + ": " + state.GetID().ToStdString());
        }
    });
}

std::vector<WaveTrack*> waveTracks(AudacityProject& project)
{
    std::vector<WaveTrack*> result;
    for (auto* track : TrackList::Get(project).Any<WaveTrack>()) {
        result.push_back(track);
    }
    return result;
}

void applyEdits(const std::vector<WaveTrack*>& tracks, const std::vector<Edit>& edits)
{
    for (const auto& edit : edits) {
        if (static_cast<size_t>(edit.track) >= tracks.size()) {
            throw std::runtime_error("edit track index is outside the project's audio tracks");
        }
        auto& track = *tracks[edit.track];
        if (edit.name) {
            track.SetName(wxPath(*edit.name));
        }
        if (edit.gainDB) {
            track.SetVolume(std::pow(10.0, *edit.gainDB / 20.0));
        }
        if (edit.pan) {
            track.SetPan(*edit.pan);
        }
        if (edit.mute) {
            track.SetMute(*edit.mute);
        }
        if (edit.splitAtSeconds) {
            const auto time = *edit.splitAtSeconds;
            if (time < track.GetStartTime() || time > track.GetEndTime()) {
                throw std::runtime_error("invalid numeric edit parameter split_at_seconds");
            }
            const auto [left, right] = track.SplitAt(time);
            if (!left || !right) {
                throw std::runtime_error("split position must be inside an audio clip");
            }
        }
    }
}

class ExportProgress final : public ExportProcessorDelegate
{
public:
    bool IsCancelled() const override { return false; }
    bool IsStopped() const override { return false; }
    void SetStatusString(const TranslatableString&) override {}
    void OnProgress(double) override {}
};

void exportWave(AudacityProject& project, const std::vector<WaveTrack*>& tracks, const QString& path)
{
    const auto& trackList = TrackList::Get(project);
    const auto endTime = trackList.GetEndTime();
    if (tracks.empty() || endTime <= 0) {
        throw std::runtime_error("the project has no audio to export");
    }
    requireEffects(RealtimeEffectList::Get(project), "master", false);
    for (const auto* track : ExportUtils::FindExportWaveTracks(trackList, false)) {
        requireEffects(RealtimeEffectList::Get(*track), "track " + track->GetName().ToStdString(), false);
    }
    bool stereo = false;
    for (const auto* track : tracks) {
        stereo = stereo || track->NChannels() > 1 || track->GetPan() != 0;
    }
    const auto rate = ProjectRate::Get(project).GetRate();
    ExportPCM exporter;
    for (int format = 0; format < exporter.GetFormatCount(); ++format) {
        if (exporter.GetFormatInfo(format).format != "WAV") {
            continue;
        }
        auto processor = exporter.CreateProcessor(format);
        ExportProcessor::Parameters parameters;
        if (!exporter.ParseConfig(format, "{}", parameters)
            || !processor->Initialize(project, parameters, wxPath(path), 0.0, endTime,
                                      false, rate, stereo ? 2 : 1)) {
            throw std::runtime_error("Audacity could not initialize its WAV exporter");
        }
        ExportProgress progress;
        if (processor->Process(progress) != ExportResult::Success) {
            throw std::runtime_error("Audacity WAV export failed");
        }
        return;
    }
    throw std::runtime_error("Audacity has no WAV exporter");
}

std::vector<Track> describe(const std::vector<WaveTrack*>& tracks)
{
    std::vector<Track> result;
    result.reserve(tracks.size());
    for (const auto* track : tracks) {
        result.push_back({
            static_cast<int>(result.size()),
            QString::fromUtf8(track->GetName().utf8_str().data()),
            static_cast<int>(track->NChannels()),
            static_cast<int>(track->SortedIntervalArray().size()),
            track->GetVolume(),
            track->GetPan(),
            track->GetMute(),
            track->GetStartTime(),
            track->GetEndTime(),
        });
    }
    return result;
}
} // namespace

Response runProject(const Request& request)
{
    snapshot(request.input, request.stagedProject);
    const auto copy = request.stagedProject.toStdString();
    au::au3::Au3ProjectAccessor accessor(muse::modularity::globalCtx());
    const auto load = accessor.load(copy, !request.recoverAutosave);
    if (!load) {
        throw std::runtime_error("Audacity could not open the project snapshot: " + load.text());
    }
    struct Close {
        au::au3::Au3ProjectAccessor& accessor;
        ~Close() { accessor.close(); }
    } close{accessor};
    auto& project = *reinterpret_cast<AudacityProject*>(accessor.au3ProjectPtr());
    if (ProjectFileIO::Get(project).IsTemporary() && !request.recoverAutosave) {
        throw std::runtime_error("project has no saved document; use recover_autosave for recoverable projects");
    }
    const auto tracks = waveTracks(project);
    if (request.saveProject) {
        requireEffects(RealtimeEffectList::Get(project), "master", true);
        for (const auto* track : tracks) {
            requireEffects(RealtimeEffectList::Get(*track), "track " + track->GetName().ToStdString(), true);
        }
    }
    applyEdits(tracks, request.edits);
    if (!request.stagedWave.isEmpty()) {
        exportWave(project, tracks, request.stagedWave);
    }
    if (request.saveProject && !accessor.save(copy)) {
        throw std::runtime_error("Audacity could not save the edited project");
    }
    int labels = 0;
    for (const auto* track : TrackList::Get(project).Any<LabelTrack>()) {
        labels += track->GetNumLabels();
    }
    return {ProjectRate::Get(project).GetRate(), describe(tracks), labels};
}
} // namespace project_worker
