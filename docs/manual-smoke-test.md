# Manual macOS smoke test

Run this in a logged-in macOS desktop session with the stock Audacity 4 app.
The CI runner exercises the native imports, the MCP transport, and a simulated
menu tree. A desktop run exercises the actual app and Accessibility grant.

1. Open Audacity 4. Run `uv run --locked audacity-desktop-mcp status` and
   check the version, process ID, and Accessibility state. If access is
   missing, follow the setup instructions in the README.
2. Create a disposable project with an audio clip. Place the cursor inside the
   track and run `uv run --locked audacity-desktop-mcp menu`. Confirm that
   the desired menu is listed.
3. List the editing menu and its clip submenu using their exact localized
   titles. Have the CLI dispatch the enabled split command, with the focused
   title from `status` supplied through `--expect-window`. Check that the clip
   splits in Audacity. Undo the split in the disposable project.
4. Repeat with an incorrect expected title. Check that the command fails with
   a focused-window diagnostic and the clip is unchanged.
5. Connect the default MCP server. Confirm that it lists status and menu tools.
   Start a separate server with `--enable-writes`, request the same split in
   the disposable project, and verify the result in Audacity.
