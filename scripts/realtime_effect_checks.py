"""Verify the native realtime chain editor with saved project round trips."""

import math
from pathlib import Path

from e2e_support import cli_call
from mcp_test_client import mcp_client
from project_fixtures import add_realtime_effects


def check_realtime_effect_edits(cli, environment, legacy, reference, folder, manifest, mcp_call, peak):
    catalog = cli_call(cli, "project-effects", environment=environment)
    with mcp_client(cli, environment, name="project-realtime-catalog-ci") as client:
        capabilities = client.call("audacity_capabilities")
        assert "realtime_effect_catalog" in capabilities["structuredContent"]["projects"]["worker"]["features"], capabilities
        reply = client.call("audacity_list_project_realtime_effects")
        assert not reply.get("isError") and reply["structuredContent"] == catalog, reply
    assert catalog["available"], catalog
    factories = {effect["name"]: effect for effect in catalog["effects"]}
    assert set(factories) == {"Bass and Treble", "Compressor", "Limiter", "Reverb"}, catalog
    for effect in factories.values():
        assert effect["track"] and effect["master"], effect
        for parameter in effect["parameters"]:
            assert parameter["minimum"] <= float(parameter["default"]) <= parameter["maximum"], parameter
    bass = factories["Bass and Treble"]["id"]
    reverb = factories["Reverb"]["id"]
    gain = next(parameter for parameter in factories["Bass and Treble"]["parameters"] if parameter["name"] == "Gain")
    assert gain["type"] == "number" and gain["unit"] == "dB" and gain["minimum"] <= -6 <= gain["maximum"], gain
    missing = "Effect_VST3_Synthetic_Missing_/missing.vst3"
    source_bytes = legacy.read_bytes()
    saved = folder / "edited-effect-stack.aup4"
    mixed = folder / "edited-effect-stack.wav"

    def edit(action, *, master=False, **kwargs):
        value = {"realtime_effect": {"action": action, **kwargs}}
        if master:
            value["realtime_effect"]["master"] = True
        else:
            value["track"] = 0
        return value

    # Every discovered factory and serialized parameter default must be an
    # accepted edit. Bypass the effects while checking the exported test mix.
    default_mix = folder / "discovered-effect-defaults.wav"
    defaults = {effect["id"]: {parameter["name"]: parameter["default"] for parameter in effect["parameters"]}
                for effect in factories.values()}
    discovered = mcp_call(cli, environment, {"jobs": [{
        "input": str(legacy), "output_wav": str(default_mix), "include_realtime_effects": True,
        "edits": [edit("add", effect_id=effect_id, parameters=parameters, enabled=False)
                  for effect_id, parameters in defaults.items()],
    }]})[0]
    chain = discovered["tracks"][0]["realtime_effects"]["effects"]
    assert [effect["id"] for effect in chain] == list(defaults), discovered
    for effect in chain:
        assert not effect["enabled"] and effect["parameters"] == defaults[effect["id"]], discovered
    assert math.isclose(peak(default_mix) / peak(reference), 1, abs_tol=0.002), discovered

    # Track chain ends in Reverb (bypassed), Bass and Treble (-6 dB).
    # Master chain independently adds an enabled -6 dB Bass and Treble.
    edits = [
        edit("add", effect_id=bass, parameters={gain["name"]: "-3"}),
        edit("configure", index=0, effect_id=bass, parameters={gain["name"]: "-6"}),
        edit("add", effect_id=reverb, enabled=False),
        edit("move", index=1, to_index=0, effect_id=reverb),
        edit("add", master=True, effect_id=bass, parameters={gain["name"]: "-6"}),
        edit("add", master=True, effect_id=reverb, enabled=False),
        edit("remove", master=True, index=1, effect_id=reverb),
    ]
    result = manifest(cli, [{"input": str(legacy), "output_project": str(saved),
                            "output_wav": str(mixed), "include_realtime_effects": True,
                            "edits": edits}], environment)[0]
    track_chain = result["tracks"][0]["realtime_effects"]
    assert track_chain["active"], result
    assert [effect["id"] for effect in track_chain["effects"]] == [reverb, bass], result
    assert not track_chain["effects"][0]["enabled"], result
    assert float(track_chain["effects"][1]["parameters"]["Gain"]) == -6, result
    assert result["master_realtime_effects"]["effects"][0]["id"] == bass, result
    assert math.isclose(peak(mixed) / peak(reference), 10 ** (-12 / 20), abs_tol=0.002), result

    reopened = mcp_call(cli, environment, {"inputs": [str(saved)], "include_realtime_effects": True},
                        tool="audacity_inspect_projects")[0]
    assert reopened["tracks"][0]["realtime_effects"] == track_chain, reopened
    assert reopened["master_realtime_effects"] == result["master_realtime_effects"], reopened

    bypassed = folder / "bypassed-effect-stack.wav"
    bypass = mcp_call(cli, environment, {"jobs": [{"input": str(saved), "output_wav": str(bypassed),
                       "include_realtime_effects": True, "edits": [
                           edit("chain_enable", master=True, enabled=False),
                           edit("enable", index=1, enabled=False),
                       ]}]})[0]
    assert not bypass["master_realtime_effects"]["active"], bypass
    assert not bypass["tracks"][0]["realtime_effects"]["effects"][1]["enabled"], bypass
    assert math.isclose(peak(bypassed) / peak(reference), 1, abs_tol=0.002), bypass

    for index, operation in enumerate([
        edit("configure", index=1, parameters={"unknown parameter": "1"}),
        edit("configure", index=1, parameters={"Gain": "invalid"}),
        edit("configure", index=1, parameters={"Gain": "999999"}),
        edit("remove", index=99),
        edit("enable", index=1, effect_id=reverb, enabled=False),
        edit("add", master=True, effect_id=missing),
    ]):
        destination = folder / f"invalid-effect-edit-{index}.aup4"
        failure = manifest(cli, [{"input": str(saved), "output_project": str(destination),
                                  "edits": [operation]}], environment, expected_exit=1)[0]
        expected = {1: "invalid_job", 5: "unsupported_realtime_effect"}.get(index, "invalid_realtime_effect_edit")
        assert failure["error_code"] == expected, failure
        if expected != "invalid_job":
            assert failure["edit_index"] == 0, failure
        assert not destination.exists(), failure

    unavailable = folder / "unsupported-effect-inspection.aup3"
    add_realtime_effects(legacy, unavailable, track=(missing, True, True))
    inspected = mcp_call(cli, environment, {"inputs": [str(unavailable)], "include_realtime_effects": True},
                         tool="audacity_inspect_projects")[0]
    effect = inspected["tracks"][0]["realtime_effects"]["effects"][0]
    assert effect["id"] == missing and not effect["available"] and effect["enabled"], inspected
    assert not inspected["eligibility"]["save_project"]["supported"], inspected
    assert legacy.read_bytes() == source_bytes
    assert Path(saved).exists()
