# Accessibility

We aim to make the Audacity Desktop MCP command-line tools and documentation
usable with keyboard navigation and assistive technology. We welcome reports
about barriers in setup, command output, and the documented workflows.

## Supported environments and limitations

- The command-line tools run on supported versions of macOS. The WAV batch
  commands work without the Audacity desktop app, and saved-project commands
  can run without the GUI when the optional project worker is installed.
  See the [installation guide](README.md#install) for setup.
- The desktop commands require a running Audacity 4 app and macOS
  Accessibility permission. They depend on the menu titles and focused
  window exposed by Audacity. A menu command can open a dialog that requires
  interaction in Audacity.
- The MCP server exchanges messages with the client over local standard
  input and output.
  Keyboard navigation and screen reader support in an MCP client depend on
  the client you use.

## Report a barrier

Use the [bug report template](https://github.com/asari194617/audacity-mcp/issues/new?template=bug_report.md).
Describe the task you were trying to complete, where you encountered the
barrier, and what would have helped. If relevant and comfortable to share,
include your macOS version, terminal or MCP client, and assistive technology.
