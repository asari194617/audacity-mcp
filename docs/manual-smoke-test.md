# Manual macOS smoke test

## Headless

1. Use the universal portable executable from CI and verify its slices with
   `xcrun lipo -archs dist/audacity-desktop-mcp`. Quit Audacity before testing
   the headless workflows.
2. Run `effects` and use the README manifest with a disposable WAV. Compare
   output file lengths and listen to the filtered outputs.
3. Run the same manifest again. Check that existing output files remain intact
   and that the second command reports a failure in each job.
4. Start the MCP server with `--enable-file-output`. Call
   `audacity_capabilities` and verify that the WAV and project workflows are
   available. Desktop inspection should report `audacity_not_running`, and
   desktop dispatch should be unavailable. Call `audacity_probe_wav` and use
   `audacity_process_batch` with two fresh output paths and compare its results
   to the CLI results.
5. Use the [project manifest](headless-projects.md#manifest) with a disposable
   saved project. Verify the edited `.aup4` copy and exported WAV. For a local
   stdio test of WAV processing and missing-worker behavior, follow
   [the contributor instructions](../CONTRIBUTING.md#develop-and-test).
   Confirm that Audacity stays closed and no Accessibility prompt appears.

## Desktop

1. Open Audacity 4 and create two disposable empty projects. Grant macOS
   Accessibility access to the host as needed. Start a local MCP server with
   `--enable-desktop-writes` and keep Audacity in the foreground when calling its tools.
2. Call `audacity_list_menu` under Tracks to find the exact path for adding a
   mono track. Record the `desktop.observation_id` from the first project.
3. Switch to the second project and invoke the track command with the recorded
   ID. If both projects have the same title, check that the result is still
   `rejected`. Verify that both projects remain empty.
4. Read the Tracks menu again in the second project and use its current ID to
   add the mono track. Check the `dispatched` result and verify the track in
   Audacity. Try the consumed ID again and check that it is rejected.
5. Read the File menu and choose the enabled command that opens a save or export
   dialog. Invoke it with the fresh observation ID. Check the immediate
   `after` snapshot when present, then call `audacity_status` and compare
   `desktop.dialogs` with the dialog or sheet on screen. A delayed dialog can
   appear on a later read. If AX returns `unknown`, observe and verify the UI
   before any retry. Record whether AX exposes the dialog on this build and
   cancel it manually.
6. Query the Edit menu again and invoke the enabled Undo item with its updated
   title and observation ID. Verify the second project is empty. Repeat the
   add-track command with the CLI and an incorrect `--expect-window` title.
   Check that it exits with status 1 and leaves the project empty.
