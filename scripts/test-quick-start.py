"""Exercise the README examples through a packaged or Homebrew executable."""

import argparse
import json
import os
from pathlib import Path
import shutil
import subprocess
import tempfile
import wave

from e2e_support import cli_call
from mcp_test_client import mcp_client


ROOT = Path(__file__).resolve().parents[1]


def example(command):
    # Use the exact documented input without executing shell code from Markdown.
    readme = (ROOT / "README.md").read_text(encoding="utf-8")
    _, start, rest = readme.partition(f"audacity-cli {command} - <<'JSON'\n")
    manifest, end, _ = rest.partition("\nJSON\n")
    assert start and end, f"Missing {command} quick start"
    return manifest


def check_examples(cli, tag, revision, portable):
    legacy = tag == "v0.2.0"
    bundled = False
    if legacy:
        cli_call(cli, "--version", status=2, error="unknown command", json_output=False)
    else:
        worker = Path.cwd() / "worker"
        worker.write_text('#!/bin/sh\ntouch "$0-started"\n', encoding="utf-8")
        worker.chmod(0o700)
        env = dict(os.environ, AUDACITY_PROJECT_WORKER=str(worker))
        modern = Path(cli).name == "audacity-cli"
        build = cli_call(cli, "--version", *(["--json"] if modern else []), environment=env)
        if modern:
            mcp = Path(cli).with_name("audacity-mcp")
            for executable in (cli, mcp):
                for flag in ("-v", "--version"):
                    run = subprocess.run([executable, flag], env=env, capture_output=True, text=True, check=True)
                    assert not run.stderr and run.stdout == f"{Path(executable).name} version {build['version']}\n", run
                    assert cli_call(executable, flag, "--json", environment=env) == build
        assert not Path("worker-started").exists(), "--version started a worker"
        assert not tag or build["version"] == tag, build
        assert not revision or build["revision"] == revision, build
        bundled = build["project_runtime_bundled"]
        if tag or portable:
            assert bundled is True, build
        print(build)

    with wave.open("source.wav", "wb") as source:
        source.setparams((1, 2, 48000, 0, "NONE", "not compressed"))
        source.writeframes(bytes(48000 * 2))
    assert cli_call(cli, "effects")
    cli_call(cli, "batch", "-", stdin=example("batch"))
    for output in ("voice.wav", "low-band.wav"):
        assert Path(output).stat().st_size > 44, output
    if not legacy:
        assert cli_call(cli, "probe", "source.wav")["frames"] == 48000
    if bundled:
        shutil.copyfile(ROOT / "testdata/projects/tone.aup3", "project.aup3")
        result = cli_call(cli, "projects", "-", stdin=example("projects"))
        assert result["status"] == "succeeded", result

    if tag in {"v0.4.0", "v0.4.1", "v0.4.2", "v0.5.0"}:
        generated = {
            "jobs": [{
                "output": "generated.wav",
                "generator": {
                    "type": "silence", "sample_rate": 48000,
                    "channels": 1, "duration_seconds": 0.1,
                },
            }],
        }
        assert cli_call(cli, "batch", "-", stdin=json.dumps(generated))["status"] == "succeeded"
        assert cli_call(cli, "probe", "generated.wav")["frames"] == 4800
        creation = {
            "jobs": [{
                "create_sample_rate": 48000,
                "imports": [{"input": "generated.wav"}],
                "output_project": "generated.aup4",
            }],
        }
        assert cli_call(cli, "projects", "-", stdin=json.dumps(creation))["status"] == "succeeded"
        assert Path("generated.aup4").is_file()

    flag = "--enable-writes" if legacy else "--enable-file-output"
    with mcp_client(cli, os.environ, flag, name="quick-start") as client:
        names = {tool["name"] for tool in client.send("tools/list")["tools"]}
        assert "audacity_process_batch" in names, names
        # Older Homebrew builds retain historical tool profiles. Current
        # builds have only headless workflows.
        assert ("audacity_invoke_menu" in names) == legacy, names
        if tag not in {"v0.2.0", "v0.3.0", "v0.4.0", "v0.4.1", "v0.4.2"}:
            assert not {"audacity_status", "audacity_list_menu", "audacity_invoke_menu"} & names, names
        if tag in {"v0.4.0", "v0.4.1", "v0.4.2", "v0.5.0"}:
            assert {
                "audacity_waveform", "audacity_spectrogram", "audacity_project_history",
                "audacity_transport", "audacity_record_audio", "audacity_apply_audio_unit",
            } <= names, names
        if tag in {"v0.4.1", "v0.4.2", "v0.5.0"}:
            capabilities = client.call("audacity_capabilities")["structuredContent"]
            assert {"create_import", "export_settings", "envelope_edits"} <= set(
                capabilities["projects"]["worker"]["features"]
            ), capabilities

        if tag == "v0.5.0":
            assert {
                "audacity_describe_batch",
                "audacity_list_project_realtime_effects",
            } <= names, names
            assert "desktop" not in capabilities, capabilities
            assert "realtime_effect_catalog" in capabilities["projects"]["worker"]["features"], capabilities
            catalog = cli_call(cli, "project-effects")
            assert catalog["available"] and len(catalog["effects"]) >= 4, catalog


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--cli", required=True, type=Path)
    parser.add_argument("--tag", help="Expected portable release tag or v0.2.0 for the legacy cask")
    parser.add_argument("--revision", help="Expected portable source commit")
    parser.add_argument("--portable", action="store_true", help="Require a bundled runtime")
    args = parser.parse_args()
    if not __debug__:
        parser.error("Run without Python optimization to enable assertions.")
    if args.tag == "v0.2.0" and (args.portable or args.revision):
        parser.error("The legacy cask has no bundled runtime or revision report.")
    cli = args.cli.absolute()
    os.environ.pop("AUDACITY_PROJECT_WORKER", None)
    with tempfile.TemporaryDirectory() as scratch:
        os.chdir(scratch)
        check_examples(cli, args.tag, args.revision, args.portable)
    print(f"Quick start passed for {cli}")
