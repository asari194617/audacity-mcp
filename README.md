# Audacity Desktop MCP

A local MCP server and command-line tool for the standard Audacity 4 desktop
application on macOS. It uses the macOS Accessibility API to read the app's
menu bar and dispatch enabled commands while you watch Audacity.

This project is independent of Audacity, Muse Group, and OpenAI.

## What it can do

- Discover the installed version, running instances, Accessibility access, and
  focused window title.
- Inspect menu items, submenus, and enabled states using the titles Audacity
  exposes in its current language.
- Dispatch menu commands such as splitting an existing selection, undoing an
  edit, or opening the export dialog. Configure MCP write tools explicitly.

Audacity must be running in your desktop session. The bridge works at the menu
level. Timeline selection, dialog interaction, sample editing APIs, and
headless project processing are outside the current scope. A successful
dispatch can still open a dialog or start work that Audacity completes later.

## Setup

You need macOS 13 or later, Audacity 4 (including the Homebrew cask), and
[uv](https://docs.astral.sh/uv/). Python 3.11 or later is supported. The
development workflow uses Python 3.13. Install from this checkout during early
development.

```sh
git clone https://github.com/asari194617/audacity-mcp.git
cd audacity-mcp
uv sync --locked --python 3.13
uv run --locked audacity-desktop-mcp status
```

If `accessibility_granted` is false, run
`uv run --locked audacity-desktop-mcp status --request-access` in the same
terminal. Open **System Settings → Privacy & Security → Accessibility** and
grant access to the terminal or executable that macOS identifies. Restart the
host if macOS requires it. For a separate host such as Codex Desktop, check
`audacity_status` from that host and grant access there as needed. The grant is
managed by macOS and may apply to the host, so use a host you trust.

### Codex

From the repository checkout, register the local MCP server. The command uses
absolute paths so it can work outside the checkout.

```sh
codex mcp add audacity -- "$(command -v uv)" --directory "$PWD" run --locked audacity-desktop-mcp serve
```

Restart Codex or start a fresh session. Run `/mcp` and ask it to call
`audacity_status` and list the current menu. For Codex Desktop, the same
command and arguments can be entered in **Settings → MCP servers** using STDIO.
Other MCP clients can launch the server with the same command and arguments.

Include `--enable-writes` after `serve` when registering the server if you
want it to dispatch commands. The local server publishes read-only tools by
default. Use client-side approval for editing commands.

| MCP tool | What it does |
| --- | --- |
| `audacity_status` | Reports the version, running process IDs, Accessibility access, and focused window title |
| `audacity_list_menu` | Lists top-level menus or one exact path of menu titles |
| `audacity_invoke_menu` | With writes enabled, dispatches a menu command and can check the expected window title first |

### Terminal

```sh
uv run --locked audacity-desktop-mcp menu
uv run --locked audacity-desktop-mcp menu Edit
uv run --locked audacity-desktop-mcp menu Edit 'Clip'
uv run --locked audacity-desktop-mcp invoke --expect-window 'Sample Project' Edit 'Clip' Split
```

Use the exact menu path and window title reported on your Mac. The last example
assumes you have focused a disposable project named `Sample Project` and
selected a clip or cursor position. Commands write JSON to stdout. Input or
execution failures exit with a diagnostic on stderr.

## Development

```sh
uv sync --locked --python 3.13
uv run --locked ruff check .
uv run --locked ruff format --check .
uv build
uv run --locked pytest --cov --cov-report=term-missing --cov-report=xml --cov-report=html
```

The `Quality` check runs on each PR and covers linting, formatting, package
builds, unit tests, and a real MCP stdio handshake on macOS. Tests require no
interactive Accessibility permission. The branch coverage gate is 90%.
GitHub Actions writes a coverage table to the run summary and publishes HTML
and XML in the `coverage` artifact.

See [architecture and trade-offs](docs/architecture.md) and the
[manual macOS smoke test](docs/manual-smoke-test.md).

## License

[MIT](LICENSE).
