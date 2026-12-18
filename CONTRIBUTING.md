# Contributing

Use English for issues, pull requests, reviews, commit messages,
documentation, and other project communication. Follow the
[Code of Conduct](CODE_OF_CONDUCT.md).

## Open an issue

Search [existing issues](https://github.com/asari194617/audacity-mcp/issues)
before reporting a bug or proposing a feature. Use the appropriate
[issue template](https://github.com/asari194617/audacity-mcp/issues/new/choose)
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
python3 scripts/test-mcp-workflows.py --cli dist/audacity-desktop-mcp \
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

Publish the macOS universal archive and its corresponding source archive on
GitHub Releases. Open a pull request to update the version and SHA-256 in
[`Casks/audacity-mcp.rb`](Casks/audacity-mcp.rb).
Use the SHA-256 for `audacity-mcp-macos-universal.tar.gz` and verify that
`brew upgrade` links the new executable at the same Homebrew path.
