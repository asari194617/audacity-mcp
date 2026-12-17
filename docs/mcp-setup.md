# Configure the local MCP server

Use the absolute path to `audacity-desktop-mcp` as the stdio command. For
project inspection or processing, build the
[Audacity 4.0.2 worker](headless-projects.md) and keep its build directory
and libraries in place. The server uses `AUDACITY_PROJECT_WORKER` from the
environment of the process launched by the MCP client. With that variable
unset, the server looks for `audacity-project-worker` beside its own executable.

## Codex configuration

For WAV output and desktop commands, register the server in Codex as follows.

```sh
codex mcp add audacity -- /absolute/path/audacity-desktop-mcp serve --enable-writes
```

For an unbundled project worker, register the server with its environment.

```sh
codex mcp add audacity \
  --env AUDACITY_PROJECT_WORKER=/absolute/path/audacity-build/project-worker/audacity-project-worker \
  -- /absolute/path/audacity-desktop-mcp serve --enable-writes
```

Use one registration and start a new Codex session. Remove `--enable-writes`
to allow project and menu inspection only, along with capabilities, effects
and desktop status.

## JSON configuration for other clients

For clients that use an `mcpServers` object, configure the local stdio server
as follows. Omit the `env` entry when using WAV or desktop workflows alone or
when a compatible worker is installed beside the server. To use read-only
tools, set `args` to `["serve"]`.

```json
{
  "mcpServers": {
    "audacity": {
      "command": "/absolute/path/audacity-desktop-mcp",
      "args": ["serve", "--enable-writes"],
      "env": {
        "AUDACITY_PROJECT_WORKER": "/absolute/path/audacity-build/project-worker/audacity-project-worker"
      }
    }
  }
}
```

## Choose a workflow

Call `audacity_capabilities` after connecting. Clients handle initialization
automatically. If sending raw stdio messages, send each JSON object on one
line. Wait for the `initialize` response before sending
`notifications/initialized` and tool requests.

```jsonl
{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-11-25","capabilities":{},"clientInfo":{"name":"example","version":"1.0.0"}}}
{"jsonrpc":"2.0","method":"notifications/initialized"}
{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"audacity_capabilities","arguments":{}}}
```

Read the report in `result.structuredContent`.

| Report field | Operation |
| --- | --- |
| `wav.process.available` | Process WAV files with `audacity_process_batch` |
| `projects.inspect.available` | Inspect saved projects with `audacity_inspect_projects` |
| `projects.process.available` | Edit, save or export projects with `audacity_process_projects` |
| `desktop.inspect.available` | Browse menus with `audacity_list_menu` |
| `desktop.invoke.available` | Dispatch commands with `audacity_invoke_menu` |

Unavailable operations include a machine-readable `reason` and a
`setup_hint`. The worker check passes only `--protocol-version`, uses a
one-second process deadline with a short pipe drain allowance, and excludes
worker output and paths from the report. A compatible worker reports
`projects.worker.protocol_version`. The report also includes each file
workflow's formats and limits and the desktop Accessibility state. Availability
reflects the current configuration and prerequisites. Check each job's result
for file-specific errors.

## WAV processing

When `wav.process.available` is true, use absolute paths and a new output file.
Call `audacity_list_effects` for the supported effect parameters.

```jsonl
{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"audacity_list_effects","arguments":{}}}
{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"audacity_process_batch","arguments":{"workers":2,"jobs":[{"input":"/absolute/path/audio/source.wav","output":"/absolute/path/audio/voice.wav","effects":[{"type":"high_pass","cutoff_hz":80},{"type":"amplify","db":-3}]}]}}}
```

## Saved Audacity projects

When `projects.inspect.available` is true, use the first request to inspect a
saved project. Use the returned track indices to construct edits. When
`projects.process.available` is true, use the second request to save an edited
copy and export audio to new paths.

```jsonl
{"jsonrpc":"2.0","id":5,"method":"tools/call","params":{"name":"audacity_inspect_projects","arguments":{"inputs":["/absolute/path/audio/legacy.aup3"]}}}
{"jsonrpc":"2.0","id":6,"method":"tools/call","params":{"name":"audacity_process_projects","arguments":{"jobs":[{"input":"/absolute/path/audio/legacy.aup3","output_project":"/absolute/path/audio/edited.aup4","output_wav":"/absolute/path/audio/edited.wav","edits":[{"track":0,"gain_db":-4}]}]}}}
```

## Desktop commands

Open one Audacity 4 instance and grant the MCP host macOS Accessibility access.
Call `audacity_status` for the focused window and use `audacity_list_menu` to
confirm the exact path and the enabled state of the command. When
`desktop.invoke.available` is true, substitute the observed menu path and
window title into the invoke request. Check Audacity after dispatch.

```jsonl
{"jsonrpc":"2.0","id":7,"method":"tools/call","params":{"name":"audacity_status","arguments":{}}}
{"jsonrpc":"2.0","id":8,"method":"tools/call","params":{"name":"audacity_list_menu","arguments":{"path":["Edit","Clip"]}}}
{"jsonrpc":"2.0","id":9,"method":"tools/call","params":{"name":"audacity_invoke_menu","arguments":{"path":["Edit","Clip","Split"],"expected_window":"Sample Project"}}}
```
