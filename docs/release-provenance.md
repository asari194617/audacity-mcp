# Release provenance and dependency review

## Verify a download

The `audacity-tools-macos-universal` CI artifact contains the macOS executable
archive, the corresponding source archive, `dependency-inventory.txt`, and
`SHA256SUMS`. The inventory identifies the source commit, the Audacity code
used by the built-in filters, and the Go toolchain, modules and build settings
read from each slice of the signed executable. The source archive carries the
same commit in `audacity-tools-source/SOURCE_REVISION`.

Download all four files from the same successful CI run or GitHub Release.
Run the checksum check from their directory before extracting them.

```sh
shasum -a 256 -c SHA256SUMS
```

Canonical `main` and version-tag pushes also generate signed GitHub
attestations after the tests and Go vulnerability scan pass. To authenticate
a tagged release, set `tag` to the release tag and `revision` to its full commit
SHA from the repository. Verify the signed checksum list before trusting it.

```sh
gh attestation verify SHA256SUMS \
  --repo asari194617/audacity-tools \
  --signer-workflow asari194617/audacity-tools/.github/workflows/ci.yml \
  --source-ref "refs/tags/$tag" --source-digest "$revision"
shasum -a 256 -c SHA256SUMS
```

The two archives and the inventory have individual attestations as well.
Use the same command with the corresponding filename to verify one file on
its own. For a canonical `main` build, use `--source-ref refs/heads/main`
and the commit shown on that run. [GitHub CLI attestation reference](https://cli.github.com/manual/gh_attestation_verify)

For a [worker rebuild](headless-projects.md#rebuild-from-the-release-archives),
also download the `audacity-tools-native-source` artifact from the same run.
Its signed `NATIVE-SHA256SUMS` covers the Audacity archive, both Qt archives
and `README.txt` with the pinned upstream revision. Verify the list against
the same project tag and commit before extracting the sources.

```sh
gh attestation verify NATIVE-SHA256SUMS \
  --repo asari194617/audacity-tools \
  --signer-workflow asari194617/audacity-tools/.github/workflows/ci.yml \
  --source-ref "refs/tags/$tag" --source-digest "$revision"
shasum -a 256 -c NATIVE-SHA256SUMS
```

## Prepare a release

After pushing a version tag, wait for its CI run, including **Attest macOS
release files**, to pass. Download the `audacity-tools-macos-universal` and
`audacity-tools-native-source` artifacts from that run, verify both with the
preceding commands, and attach all their files unchanged to the GitHub
Release for that tag. The tagged run builds the binary and archives its
corresponding source from a clean checkout.

For a local rehearsal of the launcher packaging, use the Go version pinned
in CI and run these commands from a clean macOS checkout.

```sh
scripts/build-macos.sh
scripts/package-release.sh
(cd dist && shasum -a 256 -c SHA256SUMS)
```

## Automated dependency updates

Dependabot updates the root Go modules, the Go vulnerability scanner in
`tools/go.mod`, and GitHub Actions. The CI installer pins the CMake and Ninja
releases and their SHA-256 digests in `scripts/install-macos-build-tools.sh`.
The runtime cache key includes both native installer scripts.

The [native and toolchain dependency updates workflow](../.github/workflows/dependency-updates.yml)
checks for new stable Go, Audacity and Qt 6 releases every day at 08:37 JST.
It opens a separate pull request for each newer version. The Audacity update
resolves the release tag, recursively checks out its submodules, computes
the source tree digest, and refreshes the vendored Biquad files and their
provenance. The Qt update
uses the published SHA-256 files for both source archives. Both update
`scripts/native-dependencies.json`, which is consumed by the build and
release verification scripts. Go updates `.go-version`.

A successful proposal still requires the regular macOS CI runs and review
of upstream changes and the generated dependency inventory. A new upstream
release may require changes to the worker or its filters before it can pass.
The native runtime's indirect dependencies are selected by the pinned
Audacity recipes and Qt distribution; review their advisories as described
below.

### Enable automatic pull requests

Set the following GitHub Actions repository secrets and variable.

| Name | Type | Value |
| --- | --- | --- |
| `DEPENDENCY_UPDATE_TOKEN` | Secret | Fine-grained personal access token with Contents and Pull requests write access to this repository |
| `DEPENDENCY_UPDATE_GPG_PRIVATE_KEY` | Secret | ASCII-armored private key dedicated to automated signing, without a passphrase for noninteractive use |
| `DEPENDENCY_UPDATE_GPG_EMAIL` | Variable | Verified GitHub email associated with the signing key and token account |

Register the signing key's public key with GitHub. The workflow makes and
verifies each commit using GPG, pushes a version-specific branch, and creates
a normal pull request that triggers CI. It skips releases already proposed
and never force-pushes an existing branch.

Use the workflow's **Run workflow** button with **dry_run** enabled to
exercise release discovery, pin generation and validation without creating
branches or pull requests. Once the credentials are configured, dispatch
with **dry_run** disabled to exercise publication.

## Review dependency findings

The **Go vulnerabilities** job runs source analysis with `govulncheck` against
the Go vulnerability database for both macOS architectures with cgo enabled.
A reachable finding fails the job. Read the advisory, fixed version and call
trace in the job log. Review lower-confidence module and package findings during
scheduled triage. Update the affected Go module or the CI toolchain and rerun the
scan. Treat scanner or database failures as incomplete checks.
[Go vulnerability management](https://go.dev/doc/security/vuln/)

CI also runs each Monday and publishes `native-worker-dependencies-arm64` and
`native-worker-dependencies-x86_64` artifacts for the bundled worker builds.
A cached payload retains its original native build inventory. The inventory
identifies the local
project commit, the upstream Audacity and submodule commits, and the exact
worker architecture and SHA-256 digest. It records Muse dependency recipes and
locked prebuilt archives or source build receipts for packages found in the
worker's Ninja inputs and its macOS loader trace. The report includes SQLite's
version and source ID from the loaded library, Qt's version and startup library
hashes, and macOS-provided libraries. The upstream Qt SPDX files cover the
installed Qt modules, including third-party code inside Qt frameworks. The
loader trace observes startup and build inputs can include tools or headers.
For plugins loaded by a particular operation, review that operation's dependencies
and the final package contents as well.

The portable worker builds SQLite from the pinned SQLite amalgamation using
Audacity's dependency recipe. It keeps SQLite's default expression-depth
limit. The inventory records the source URL, checksum, and loaded version.

On each scheduled run and before a release, maintainers review these sources
against the inventory for the candidate and latest shipped release:

| Component | Advisory review |
| --- | --- |
| Audacity and its Muse source | Review the fixed commit and the feature affected. Check the vendored Biquad code and the worker separately. [Audacity security advisories](https://github.com/audacity/audacity/security/advisories) |
| Qt and its third-party components | Match the affected module and version to the loaded frameworks and their SPDX records. [Qt security advisories](https://www.qt.io/security-advisories) |
| SQLite | Match the version and source ID, then check whether project files can reach the affected parser or feature. [SQLite CVE notes](https://www.sqlite.org/cves.html) |
| Other native packages | Follow the immutable recipe link for the upstream project, source pin and patches. Review its release notes and security advisories. Also search the [GitHub Advisory Database](https://github.com/advisories) and [NVD](https://nvd.nist.gov/vuln/search) for the package and version. |

Record each applicable or uncertain advisory with its ID, affected revisions,
reachability, decision, and follow-up. Keep unpublished findings private under
the [security policy](../SECURITY.md). For an affected artifact, update the pin
or apply the upstream fix, rebuild, rerun integration and review the new
inventory before distribution. Automated update pull requests support this
review. [Dependabot update work](https://github.com/asari194617/audacity-tools/pull/7)

The native inventory describes the CI development worker. When publishing a
bundled native runtime, generate this evidence for both architecture builds
before relocation, and include the final packaged runtime file hashes, both
inventories and corresponding upstream source archives in the release checksums
and attestations. Verify the native package in the isolated runtime test before
publishing. [Standalone macOS runtime work](https://github.com/asari194617/audacity-tools/pull/5)
