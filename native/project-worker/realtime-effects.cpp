// SPDX-License-Identifier: GPL-3.0-only
#include "realtime-effects.h"

#include <QJsonArray>

#include <algorithm>
#include <cmath>
#include <utility>

#include "au3-components/SettingsVisitor.h"
#include "au3-effects/Effect.h"
#include "au3-realtime-effects/RealtimeEffectList.h"
#include "au3-realtime-effects/RealtimeEffectState.h"
#include "protocol.h"
#include "runtime.h"

namespace project_worker {
namespace {
QString text(const wxString& value)
{
    return QString::fromUtf8(value.utf8_str().data());
}

bool validText(const QJsonValue& value)
{
    const auto string = value.toString();
    return value.isString() && !string.trimmed().isEmpty() && string.toUtf8().size() <= 1024
        && !string.contains(QChar::Null);
}

std::optional<int> effectIndex(const QJsonObject& object, const char* key)
{
    if (!object.contains(key)) {
        return std::nullopt;
    }
    const auto index = object.value(key).toInt(-1);
    if (index < 0) {
        throw std::runtime_error("realtime effect index must be a nonnegative integer");
    }
    return index;
}

std::optional<bool> effectEnabled(const QJsonObject& object, const char* key)
{
    if (!object.contains(key)) {
        return std::nullopt;
    }
    const auto value = object.value(key);
    if (!value.isBool()) {
        throw std::runtime_error("realtime effect enable state must be boolean");
    }
    return value.toBool();
}

void configure(RealtimeEffectState& state, const QJsonObject& parameters, std::size_t editIndex)
{
    if (parameters.isEmpty()) {
        return;
    }
    const auto* effect = state.GetEffect();
    CommandParameters settings;
    auto access = state.GetAccess();
    auto current = access->Get();
    if (!effect->SaveSettings(current, settings)) {
        throw EditError{"invalid_realtime_effect_edit", editIndex, "cannot read realtime effect settings"};
    }
    for (auto it = parameters.constBegin(); it != parameters.constEnd(); ++it) {
        const auto name = wxPath(it.key());
        bool parsed = false;
        const auto number = it.value().toString().toDouble(&parsed);
        if (!parsed || !std::isfinite(number) || !settings.HasEntry(name)
            || !settings.Write(name, wxPath(it.value().toString()))) {
            throw EditError{"invalid_realtime_effect_edit", editIndex, "unknown realtime effect parameter or malformed value"};
        }
    }
    if (!effect->LoadSettings(settings, current)) {
        throw EditError{"invalid_realtime_effect_edit", editIndex, "invalid realtime effect parameter value"};
    }
    // Audacity's legacy parameter reader can substitute defaults for malformed
    // values. Require the serialized new values to match the numeric request,
    // allowing only the rounding of the worker's eight-digit serialization.
    CommandParameters updated;
    if (!effect->SaveSettings(current, updated)) {
        throw EditError{"invalid_realtime_effect_edit", editIndex, "cannot verify realtime effect settings"};
    }
    for (auto it = parameters.constBegin(); it != parameters.constEnd(); ++it) {
        const auto expected = it.value().toString().toDouble();
        double actual;
        if (!updated.Read(wxPath(it.key()), &actual) || !std::isfinite(actual)
            || std::abs(actual - expected) > 1e-7 * std::max(std::abs(expected), 1e-12)) {
            throw EditError{"invalid_realtime_effect_edit", editIndex, "realtime effect parameter did not round-trip"};
        }
    }
    access->Set(std::move(current));
    access->Flush();
}

QJsonObject describeParameters(const RealtimeEffectState& state)
{
    QJsonObject result;
    CommandParameters parameters;
    if (const auto* effect = state.GetEffect(); effect && effect->SaveSettings(state.GetSettings(), parameters)) {
        wxString key;
        long entryIndex;
        for (bool found = parameters.GetFirstEntry(key, entryIndex); found;
             found = parameters.GetNextEntry(key, entryIndex)) {
            result.insert(text(key), text(parameters.Read(key, "")));
        }
    }
    return result;
}

// Audacity's settings visitor exposes native types and ranges but does not
// include units. The built-in controls below have stable, known semantics.
QString unitForParameter(const QString& name)
{
    if (name.endsWith("Db") || name == "Bass" || name == "Treble"
        || name == "Gain" || name == "WetGain" || name == "DryGain") {
        return "dB";
    }
    if (name.endsWith("Ms") || name == "Delay") {
        return "ms";
    }
    if (name == "RoomSize" || name == "Reverberance" || name == "HfDamping"
        || name == "ToneLow" || name == "ToneHigh" || name == "StereoWidth") {
        return "%";
    }
    if (name == "compressionRatio") {
        return "ratio";
    }
    return {};
}

class CatalogVisitor final : public ConstSettingsVisitor
{
public:
    explicit CatalogVisitor(QJsonObject defaults) : mDefaults(std::move(defaults)) {}

