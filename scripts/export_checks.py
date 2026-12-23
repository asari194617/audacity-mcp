"""Verify configurable project mix export with the real worker."""

import json
import wave

from e2e_support import cli_call
from mcp_test_client import mcp_client


def check_configurable_export(cli, environment, source, folder):
    output = folder / "configured-mix.wav"
    job = {
        "input": str(source),
        "output_wav": str(output),
        "export": {
            "sample_rate": 16000,
            "channels": 2,
            "encoding": "pcm24",
            "start_seconds": 0.05,
            "end_seconds": 0.15,
            "tags": {"title": "Selected mix"},
        },
    }
    batch = {"jobs": [job]}
    checked = cli_call(
        cli, "projects", "-", stdin=json.dumps({**batch, "dry_run": True}),
        environment=environment,
    )
    expected = {"frames": 1600, "channels": 2, "sample_rate": 16000, "encoding": "pcm24"}
    assert checked["jobs"][0]["export"] == expected and not output.exists(), checked
    with mcp_client(cli, environment, "--enable-file-output", name="configured-export-test", timeout=90) as client:
        reply = client.call("audacity_process_projects", batch)
    result = reply["structuredContent"]["jobs"][0]
    assert result["status"] == "succeeded" and result["export"] == expected, reply
    with wave.open(str(output), "rb") as stream:
        assert stream.getnchannels() == 2 and stream.getnframes() == 1600
        assert stream.getframerate() == 16000 and stream.getsampwidth() == 3
        samples = stream.readframes(stream.getnframes())
        assert any(samples) and all(samples[i:i + 3] == samples[i + 3:i + 6]
                                    for i in range(0, len(samples), 6))
    assert b"INAM\r\x00\x00\x00Selected mix\x00" in output.read_bytes()

    floating = folder / "configured-float.wav"
    job["output_wav"] = str(floating)
    job["export"]["encoding"] = "float32"
    actual = cli_call(cli, "projects", "-", stdin=json.dumps(batch), environment=environment)
    assert actual["jobs"][0]["export"] == {**expected, "encoding": "float32"}, actual
    probe = cli_call(cli, "probe", str(floating), environment=environment)
    assert probe["encoding"] == "ieee_float" and probe["bit_depth"] == 32, probe
