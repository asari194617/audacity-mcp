"""Run assertions against the public CLI entry point."""

import json
import subprocess


def cli_call(cli, *args, stdin=None, environment=None, status=0, error=None, json_output=True):
    command = [cli, *args]
    run = subprocess.run(
        command, input=stdin or "", capture_output=True, text=True,
        timeout=90, env=environment,
    )
    assert run.returncode == status, (command, run.returncode, run.stdout, run.stderr)
    if error is None:
        assert not run.stderr, (command, run.stderr)
    else:
        assert error in run.stderr, (command, run.stdout, run.stderr)
    if not json_output:
        assert not run.stdout, (command, run.stdout)
        return None
    return json.loads(run.stdout)
