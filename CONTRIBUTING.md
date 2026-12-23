# Contributing

Use English for issues, pull requests, reviews, commit messages,
documentation, and other project communication. Follow the
[Code of Conduct](CODE_OF_CONDUCT.md).

## Open an issue

Search [existing issues](https://github.com/asari194617/audacity-tools/issues)
before reporting a bug or proposing a feature. Use the appropriate
[issue template](https://github.com/asari194617/audacity-tools/issues/new/choose)
and include enough context for someone else to understand the problem.
Report vulnerabilities through the [security policy](SECURITY.md).

## Develop and test

Check the [macOS build prerequisites](README.md#install) and the
[development commands](README.md#development). Create a branch from the
current `main` branch and keep the change focused.

- For Go changes, run `gofmt` on edited Go files, then run `go vet ./...`
  and the race and coverage command in the README.
- For desktop changes, follow the [manual macOS smoke test](docs/manual-smoke-test.md).
- For changes to saved-project processing, see the
  [headless project worker guide](docs/headless-projects.md) for the pinned
  Audacity source and worker build steps.
- Update affected documentation when commands, configuration, or behavior
  change. Use disposable audio and project files when testing.

After building the launcher with `scripts/build-macos.sh`, run the headless
agent workflow smoke test with Audacity closed:

```sh
python3 scripts/test-mcp-workflows.py --cli dist/audacity-cli \
    --project testdata/projects/tone.aup3
```

The smoke test exercises WAV processing and simulates a missing project worker.
CI tests saved-project processing with the bundled native runtime. The Go suite
also tests desktop Accessibility denial over MCP stdio with a simulated backend.

## Submit a pull request

Open a pull request against `main` and describe the change, its motivation,
and the checks you ran. Link related issues and call out any validation
that still needs to be done. The `Quality` CI check must pass before merge.

## Update the Homebrew cask for a release

Keep the cask on its published version until the new tagged portable
executable and corresponding sources (including Audacity and Qt) are on
GitHub Releases. Follow the [release verification steps](docs/release-provenance.md)
for the published files. Keep `tag` and `revision` set to the verified release
tag and full commit. Packaging runs the README examples against the extracted
archive and checks the revision, runtime and, on tag builds, version.

In [`Casks/audacity-tools.rb`](Casks/audacity-tools.rb), set `version` to the
tag without `v` and `sha256` to the verified `SHA256SUMS` entry for
`audacity-tools-macos-universal.tar.gz`. Update the README compatibility table
and Homebrew examples in the same pull request.

The [Homebrew workflow](.github/workflows/homebrew.yml) tests cask pull
requests on a disposable Mac. It installs the base revision of the cask,
upgrades it to the proposed version, then uninstalls and performs a clean
install. It runs the README examples at the same executable path each time
and verifies the version and revision against the published tag for every
portable build. Confirm the workflow passed before merging.

To repeat the checks manually, use a disposable Mac with a fresh Homebrew
installation. Run these commands in the checkout with the proposed cask.
Set `previous` to the tag installed by the current tap. For a cask-token
rename, follow the migration procedure in the Homebrew workflow.

```sh
export HOMEBREW_NO_AUTO_UPDATE=1
tap=asari194617/audacity-tools
cask="$tap/audacity-tools"
cli="$(brew --prefix)/bin/audacity-cli"
brew tap "$tap" https://github.com/asari194617/audacity-tools.git
# Review the cask before trusting it on Homebrew versions that require trust.
if brew help trust >/dev/null 2>&1; then
  brew trust --cask "$cask"
fi
brew install --cask "$cask"
brew list --cask --versions audacity-tools
python3 scripts/test-quick-start.py --cli "$cli" --tag "$previous"

cp Casks/audacity-tools.rb "$(brew --repository "$tap")/Casks/audacity-tools.rb"
brew upgrade --cask "$cask"
python3 scripts/test-quick-start.py --cli "$cli" --tag "$tag" --revision "$revision"
brew uninstall --cask "$cask"
brew install --cask "$cask"
python3 scripts/test-quick-start.py --cli "$cli" --tag "$tag" --revision "$revision"
```
