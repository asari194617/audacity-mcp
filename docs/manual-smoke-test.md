# Manual macOS smoke test

## Headless

1. Use the universal portable executable from CI and verify its slices with
   `xcrun lipo -archs dist/audacity-cli`. Quit Audacity before testing
   the headless workflows.
2. Run `effects` and use the README manifest with a disposable WAV. Compare
   output file lengths and listen to the filtered outputs.
3. Run the same manifest again. Check that existing output files remain intact
   and that the second command reports a failure in each job.
4. Start the MCP server with `--enable-file-output`. Call
   `audacity_capabilities` and verify that the WAV and project workflows are
   available. Call `audacity_probe_wav` and use
   `audacity_process_batch` with two fresh output paths and compare its results
   to the CLI results.
5. Use the [project manifest](headless-projects.md#manifest) with a disposable
   saved project. Verify the edited `.aup4` copy and exported WAV. For a local
   stdio test of WAV processing and missing-worker behavior, follow
   [the contributor instructions](../CONTRIBUTING.md#develop-and-test).
   Confirm that Audacity stays closed and no Accessibility prompt appears.
