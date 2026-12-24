// SPDX-License-Identifier: GPL-3.0-only
#include "runtime.h"

#include <QJsonArray>

#include <array>
#include <iostream>
#include <memory>
#include <stdexcept>
#include <string>
#include <vector>

#include <wx/init.h>
#include <wx/log.h>

#include "au3-basic-ui/BasicUI.h"
#include "au3-files/FileNames.h"
#include "au3-files/TempDirectory.h"
#include "au3-preferences/Prefs.h"
#include "au3-project-file-io/ProjectFileIO.h"
#include "au3-project-rate/QualitySettings.h"
#include "au3-realtime-effects/RealtimeEffectState.h"
#include "au3-strings/wxArrayStringEx.h"
#include "au3-wx-init/SettingsWX.h"
#include "effects/builtin_collection/basstreble/basstrebleeffect.h"
#include "effects/builtin_collection/dynamics/compressor/compressoreffect.h"
#include "effects/builtin_collection/dynamics/limiter/limitereffect.h"
#include "effects/builtin_collection/reverb/reverbeffect.h"

#include "operations.h"

namespace project_worker {
wxString wxPath(const QString& value)
{
    const auto utf8 = value.toUtf8();
    return wxString::FromUTF8(utf8.constData(), utf8.size());
}

namespace {
std::string message(const TranslatableString& text)
{
    return text.Translation().ToStdString();
}

std::array<const Effect*, 4> builtinEffects()
{
    static au::effects::BassTrebleEffect bassTreble;
    static au::effects::CompressorEffect compressor;
    static au::effects::LimiterEffect limiter;
    static au::effects::ReverbEffect reverb;
    return {&bassTreble, &compressor, &limiter, &reverb};
}

PluginID builtinEffectID(const Effect& effect)
{
    // Use the same ID fields as Audacity. Built-in effect paths are portable.
    const wxArrayStringEx parts{wxString{"Effect"}, effect.GetFamily().Internal(), effect.GetVendor().Internal(),
                                effect.GetSymbol().Internal(), effect.GetPath()};
    return wxJoin(parts, '_');
}

const EffectInstanceFactory* builtinEffectFactory(const PluginID& id)
{
    for (const auto* effect : builtinEffects()) {
        if (id == builtinEffectID(*effect)) {
            return effect;
        }
    }
    return nullptr;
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

template<typename Operation>
auto withAudacity(const QString& settings, Operation operation)
{
    const wxInitializer wx;
    if (!wx.IsOk()) {
        throw std::runtime_error("Audacity wxBase initialization failed");
    }
    wxLog::SetLogLevel(wxLOG_Warning);
    ConsoleUI ui;
    BasicUI::Install(&ui);
    struct UninstallUI {
        ~UninstallUI() { BasicUI::Install(nullptr); }
    } uninstall;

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
    return operation();
}
} // namespace

Response runWithAudacity(const Request& request, const QString& settings)
{
    return withAudacity(settings, [&] { return runProject(request); });
}

QJsonObject listRealtimeEffects(const QString& settings)
{
    return withAudacity(settings, [] {
        QJsonArray effects;
        for (const auto* effect : builtinEffects()) {
            effects.append(describeRealtimeFactory(*effect, builtinEffectID(*effect)));
        }
        return QJsonObject{{"effects", effects}};
    });
}
} // namespace project_worker