    void Define(bool, const wxChar* key, bool, bool minimum, bool maximum, bool) override
    {
        append(key, "boolean", minimum, maximum);
    }
    void Define(size_t, const wxChar* key, int, int minimum, int maximum, int) override
    {
        append(key, "integer", minimum, maximum);
    }
    void Define(int, const wxChar* key, int, int minimum, int maximum, int) override
    {
        append(key, "integer", minimum, maximum);
    }
    void Define(float, const wxChar* key, float, float minimum, float maximum, float) override
    {
        append(key, "number", minimum, maximum);
    }
    void Define(double, const wxChar* key, float, float minimum, float maximum, float) override
    {
        append(key, "number", minimum, maximum);
    }
    void Define(double, const wxChar* key, double, double minimum, double maximum, double) override
    {
        append(key, "number", minimum, maximum);
    }

    QJsonArray parameters() const
    {
        if (mParameters.size() != mDefaults.size()) {
            throw std::runtime_error("unsupported realtime effect parameter type");
        }
        return mParameters;
    }

private:
    void append(const wxChar* key, const char* type, double minimum, double maximum)
    {
        // Serialized keys normalize spaces and other separators; match the
        // names returned when inspecting an existing effect instance.
        const auto name = text(CommandParameters::NormalizeName(wxString(key)));
        const auto value = mDefaults.value(name);
        if (!value.isString()) {
            throw std::runtime_error("realtime effect visitor and serialized settings differ");
        }
        QJsonObject parameter{{"name", name}, {"type", type}, {"default", value},
                              {"minimum", minimum}, {"maximum", maximum}};
        const auto unit = unitForParameter(name);
        if (!unit.isEmpty()) {
            parameter.insert("unit", unit);
        }
        mParameters.append(parameter);
    }

