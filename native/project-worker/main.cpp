// SPDX-License-Identifier: GPL-3.0-only
#include <QCoreApplication>
#include <QFile>
#include <QFileInfo>
#include <QJsonArray>
#include <QJsonDocument>
#include <QJsonObject>
#include <QSaveFile>

#include <algorithm>
#include <array>
#include <chrono>
#include <cmath>
#include <iostream>
#include <memory>
#include <optional>
#include <stdexcept>
#include <string>
#include <thread>
#include <vector>

#include <sqlite3.h>
#include <wx/init.h>
#include <wx/log.h>

#include "au3-basic-ui/BasicUI.h"
#include "au3-files/FileNames.h"
#include "au3-files/TempDirectory.h"
#include "au3-import-export/ExportPlugin.h"
#include "au3-import-export/ExportUtils.h"
#include "au3-label-track/LabelTrack.h"
#include "au3-preferences/Prefs.h"
#include "au3-project/Project.h"
#include "au3-project-file-io/ProjectFileIO.h"
#include "au3-project-rate/ProjectRate.h"
#include "au3-project-rate/QualitySettings.h"
#include "au3-realtime-effects/RealtimeEffectList.h"
#include "au3-realtime-effects/RealtimeEffectState.h"
#include "au3-exceptions/AudacityException.h"
#include "au3-strings/wxArrayStringEx.h"
#include "au3-wave-track/WaveClip.h"
#include "au3-wave-track/WaveTrack.h"
#include "au3-wx-init/SettingsWX.h"
#include "au3wrap/internal/au3project.h"
#include "effects/builtin_collection/basstreble/basstrebleeffect.h"
#include "effects/builtin_collection/dynamics/compressor/compressoreffect.h"
#include "effects/builtin_collection/dynamics/limiter/limitereffect.h"
#include "effects/builtin_collection/reverb/reverbeffect.h"
#include "framework/global/modularity/ioc.h"
#include "mod-pcm/ExportPCM.h"

