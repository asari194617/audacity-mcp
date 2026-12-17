# Security Policy

Maintainers triage vulnerability reports against the current `main` branch
and the latest release, including prereleases. If you are using an older
build, include its release tag or commit in your report.

## Report a vulnerability

Use GitHub's
[private vulnerability reporting form](https://github.com/asari194617/audacity-mcp/security/advisories/new).
Submit the report in English and keep vulnerability details in the private
report while maintainers investigate.

Include the affected release or commit, macOS version, and the affected
workflow, such as the CLI, MCP server, or desktop controls. Describe the
conditions under which the issue occurs and its potential impact. Use
redacted logs or sample data and remove credentials and personal
information before attaching anything.

Maintainers may ask for more information in the private report and will
coordinate disclosure there.

## Dependency review

See the [release and dependency review procedure](docs/release-provenance.md)
for Go scanner findings, native advisories, and release verification.
