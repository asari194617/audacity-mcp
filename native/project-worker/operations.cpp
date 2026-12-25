// SPDX-License-Identifier: GPL-3.0-only
#include "operations.h"

#include <QJsonDocument>

#include <algorithm>
#include <array>
#include <cmath>
#include <cstdint>
#include <map>
#include <memory>
#include <optional>
#include <stdexcept>
#include <string>
#include <utility>
#include <vector>

#include <sndfile.h>

#include "au3-import-export/ExportPlugin.h"
#include "au3-import-export/ExportUtils.h"
#include "au3-label-track/LabelTrack.h"
#include "au3-project/Project.h"
#include "au3-project-file-io/ProjectFileIO.h"
#include "au3-project-rate/ProjectRate.h"
#include "au3-realtime-effects/RealtimeEffectList.h"
#include "au3-realtime-effects/RealtimeEffectState.h"
#include "au3-utility/MemoryX.h"
#include "au3-wave-track/WaveClip.h"
#include "au3-wave-track/WaveTrack.h"
#include "au3wrap/internal/au3project.h"
#include "framework/global/modularity/ioc.h"
#include "mod-pcm/ExportPCM.h"

#include "envelope.h"
#include "runtime.h"
#include "range-edits.h"
#include "snapshot.h"

namespace project_worker {
namespace {
std::optional<OutputBlocker> effectBlocker(
    const RealtimeEffectList& effects, bool saving, const WaveTrack* track = nullptr)
{
    if (!saving && !effects.IsActive()) {
        return std::nullopt;
    }
    for (size_t index = 0; index < effects.GetStatesCount(); ++index) {
        const auto state = effects.GetStateAt(index);
        // An unresolved state cannot serialize its original parameters on save.
        if ((saving || state->IsEnabled()) && !state->GetEffect()) {
            const auto location = track ? "track " + track->GetName().ToStdString() : "master";
            return OutputBlocker{
                track ? "unavailable_track_realtime_effect" : "unavailable_master_realtime_effect",
                "unavailable realtime effect on " + location + ": " + state->GetID().ToStdString(),
            };
        }
    }
    return std::nullopt;
}

std::optional<OutputBlocker> saveBlocker(const AudacityProject& project, const std::vector<WaveTrack*>& tracks)
{
    if (auto blocker = effectBlocker(RealtimeEffectList::Get(project), true)) {
        return blocker;
    }
    for (const auto* track : tracks) {
        if (auto blocker = effectBlocker(RealtimeEffectList::Get(*track), true, track)) {
            return blocker;
        }
    }
    return std::nullopt;
}

std::optional<OutputBlocker> exportBlocker(const AudacityProject& project, const std::vector<WaveTrack*>& tracks)
{
    if (std::none_of(tracks.begin(), tracks.end(), [](const auto* track) { return track->GetEndTime() > 0; })) {
        return OutputBlocker{"no_audio", "the project has no audio to export"};
    }
    const auto exported = ExportUtils::FindExportWaveTracks(TrackList::Get(project), false);
    // exportWave bypasses the master chain when all tracks are muted.
    if (exported.empty()) {
        return std::nullopt;
    }
    if (auto blocker = effectBlocker(RealtimeEffectList::Get(project), false)) {
        return blocker;
    }
    for (const auto* track : exported) {
        if (auto blocker = effectBlocker(RealtimeEffectList::Get(*track), false, track)) {
            return blocker;
        }
    }
    return std::nullopt;
}

std::vector<WaveTrack*> waveTracks(AudacityProject& project)
{
    std::vector<WaveTrack*> result;
    for (auto* track : TrackList::Get(project).Any<WaveTrack>()) {
        result.push_back(track);
    }
    return result;
}

void importAudio(AudacityProject& project, const std::vector<AudioImport>& imports)
{
    auto& list = TrackList::Get(project);
    for (size_t index = 0; index < imports.size(); ++index) {
        const auto& spec = imports[index];
        SF_INFO info{};
        const auto file = std::unique_ptr<SNDFILE, decltype(&sf_close)>{
            sf_open(spec.input.toUtf8().constData(), SFM_READ, &info), sf_close
        };
        const auto format = info.format & SF_FORMAT_TYPEMASK;
        if (!file || info.frames <= 0 || info.channels < 1 || info.channels > 2
            || info.samplerate < 1 || info.samplerate > 768000
            || (format != SF_FORMAT_WAV && format != SF_FORMAT_WAVEX)) {
            throw ImportError{"invalid_import_audio", index, "cannot open a supported mono or stereo WAV"};
        }
        WaveTrack* target = nullptr;
        if (spec.track) {
            const auto tracks = waveTracks(project);
            if (static_cast<size_t>(*spec.track) >= tracks.size()) {
                throw ImportError{"invalid_import_track", index, "import track index does not exist"};
            }
            target = tracks[*spec.track];
            if (target->NChannels() != static_cast<size_t>(info.channels)) {
                throw ImportError{"invalid_import_track", index, "import channels do not match the destination track"};
            }
        }
        const auto imported = WaveTrackFactory::Get(project).Create(info.channels, floatSample, info.samplerate);
        constexpr sf_count_t blockFrames = 8192;
        std::vector<float> samples(blockFrames * info.channels);
        sf_count_t remaining = info.frames;
        while (remaining > 0) {
            const auto requested = std::min(blockFrames, remaining);
            const auto read = sf_readf_float(file.get(), samples.data(), requested);
            if (read != requested || !std::all_of(samples.begin(), samples.begin() + read * info.channels,
                    [](float sample) { return std::isfinite(sample); })) {
                throw ImportError{"invalid_import_audio", index, "audio import contains truncated or non-finite samples"};
            }
            for (int channel = 0; channel < info.channels; ++channel) {
                imported->Append(channel, reinterpret_cast<constSamplePtr>(samples.data() + channel),
                                 floatSample, static_cast<size_t>(read), info.channels);
            }
            remaining -= read;
        }
        imported->Flush();
        if (target && target->GetRate() != imported->GetRate()) {
            imported->Resample(static_cast<int>(target->GetRate()));
        }
        const auto clip = imported->GetClip(0);
        if (!clip || clip->GetPlayEndTime() <= clip->GetPlayStartTime()) {
            throw ImportError{"invalid_import_audio", index, "audio import has no playable samples"};
        }
        const auto start = std::round(spec.startSeconds * imported->GetRate()) / imported->GetRate();
        clip->SetPlayStartTime(start);
        clip->SetName(wxPath(spec.name));
        if (!target) {
            imported->SetName(wxPath(spec.name));
            list.Add(imported);
            continue;
        }
        // Insertion preserves all previous clips and does not ripple the
        // timeline. Reject overlap before transferring the new clip.
        if (!target->IsEmpty(start, clip->GetPlayEndTime())) {
            throw ImportError{"import_overlap", index, "import overlaps existing audio"};
        }
        imported->RemoveInterval(clip);
        target->InsertInterval(clip, true);
    }
}

void moveTrack(TrackList& list, std::vector<WaveTrack*> tracks, size_t from, size_t to)
{
    const auto track = tracks[from];
    tracks.erase(tracks.begin() + from);
    tracks.insert(tracks.begin() + to, track);
    // Keep each non-audio track in its current slot. TrackList::Permute
    // expects every leader exactly once, including label tracks.
    std::vector<::Track*> order;
    size_t next = 0;
    for (auto* existing : list.Any<::Track>()) {
        order.push_back(track_cast<WaveTrack*>(existing) ? tracks[next++] : existing);
    }
    list.Permute(order);
}

void duplicateTrack(TrackList& list, WaveTrack& track, const std::vector<WaveTrack*>& tracks)
{
    const auto copy = std::static_pointer_cast<WaveTrack>(track.Duplicate());
    RealtimeEffectList::Get(*copy).CloneStates();

    // Preserve groups contained entirely in this track with new identities.
    // Clips from a group spanning multiple tracks are independent in the copy.
    std::map<int64_t, size_t> originalGroups;
    std::map<int64_t, size_t> copiedGroups;
    for (const auto* original : tracks) {
        for (const auto& clip : original->Intervals()) {
            if (clip->GetGroupId() >= 0) {
                ++originalGroups[clip->GetGroupId()];
            }
        }
    }
    for (const auto& clip : copy->Intervals()) {
        if (clip->GetGroupId() >= 0) {
            ++copiedGroups[clip->GetGroupId()];
        }
    }
    std::map<int64_t, int64_t> newGroups;
    int64_t candidate = 0;
    for (const auto& clip : copy->Intervals()) {
        const auto old = clip->GetGroupId();
        if (old < 0) {
            continue;
        }
        if (originalGroups.at(old) != copiedGroups.at(old)) {
            clip->SetGroupId(-1);
            continue;
        }
        auto [entry, inserted] = newGroups.try_emplace(old, candidate);
        if (inserted) {
            while (originalGroups.count(candidate)) {
                ++candidate;
            }
            entry->second = candidate++;
        }
        clip->SetGroupId(entry->second);
    }
    auto next = list.Find(&track);
    ++next;
    list.Insert(*next, copy, true);
}

void applyClipPitch(WaveTrack& track, const ClipPitchEdit& edit, size_t index)
{
    const auto clips = track.SortedIntervalArray();
    if (static_cast<size_t>(edit.index) >= clips.size()) {
        throw EditError{"invalid_clip_pitch", index, "clip_pitch index is outside the selected track"};
    }
    auto& clip = *clips[edit.index];
    const auto factor = edit.speedRatio.value_or(edit.tempoRatio.value_or(1.0));
    // StretchBy changes the duration without altering the pitch. Recreate
    // ordinary speed changes by adding the matching pitch shift in cents.
    if (edit.pitchSemitones || edit.speedRatio) {
        int cents = edit.pitchSemitones
            ? static_cast<int>(std::lround(*edit.pitchSemitones * 100))
            : clip.GetCentShift() + static_cast<int>(std::lround(1200 * std::log2(factor)));
        if (cents < -1200 || cents > 1200 || !clip.SetCentShift(cents)) {
            throw EditError{"invalid_clip_pitch", index, "resulting pitch must be within +/- 12 semitones"};
        }
    }
    if (factor != 1) {
        const auto stretch = clip.GetStretchRatio() / factor;
        if (!std::isfinite(stretch) || stretch < 0.125 || stretch > 8) {
            throw EditError{"invalid_clip_pitch", index, "resulting stretch ratio is outside 0.125 to 8"};
        }
        clip.StretchBy(1 / factor);
        // Native clip times snap to sample boundaries. Reject a rounded-away
        // interval or any overlap before the private snapshot can be saved.
        if (clip.GetPlayDuration() <= 0 || !track.NoPlayRegionsOverlap()) {
            throw EditError{"invalid_clip_pitch", index, "stretch would remove the clip duration or overlap another clip"};
        }
    }
}

void applyEdits(AudacityProject& project, const std::vector<Edit>& edits)
{
    auto& list = TrackList::Get(project);
    for (size_t index = 0; index < edits.size(); ++index) {
        const auto& edit = edits[index];
        if (edit.realtimeEffect && edit.realtimeEffect->master) {
            editRealtimeEffect(RealtimeEffectList::Get(project), *edit.realtimeEffect, index);
            continue;
        }
        const auto tracks = waveTracks(project);
        if (edit.rangeEdit) {
            range_edits::apply(list, tracks, edit.track, *edit.rangeEdit, index);
            continue;
        }
        WaveTrack* selected = nullptr;
        if (edit.createChannels) {
            const auto fresh = WaveTrackFactory::Get(project).Create(*edit.createChannels);
            fresh->SetName(list.MakeUniqueTrackName(WaveTrack::GetDefaultAudioTrackNamePreference()));
            selected = list.Add(fresh);
        } else {
            if (static_cast<size_t>(edit.track) >= tracks.size()) {
                throw EditError{"track_not_found", index, "edit track index is outside the project's audio tracks"};
            }
            selected = tracks[edit.track];
        }
        auto& track = *selected;
        if (edit.realtimeEffect) {
            editRealtimeEffect(RealtimeEffectList::Get(track), *edit.realtimeEffect, index);
            continue;
        }
        if (edit.deleteTrack) {
            list.Remove(track);
            continue;
        }
        if (edit.duplicateTrack) {
            duplicateTrack(list, track, tracks);
            continue;
        }
        if (edit.moveTo) {
            if (static_cast<size_t>(*edit.moveTo) >= tracks.size()) {
                throw EditError{"invalid_track_position", index, "move_to is outside the project's audio tracks"};
            }
            moveTrack(list, tracks, edit.track, *edit.moveTo);
            continue;
        }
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
        if (edit.solo) {
            track.SetSolo(*edit.solo);
        }
        if (edit.clipPitch) {
            applyClipPitch(track, *edit.clipPitch, index);
        }
        if (edit.splitAtSeconds) {
            const auto time = *edit.splitAtSeconds;
            if (time < track.GetStartTime() || time > track.GetEndTime()) {
                throw EditError{"invalid_split_point", index, "invalid numeric edit parameter split_at_seconds"};
            }
            const auto [left, right] = track.SplitAt(time);
            if (!left || !right) {
                throw EditError{"invalid_split_point", index, "split position must be inside an audio clip"};
            }
        }
        if (edit.clipEdit) {
            applyClipEdit(tracks, edit.track, *edit.clipEdit, index);
        }
        if (edit.envelopeEdit) {
            applyEnvelopeEdit(track, *edit.envelopeEdit, index);
        }
    }
}

class ExportProgress final : public ExportProcessorDelegate
{
public:
    explicit ExportProgress(bool report) : report{report} {}

