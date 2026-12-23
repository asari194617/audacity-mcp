# Security Policy

Maintainers triage vulnerability reports against the current `main` branch
and the latest release, including prereleases. If you are using an older
build, include its release tag or commit in your report.

## Report a vulnerability

Use GitHub's
[private vulnerability reporting form](https://github.com/asari194617/audacity-tools/security/advisories/new).
Submit the report in English and keep vulnerability details in the private
report while maintainers investigate.

Include the affected release or commit, macOS version, and the affected
workflow, such as the CLI, MCP server, or desktop controls. Describe the
conditions under which the issue occurs and its potential impact. Use
redacted logs or sample data and remove credentials and personal
information before attaching anything.

Maintainers may ask for more information in the private report and will
coordinate disclosure there.

## Local MCP filesystem scope

The stdio server runs under the host account. Operators can limit the
headless tools' job paths with [filesystem roots](README.md#restrict-headless-mcp-file-access).
Keep the configured roots, their contents and mounts, the system temporary
directory, the configured worker and its libraries under trusted local
control. Files reached under a configured root include mounted content and
existing hard links in that tree.

The path policy applies to headless job inputs and destinations. The worker
and its libraries still run with host permissions. The optional desktop menu
commands act through the running Audacity application with its usual access.
Use operating-system isolation when a deployment needs to constrain those
processes or protect against hostile local changes to the workspace.

## Dependency review

See the [release and dependency review procedure](docs/release-provenance.md)
for Go scanner findings, native advisories, and release verification.
