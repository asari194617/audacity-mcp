# Manual macOS smoke test

## Headless

1. Build the universal binary and verify its slices with
   `xcrun lipo -archs dist/audacity-desktop-mcp`.
2. Run `effects` and use the README manifest with a disposable WAV. Compare
   output file lengths and listen to the filtered outputs.
3. Run the same manifest again. Check that existing output files remain intact
   and that the second command reports a failure in each job.
4. Start the configured MCP server with `--enable-file-output` and use
   `audacity_process_batch` with two fresh output paths. Compare its results to
   the CLI results. Check that the server omits `audacity_invoke_menu`.

## Desktop

1. Open Audacity 4 and create a disposable empty project. Run `status` and grant
   macOS Accessibility access as needed. The focused title can change after editing.
2. Run `menu Tracks` and dispatch the enabled mono track creation command using
   its exact title and the current window title.
3. Query the Edit menu again and dispatch the now enabled Undo item by its
   updated title. Check that the project is empty.
4. Repeat the track creation with an incorrect expected window title. Check
   that it reports the mismatch and the project stays empty.
5. Start the configured MCP server with `--enable-desktop-writes` and repeat
   the menu inspection and dispatch using MCP. Check that the server omits
   `audacity_process_batch` and `audacity_process_projects`.