    bool IsCancelled() const override { return false; }
    bool IsStopped() const override { return false; }
    void SetStatusString(const TranslatableString&) override {}
    void OnProgress(double fraction) override
    {
        if (!report || !std::isfinite(fraction) || fraction <= 0 || fraction > 1) {
            return;
        }
        const int percent = static_cast<int>(fraction * 100);
        if (percent > lastPercent) {
            lastPercent = percent;
            writeExportProgress(percent);
        }
    }

private:
    const bool report;
    int lastPercent = 0;
};

int exportChannels(const std::vector<WaveTrack*>& tracks)
{
    return std::any_of(tracks.begin(), tracks.end(), [](const WaveTrack* track) {
        return track->NChannels() > 1 || track->GetPan() != 0;
    }) ? 2 : 1;
}

void finishStem(const QString& path, const StemFormat& stem, double rate)
{
    SF_INFO info{};
    auto* file = sf_open(path.toUtf8().constData(), SFM_RDWR, &info);
    if (!file) {
        throw std::runtime_error("cannot open the staged stem");
    }
    // Realtime effects can emit tails past project end. Trim only the tail,
    // preserving the PCM samples and letting libsndfile finalize WAV headers.
    sf_count_t frames = stem.frames;
    const bool trimmed = info.frames == frames || (info.frames > frames
        && sf_command(file, SFC_FILE_TRUNCATE, &frames, sizeof(frames)) == 0);
    if (sf_close(file) != 0 || !trimmed || info.channels != stem.channels
        || info.samplerate != rate || (info.format & SF_FORMAT_SUBMASK) != SF_FORMAT_PCM_16) {
        throw std::runtime_error("WAV does not match the project stem format");
    }
}

void exportWave(AudacityProject& project, const std::vector<WaveTrack*>& tracks, const QString& path,
                double endTime, bool reportProgress, const std::optional<StemFormat>& stem, bool floatWave = false)
{
    const auto rate = ProjectRate::Get(project).GetRate();
    const auto channels = stem ? stem->channels : exportChannels(tracks);
    // MixerSource truncates the remaining duration to whole frames. Avoid
    // losing the last sample to roundoff when converting frames to seconds.
    const auto mixerEnd = stem ? (stem->frames + 0.25) / rate : endTime;
    auto& trackList = TrackList::Get(project);
    auto& masterEffects = RealtimeEffectList::Get(project);
    WaveTrack* silence = nullptr;
    const auto masterWasActive = masterEffects.IsActive();
    const auto restoreProject = finally([&] {
        if (silence) {
            trackList.Remove(*silence);
            masterEffects.SetActive(masterWasActive);
        }
    });
    // Audacity's mixer needs an input to write a full-duration silent render.
    if (ExportUtils::FindExportWaveTracks(trackList, false).empty()) {
        const auto track = WaveTrackFactory::Get(project).Create(channels, int16Sample, rate);
        track->InsertSilence(0.0, endTime);
        silence = trackList.Add(track);
        masterEffects.SetActive(false);
    }
    ExportPCM exporter;
    for (int format = 0; format < exporter.GetFormatCount(); ++format) {
        if (exporter.GetFormatInfo(format).format != "WAV") {
            continue;
        }
        auto processor = exporter.CreateProcessor(format);
        ExportProcessor::Parameters parameters;
        if (!exporter.ParseConfig(format, "{}", parameters)) {
            throw std::runtime_error("Audacity could not initialize its WAV exporter");
        }
        if (floatWave) {
            parameters = {{SF_FORMAT_WAV, static_cast<int>(SF_FORMAT_FLOAT)}};
        }
        if (!processor->Initialize(project, parameters, wxPath(path), 0.0, mixerEnd,
                                      false, rate, channels)) {
            throw std::runtime_error("Audacity could not initialize its WAV exporter");
        }
        ExportProgress progress{reportProgress};
        if (processor->Process(progress) != ExportResult::Success) {
            throw std::runtime_error("Audacity WAV export failed");
        }
        if (stem) {
            processor.reset();
            finishStem(path, *stem, rate);
        }
        return;
    }
    throw std::runtime_error("Audacity has no WAV exporter");
}

std::vector<ClipInterval> describeClipIntervals(const WaveTrack& track, size_t limit, bool details,
                                                bool includeEnvelopes, size_t& remainingPoints,
                                                qsizetype& remainingNameBytes)
{
    std::vector<ClipInterval> result;
    if (limit == 0) {
        return result;
    }

    if (details) {
        const auto sorted = track.SortedIntervalArray();
        const auto count = std::min(limit, sorted.size());
        result.reserve(count);
        for (size_t index = 0; index < count; ++index) {
            const auto& clip = *sorted[index];
            const auto utf8 = clip.GetName().utf8_str();
            const auto name = QString::fromUtf8(utf8.data(), utf8.length());
            // Measure the JSON field with escaping, including its separator.
            const auto nameBytes = QJsonDocument(QJsonObject{{"name", name}}).toJson(QJsonDocument::Compact).size() - 1;
            if (nameBytes > remainingNameBytes) {
                remainingNameBytes = 0;
                break;
            }
            remainingNameBytes -= nameBytes;
            ClipInterval interval{
                clip.GetPlayStartTime(), clip.GetPlayEndTime(), static_cast<int>(index),
                QString::number(static_cast<qlonglong>(clip.GetId())), name,
                clip.GetSequenceStartTime(), clip.GetSequenceEndTime(),
                clip.GetGroupId() < 0 ? QString{} : QString::number(static_cast<qlonglong>(clip.GetGroupId())),
                clip.GetCentShift() / 100.0, clip.GetStretchRatio(), std::nullopt,
            };
            if (includeEnvelopes) {
                interval.envelope = describeEnvelope(clip, remainingPoints);
                remainingPoints -= interval.envelope->points.size();
            }
            result.push_back(std::move(interval));
        }
        return result;
    }
    // A max heap retains only the earliest intervals that fit in the response.
    std::vector<std::array<double, 4>> earliest;
    earliest.reserve(limit);
    for (const auto& clip : track.Intervals()) {
        const std::array bounds{clip->GetPlayStartTime(), clip->GetPlayEndTime(),
            clip->GetCentShift() / 100.0, clip->GetStretchRatio()};
        if (earliest.size() < limit) {
            earliest.push_back(bounds);
        } else if (bounds < earliest.front()) {
            std::pop_heap(earliest.begin(), earliest.end());
            earliest.back() = bounds;
        } else {
            continue;
        }
        std::push_heap(earliest.begin(), earliest.end());
    }
    std::sort_heap(earliest.begin(), earliest.end());
    result.reserve(earliest.size());
    for (const auto& [start, end, pitch, stretch] : earliest) {
        ClipInterval interval{start, end};
        interval.pitchSemitones = pitch;
        interval.stretchRatio = stretch;
        result.push_back(interval);
    }
    return result;
}

std::vector<Track> describe(const std::vector<WaveTrack*>& tracks, bool includeClipIntervals,
                            bool includeClipDetails, bool includeEnvelopes)
{
    std::vector<Track> result;
    result.reserve(tracks.size());
    size_t remaining = 256;
    size_t remainingPoints = 512;
    qsizetype remainingNameBytes = 32 * 1024;
    for (const auto* track : tracks) {
        const auto clipCount = track->GetNumClips();
        Track description{
            static_cast<int>(result.size()),
            QString::fromUtf8(track->GetName().utf8_str().data()),
            static_cast<int>(track->NChannels()),
            clipCount,
            track->GetVolume(),
            track->GetPan(),
            track->GetMute(),
            track->GetStartTime(),
            track->GetEndTime(),
            std::nullopt,
            false,
            track->GetSolo(),
        };
        if (includeClipIntervals || includeClipDetails) {
            auto& clips = description.clipIntervals.emplace(
                describeClipIntervals(*track, std::min(remaining, static_cast<size_t>(clipCount)),
                                      includeClipDetails, includeEnvelopes, remainingPoints, remainingNameBytes));
            remaining -= clips.size();
            description.clipIntervalsTruncated = clips.size() < static_cast<size_t>(clipCount);
        }
        result.push_back(std::move(description));
    }
    return result;
}
} // namespace

Response runProject(const Request& request)
{
    // Opening and closing a project can compact it or discard autosave.
    // Keep the shared stem snapshot untouched by the inspection.
    if (!request.stemSnapshot.isEmpty()) {
        snapshot(request.input, request.stemSnapshot);
        snapshot(request.stemSnapshot, request.stagedProject);
    } else if (!request.createSampleRate) {
        snapshot(request.input, request.stagedProject);
    }
    const auto copy = request.stagedProject.toStdString();
    au::au3::Au3ProjectAccessor accessor(muse::modularity::globalCtx());
    const auto load = request.createSampleRate ? accessor.open() : accessor.load(copy, !request.recoverAutosave);
    if (!load) {
        throw std::runtime_error("Audacity could not open the project snapshot: " + load.text());
    }
    struct Close {
        au::au3::Au3ProjectAccessor& accessor;
        ~Close() { accessor.close(); }
    } close{accessor};
    auto& project = *reinterpret_cast<AudacityProject*>(accessor.au3ProjectPtr());
    if (!request.createSampleRate && ProjectFileIO::Get(project).IsTemporary() && !request.recoverAutosave) {
        throw std::runtime_error("project has no saved document; use recover_autosave for recoverable projects");
    }
    if (request.createSampleRate) {
        ProjectRate::Get(project).SetRate(*request.createSampleRate);
    }
    importAudio(project, request.imports);
    if (request.saveProject) {
        if (auto blocker = saveBlocker(project, waveTracks(project))) {
            throw std::runtime_error(blocker->message);
        }
    }
    applyEdits(project, request.edits);
    applyLabelOperations(project, request);
    const auto tracks = waveTracks(project);
    auto saving = request.saveProject || request.stemTrack ? std::nullopt : saveBlocker(project, tracks);
    const auto endTime = TrackList::Get(project).GetEndTime();
    std::optional<StemFormat> stem;
    if (!request.stemSnapshot.isEmpty() || request.stemTrack) {
        const auto frames = std::llround(endTime * ProjectRate::Get(project).GetRate());
        stem = StemFormat{frames, exportChannels(tracks), request.stemTrack};
    }
    if (request.stemTrack) {
        const auto selected = static_cast<size_t>(*request.stemTrack);
        if (selected >= tracks.size()) {
            throw std::runtime_error("stem track index is outside the project's audio tracks");
        }
        // A saved solo overrides mute in Audacity's export track selection.
        for (auto* track : tracks) {
            track->SetSolo(false);
            track->SetMute(track != tracks[selected]);
        }
    }
    auto exporting = exportBlocker(project, tracks);
    if (!request.stagedWave.isEmpty()) {
        if (exporting) {
            throw ExportError{*exporting};
        }
        exportWave(project, tracks, request.stagedWave, endTime, request.reportExportProgress, stem, request.floatWave);
    }
    if (request.stemTrack) {
        // The initial inspection already described every track. Keep each
        // render acknowledgement small even in a 128-stem batch.
        return {ProjectRate::Get(project).GetRate(), {}, 0, {}, stem};
    }
    if (request.saveProject && !accessor.save(copy)) {
        throw std::runtime_error("Audacity could not save the edited project");
    }
    int labels = 0;
    for (const auto* track : TrackList::Get(project).Any<LabelTrack>()) {
        labels += track->GetNumLabels();
    }
    auto descriptions = describe(tracks, request.includeClipIntervals, request.includeClipDetails, request.includeEnvelopes);
    std::optional<QJsonObject> masterEffects;
    if (request.includeRealtimeEffects) {
        std::size_t remaining = 128;
        masterEffects = describeRealtimeEffects(RealtimeEffectList::Get(project), remaining);
        for (std::size_t index = 0; index < tracks.size(); ++index) {
            descriptions[index].realtimeEffects = describeRealtimeEffects(RealtimeEffectList::Get(*tracks[index]), remaining);
        }
    }
    Response response{
        ProjectRate::Get(project).GetRate(),
        std::move(descriptions),
        labels,
        {std::move(saving), std::move(exporting)},
        stem,
        StemFormat{std::llround(endTime * ProjectRate::Get(project).GetRate()), exportChannels(tracks), std::nullopt},
        std::move(masterEffects),
    };
    if (request.includeLabels) {
        describeLabels(project, request, response);
    }
    return response;
}
} // namespace project_worker