namespace {
wxString wxPath(const QString& value)
{
    const auto utf8 = value.toUtf8();
    return wxString::FromUTF8(utf8.constData(), utf8.size());
}

std::string message(const TranslatableString& text)
{
    return text.Translation().ToStdString();
}

const EffectInstanceFactory* builtinEffectFactory(const PluginID& id)
{
    static au::effects::BassTrebleEffect bassTreble;
    static au::effects::CompressorEffect compressor;
    static au::effects::LimiterEffect limiter;
    static au::effects::ReverbEffect reverb;
    for (const auto* effect : std::array<const Effect*, 4>{&bassTreble, &compressor, &limiter, &reverb}) {
        // Use the same ID fields as Audacity. Built-in effect paths are portable.
        const wxArrayStringEx parts{wxString{"Effect"}, effect->GetFamily().Internal(), effect->GetVendor().Internal(),
                                    effect->GetSymbol().Internal(), effect->GetPath()};
        if (id == wxJoin(parts, '_')) {
            return effect;
        }
    }
    return nullptr;
}

struct OutputBlocker {
    const char* reason;
    std::string message;
};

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

std::optional<OutputBlocker> exportBlocker(const AudacityProject& project, bool noTracks, double endTime)
{
    if (noTracks || endTime <= 0) {
        return OutputBlocker{"no_audio", "the project has no audio to export"};
    }
    if (auto blocker = effectBlocker(RealtimeEffectList::Get(project), false)) {
        return blocker;
    }
    for (const auto* track : ExportUtils::FindExportWaveTracks(TrackList::Get(project), false)) {
        if (auto blocker = effectBlocker(RealtimeEffectList::Get(*track), false, track)) {
            return blocker;
        }
    }
    return std::nullopt;
}

QJsonObject describeEligibility(const std::optional<OutputBlocker>& blocker)
{
    QJsonObject result{{"supported", !blocker}};
    if (blocker) {
        result.insert("reason", QString::fromLatin1(blocker->reason));
        result.insert("message", QString::fromStdString(blocker->message));
    }
    return result;
}

class Progress final : public BasicUI::ProgressDialog
{
public:
    BasicUI::ProgressResult Poll(unsigned long long, unsigned long long, const TranslatableString&) override
    {
        return BasicUI::ProgressResult::Success;
    }
    bool Cancelled() const override { return false; }
    void SetMessage(const TranslatableString&) override {}
    void SetDialogTitle(const TranslatableString&) override {}
    void Reinit() override {}
};

class PulseDialog final : public BasicUI::GenericProgressDialog
{
public:
    BasicUI::ProgressResult Pulse() override { return BasicUI::ProgressResult::Success; }
};

class ConsoleUI final : public BasicUI::Services
{
public:
    void DoCallAfter(const BasicUI::Action& action) override { actions.push_back(action); }
    void DoYield() override
    {
        std::vector<BasicUI::Action> pending;
        pending.swap(actions);
        for (const auto& action : pending) {
            action();
        }
    }
    void DoShowErrorDialog(const BasicUI::WindowPlacement&, const TranslatableString& title,
                           const TranslatableString& text, const ManualPageID&,
                           const BasicUI::ErrorDialogOptions&) override
    {
        std::cerr << message(title) << " - " << message(text) << '\n';
    }
    BasicUI::MessageBoxResult DoMessageBox(const TranslatableString&, BasicUI::MessageBoxOptions) override
    {
        return BasicUI::MessageBoxResult::Cancel;
    }
    std::unique_ptr<BasicUI::ProgressDialog> DoMakeProgress(
        const TranslatableString&, const TranslatableString&, unsigned, const TranslatableString&) override
    {
        return std::make_unique<Progress>();
    }
    std::unique_ptr<BasicUI::GenericProgressDialog> DoMakeGenericProgress(
        const BasicUI::WindowPlacement&, const TranslatableString&, const TranslatableString&, int) override
    {
        return std::make_unique<PulseDialog>();
    }
    int DoMultiDialog(const TranslatableString&, const TranslatableString&, const TranslatableStrings&,
                      const ManualPageID&, const TranslatableString&, bool) override { return -1; }
    bool DoOpenInDefaultBrowser(const wxString&) override { return false; }
    std::unique_ptr<BasicUI::WindowPlacement> DoFindFocus() override { return {}; }
    void DoSetFocus(const BasicUI::WindowPlacement&) override {}
    bool IsUsingRtlLayout() const override { return false; }
    bool IsUiThread() const override { return true; }

private:
    std::vector<BasicUI::Action> actions;
};

using SQLite = std::unique_ptr<sqlite3, decltype(&sqlite3_close)>;

SQLite connect(const QString& path, int flags)
{
    sqlite3* raw = nullptr;
    const auto code = sqlite3_open_v2(path.toUtf8().constData(), &raw, flags, nullptr);
    SQLite database(raw, sqlite3_close);
    if (code != SQLITE_OK) {
        throw std::runtime_error(raw ? sqlite3_errmsg(raw) : sqlite3_errstr(code));
    }
    sqlite3_busy_timeout(raw, 1000);
    return database;
}

// SQLite handles consistent file-level copies, including committed WAL pages.
// The Audacity engine opens and makes all project-format changes on the copy.
void snapshot(const QString& source, const QString& destination)
{
    if (!QFileInfo(source).isFile() || QFileInfo::exists(destination)) {
        throw std::runtime_error("project snapshot requires an existing source and a fresh destination");
    }
    const auto input = connect(source, SQLITE_OPEN_READONLY);
    const auto output = connect(destination, SQLITE_OPEN_READWRITE | SQLITE_OPEN_CREATE);
    auto* backup = sqlite3_backup_init(output.get(), "main", input.get(), "main");
    if (!backup) {
        throw std::runtime_error(sqlite3_errmsg(output.get()));
    }
    using namespace std::chrono;
    auto idleDeadline = steady_clock::now() + seconds(10);
    int status;
    do {
        status = sqlite3_backup_step(backup, 512);
        if (status == SQLITE_OK) {
            idleDeadline = steady_clock::now() + seconds(10);
        } else if (status == SQLITE_BUSY || status == SQLITE_LOCKED) {
            std::this_thread::sleep_for(milliseconds(25));
        }
    } while (status == SQLITE_OK || ((status == SQLITE_BUSY || status == SQLITE_LOCKED) && steady_clock::now() < idleDeadline));
    const auto finish = sqlite3_backup_finish(backup);
    if (status != SQLITE_DONE || finish != SQLITE_OK) {
        throw std::runtime_error(std::string("project snapshot failed: ") + sqlite3_errstr(status == SQLITE_DONE ? finish : status));
    }
}

std::vector<WaveTrack*> waveTracks(AudacityProject& project)
{
    std::vector<WaveTrack*> result;
    for (auto* track : TrackList::Get(project).Any<WaveTrack>()) {
        result.push_back(track);
    }
    return result;
}

double number(const QJsonObject& object, const char* key, double low, double high)
{
    const auto value = object.value(QLatin1String(key));
    const double result = value.toDouble();
    if (!value.isDouble() || !std::isfinite(result) || result < low || result > high) {
        throw std::runtime_error(std::string("invalid numeric edit parameter ") + key);
    }
    return result;
}

void applyEdits(const std::vector<WaveTrack*>& tracks, const QJsonArray& edits)
{
    for (const auto& value : edits) {
        const auto edit = value.toObject();
        const int index = edit.value("track").toInt(-1);
        if (index < 0 || static_cast<size_t>(index) >= tracks.size()) {
            throw std::runtime_error("edit track index is outside the project's audio tracks");
        }
        auto& track = *tracks[index];
        if (edit.contains("name")) {
            const auto name = edit.value("name").toString();
            if (name.trimmed().isEmpty()) {
                throw std::runtime_error("track name must be nonblank");
            }
            track.SetName(wxPath(name));
        }
        if (edit.contains("gain_db")) {
            track.SetVolume(std::pow(10.0, number(edit, "gain_db", -60, 36) / 20.0));
        }
        if (edit.contains("pan")) {
            track.SetPan(number(edit, "pan", -1, 1));
        }
        if (edit.contains("mute")) {
            if (!edit.value("mute").isBool()) {
                throw std::runtime_error("mute must be a boolean");
            }
            track.SetMute(edit.value("mute").toBool());
        }
        if (edit.contains("split_at_seconds")) {
            const auto time = number(edit, "split_at_seconds", track.GetStartTime(), track.GetEndTime());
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

void exportWave(AudacityProject& project, const std::vector<WaveTrack*>& tracks, const QString& path, double endTime)
{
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

QJsonArray describeClipIntervals(const WaveTrack& track, size_t limit)
{
    QJsonArray result;
    if (limit == 0) {
        return result;
    }

    // A max heap retains only the earliest intervals that fit in the response.
    std::vector<std::array<double, 2>> earliest;
    earliest.reserve(limit);
    for (const auto& clip : track.Intervals()) {
        const std::array bounds{clip->GetPlayStartTime(), clip->GetPlayEndTime()};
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
    for (const auto& [start, end] : earliest) {
        result.append(QJsonObject{{"start_seconds", start}, {"end_seconds", end}});
    }
    return result;
}

QJsonArray describe(const std::vector<WaveTrack*>& tracks, bool includeClipIntervals)
{
    size_t remaining = 256;
    QJsonArray result;
    for (const auto* track : tracks) {
        const auto clipCount = track->GetNumClips();
        QJsonObject description{
            {"index", static_cast<int>(result.size())}, {"name", QString::fromUtf8(track->GetName().utf8_str().data())},
            {"channels", static_cast<int>(track->NChannels())},
            {"clip_count", clipCount},
            {"gain_linear", track->GetVolume()}, {"pan", track->GetPan()}, {"mute", track->GetMute()},
            {"start_seconds", track->GetStartTime()}, {"end_seconds", track->GetEndTime()},
        };
        if (includeClipIntervals) {
            const auto clips = describeClipIntervals(*track, std::min(remaining, static_cast<size_t>(clipCount)));
            remaining -= clips.size();
            description.insert("clip_intervals", clips);
            if (clips.size() < clipCount) {
                description.insert("clip_intervals_truncated", true);
            }
        }
        result.append(description);
    }
    return result;
}

QJsonObject run(const QJsonObject& request)
{
    const auto copy = request.value("staged_project").toString();
    snapshot(request.value("input").toString(), copy);
    au::au3::Au3ProjectAccessor accessor(muse::modularity::globalCtx());
    const auto load = accessor.load(copy.toStdString(), !request.value("recover_autosave").toBool());
    if (!load) {
        throw std::runtime_error("Audacity could not open the project snapshot: " + load.text());
    }
    struct Close {
        au::au3::Au3ProjectAccessor& accessor;
        ~Close() { accessor.close(); }
    } close{accessor};
    auto& project = *reinterpret_cast<AudacityProject*>(accessor.au3ProjectPtr());
    if (ProjectFileIO::Get(project).IsTemporary() && !request.value("recover_autosave").toBool()) {
        throw std::runtime_error("project has no saved document; use recover_autosave for recoverable projects");
    }
    const auto tracks = waveTracks(project);
    const auto wav = request.value("staged_wave").toString();
    const bool save = request.value("save_project").toBool();
    std::optional<OutputBlocker> saving;
    if (save) {
        if (auto blocker = saveBlocker(project, tracks)) {
            throw std::runtime_error(blocker->message);
        }
    }
    applyEdits(tracks, request.value("edits").toArray());
    if (!save) {
        saving = saveBlocker(project, tracks);
    }
    const auto endTime = TrackList::Get(project).GetEndTime();
    const auto exporting = exportBlocker(project, tracks.empty(), endTime);
    if (!wav.isEmpty()) {
        if (exporting) {
            throw std::runtime_error(exporting->message);
        }
        exportWave(project, tracks, wav, endTime);
    }
    if (save && !accessor.save(copy.toStdString())) {
        throw std::runtime_error("Audacity could not save the edited project");
    }
    int labels = 0;
    for (const auto* track : TrackList::Get(project).Any<LabelTrack>()) {
        labels += track->GetNumLabels();
    }
    const QJsonObject eligibility{
        {"save_project", describeEligibility(saving)}, {"export_wav", describeEligibility(exporting)},
    };
    return {
        {"sample_rate", ProjectRate::Get(project).GetRate()},
        {"tracks", describe(tracks, request.value("include_clip_intervals").toBool())},
        {"label_count", labels},
        {"eligibility", eligibility},
    };
}
} // namespace

int main(int argc, char** argv)
{
    const QCoreApplication app(argc, argv);
    if (argc == 2 && QString::fromUtf8(argv[1]) == "--protocol-version") {
        std::cout << "1\n";
        return 0;
    }
    if (argc != 3) {
        std::cerr << "Usage: audacity-project-worker REQUEST.json RESPONSE.json\n";
        return 2;
    }
    const wxInitializer wx;
    if (!wx.IsOk()) {
        std::cerr << "Audacity wxBase initialization failed\n";
        return 1;
    }
    wxLog::SetLogLevel(wxLOG_Warning);
    ConsoleUI ui;
    BasicUI::Install(&ui);
    try {
        QFile input(QString::fromUtf8(argv[1]));
        if (!input.open(QIODevice::ReadOnly)) {
            throw std::runtime_error("cannot read worker request");
        }
        const auto data = QJsonDocument::fromJson(input.read(1024 * 1024 + 1));
        if (!data.isObject() || input.bytesAvailable() != 0) {
            throw std::runtime_error("invalid worker request");
        }
        const auto settings = QFileInfo(input.fileName()).absolutePath();
        TempDirectory::SetDefaultTempDir(wxPath(settings));
        InitPreferences(std::make_unique<SettingsWX>(wxPath(settings + "/audacity-worker.cfg")));
        FileNames::UpdateDefaultPath(FileNames::Operation::Temp, wxPath(settings));
        // Keep creation of a ProjectRate from probing PortAudio playback devices.
        // The project XML still supplies the actual rate used for export.
        QualitySettings::DefaultSampleRate.Write(44100);
        if (!ProjectFileIO::InitializeSQL()) {
            throw std::runtime_error("Audacity SQLite initialization failed");
        }
        const RealtimeEffectState::EffectFactory::Scope effectFactory{builtinEffectFactory};
        const auto result = QJsonDocument(run(data.object())).toJson(QJsonDocument::Compact);
        QSaveFile output(QString::fromUtf8(argv[2]));
        if (!output.open(QIODevice::WriteOnly) || output.write(result) != result.size() || !output.commit()) {
            throw std::runtime_error("cannot write worker response");
        }
        BasicUI::Install(nullptr);
        return 0;
    } catch (const std::exception& error) {
        std::cerr << error.what() << '\n';
    } catch (AudacityException&) {
        std::cerr << "Audacity reported an I/O or editing error\n";
    } catch (...) {
        std::cerr << "Audacity project processing failed\n";
    }
    BasicUI::Install(nullptr);
    return 1;
}