    QJsonObject mDefaults;
    QJsonArray mParameters;
};
} // namespace

QJsonObject describeRealtimeFactory(const Effect& effect, const wxString& id)
{
    auto state = RealtimeEffectState::make_shared(id);
    if (!state->GetEffect()) {
        throw std::runtime_error("cannot instantiate built-in realtime effect");
    }
    // Use the actual serialized settings of a fresh state, the same state
    // created by add, and visit its native parameter definitions.
    CatalogVisitor visitor(describeParameters(*state));
    if (!effect.VisitSettings(visitor, state->GetSettings())) {
        throw std::runtime_error("cannot visit built-in realtime effect settings");
    }
    return QJsonObject{{"id", text(id)}, {"name", text(effect.GetSymbol().Internal())},
                       {"track", true}, {"master", true}, {"parameters", visitor.parameters()}};
}

std::optional<RealtimeEffectEdit> parseRealtimeEffect(const QJsonValue& field)
{
    if (field.isUndefined() || field.isNull()) {
        return std::nullopt;
    }
    if (!field.isObject()) {
        throw std::runtime_error("realtime_effect must be an object");
    }
    const auto object = field.toObject();
    RealtimeEffectEdit edit;
    edit.action = object.value("action").toString();
    edit.master = effectEnabled(object, "master").value_or(false);
    if (object.contains("effect_id")) {
        if (!validText(object.value("effect_id"))) {
            throw std::runtime_error("invalid realtime effect ID");
        }
        edit.effectID = object.value("effect_id").toString();
    }
    edit.index = effectIndex(object, "index");
    edit.toIndex = effectIndex(object, "to_index");
    edit.enabled = effectEnabled(object, "enabled");
    if (object.contains("parameters")) {
        const auto parameters = object.value("parameters");
        if (!parameters.isObject() || parameters.toObject().size() > 64) {
            throw std::runtime_error("invalid realtime effect parameter map");
        }
        edit.parameters = parameters.toObject();
        for (auto it = edit.parameters.constBegin(); it != edit.parameters.constEnd(); ++it) {
            if (!validText(QJsonValue(it.key())) || !validText(it.value())) {
                throw std::runtime_error("invalid realtime effect parameter name or value");
            }
        }
    }
    const bool params = !edit.parameters.isEmpty();
    bool valid = false;
    if (edit.action == "add") {
        valid = !edit.effectID.isEmpty() && !edit.index && !edit.toIndex;
    } else if (edit.action == "remove") {
        valid = edit.index && !edit.toIndex && !edit.enabled && !params;
    } else if (edit.action == "move") {
        valid = edit.index && edit.toIndex && !edit.enabled && !params;
    } else if (edit.action == "enable") {
        valid = edit.index && !edit.toIndex && edit.enabled && !params;
    } else if (edit.action == "configure") {
        valid = edit.index && !edit.toIndex && !edit.enabled && params;
    } else if (edit.action == "chain_enable") {
        valid = !edit.index && !edit.toIndex && edit.enabled && edit.effectID.isEmpty() && !params;
    }
    if (!valid) {
        throw std::runtime_error("invalid realtime effect action arguments");
    }
    return edit;
}

void editRealtimeEffect(RealtimeEffectList& chain, const RealtimeEffectEdit& edit, std::size_t editIndex)
{
    if (edit.action == "chain_enable") {
        chain.SetActive(*edit.enabled);
        return;
    }
    if (edit.action == "add") {
        auto state = RealtimeEffectState::make_shared(wxPath(edit.effectID));
        if (!state->GetEffect()) {
            throw EditError{"unsupported_realtime_effect", editIndex, "realtime effect is unavailable"};
        }
        configure(*state, edit.parameters, editIndex);
        if (edit.enabled) {
            state->SetActive(*edit.enabled);
        }
        if (!chain.AddState(state)) {
            throw EditError{"invalid_realtime_effect_edit", editIndex, "cannot add realtime effect"};
        }
        return;
    }
    const auto index = static_cast<std::size_t>(*edit.index);
    if (index >= chain.GetStatesCount()
        || (edit.toIndex && static_cast<std::size_t>(*edit.toIndex) >= chain.GetStatesCount())) {
        throw EditError{"invalid_realtime_effect_edit", editIndex, "realtime effect index is outside the chain"};
    }
    auto state = chain.GetStateAt(index);
    if (!edit.effectID.isEmpty() && state->GetID() != wxPath(edit.effectID)) {
        throw EditError{"invalid_realtime_effect_edit", editIndex, "realtime effect ID guard did not match"};
    }
    if (!state->GetEffect()) {
        throw EditError{"unsupported_realtime_effect", editIndex, "realtime effect is unavailable"};
    }
    if (edit.action == "remove") {
        chain.RemoveState(state);
    } else if (edit.action == "move") {
        chain.MoveEffect(index, static_cast<std::size_t>(*edit.toIndex));
    } else if (edit.action == "enable") {
        state->SetActive(*edit.enabled);
    } else if (edit.action == "configure") {
        configure(*state, edit.parameters, editIndex);
    }
}

QJsonObject describeRealtimeEffects(const RealtimeEffectList& chain, std::size_t& remaining)
{
    QJsonArray effects;
    for (std::size_t index = 0; index < chain.GetStatesCount() && remaining > 0; ++index, --remaining) {
        auto state = chain.GetStateAt(index);
        QJsonObject effect{
            {"index", static_cast<int>(index)},
            {"id", text(state->GetID())},
            {"enabled", state->IsEnabled()},
            {"available", state->GetEffect() != nullptr},
        };
        const auto parameters = describeParameters(*state);
        if (!parameters.isEmpty()) {
            effect.insert("parameters", parameters);
        }
        effects.append(effect);
    }
    return QJsonObject{{"active", chain.IsActive()}, {"effects", effects},
                       {"truncated", static_cast<std::size_t>(effects.size()) < chain.GetStatesCount()}};
}
} // namespace project_worker
