import copy
import json
import os
from pathlib import Path
import tempfile
import unittest
from unittest.mock import patch

import update_dependencies as updater
from audacity_source import tree_digest


class DependencyUpdatesTest(unittest.TestCase):
    def test_release_lookup_authenticates_only_github_release_queries(self):
        with patch.dict(os.environ, {"UPSTREAM_GITHUB_TOKEN": "unit-test-token"}), patch.object(
            updater, "urlopen"
        ) as open_url:
            open_url.return_value.__enter__.return_value.read.return_value = b"{}"
            updater.fetch(updater.AUDACITY_RELEASES + "/latest")
            request = open_url.call_args.args[0]
            self.assertEqual(request.unredirected_hdrs["Authorization"], "Bearer unit-test-token")
            self.assertNotIn("Authorization", request.headers)

            updater.fetch(updater.QT_ARCHIVE + "/")
            self.assertIsNone(open_url.call_args.args[0].get_header("Authorization"))
            updater.fetch("https://go.dev/dl/?mode=json")
            self.assertIsNone(open_url.call_args.args[0].get_header("Authorization"))

    def test_go_selects_newest_stable_version_without_downgrading(self):
        with patch.object(updater, "current_version", return_value="1.27.5"), patch.object(
            updater, "fetch", return_value=json.dumps([
                {"version": "go1.28rc1", "stable": False},
                {"version": "go1.26.9", "stable": True},
                {"version": "go1.27.10", "stable": True},
            ])
        ):
            self.assertEqual(updater.candidate_version("go"), "1.27.10")
        with patch.object(updater, "current_version", return_value="1.27.10"), patch.object(
            updater, "stable_go_versions", return_value=["1.27.5", "1.26.9"]
        ):
            self.assertIsNone(updater.candidate_version("go"))

    def test_qt_ignores_preview_only_series_and_sorts_versions_numerically(self):
        archive = updater.QT_ARCHIVE
        pages = {
            archive + "/": '<a href="6.9/">6.9</a><a href="6.10/">6.10</a><a href="6.11/">6.11</a>',
            archive + "/6.11/": '<a href="6.11.0-beta/">Preview</a>',
            archive + "/6.10/": '<a href="6.10.2/">2</a><a href="6.10.10/">10</a>',
        }
        with patch.object(updater, "fetch", side_effect=pages.__getitem__):
            self.assertEqual(updater.latest_qt_version("6.9.1"), "6.10.10")

    def test_qt_updates_both_checksums_and_provenance(self):
        pins = copy.deepcopy(updater.PINS)
        with patch.object(updater, "PINS", pins), patch.object(
            updater, "replace_in_files"
        ) as replace, patch.object(updater, "fetch", side_effect=[
            "a" * 64 + "  qtbase-everywhere-src-6.12.1.tar.xz\n",
            "b" * 64 + "  qtdeclarative-everywhere-src-6.12.1.tar.xz\n",
        ]):
            updater.update_qt("6.12.1")
        self.assertEqual(pins["qt"], {
            "version": "6.12.1", "source_sha256": {"qtbase": "a" * 64, "qtdeclarative": "b" * 64},
        })
        replace.assert_called_once()

    def test_qt_rejects_mismatched_checksum_before_writing(self):
        pins = copy.deepcopy(updater.PINS)
        before = copy.deepcopy(pins)
        with patch.object(updater, "PINS", pins), patch.object(
            updater, "replace_in_files"
        ) as replace, patch.object(updater, "fetch", side_effect=[
            "a" * 64 + "  qtbase-everywhere-src-6.12.1.tar.xz",
            "b" * 64 + "  wrong-file.tar.xz",
        ]):
            with self.assertRaises(ValueError):
                updater.update_qt("6.12.1")
        self.assertEqual(pins, before)
        replace.assert_not_called()

    def test_audacity_pins_include_recursive_tree_and_release_digest(self):
        release = {
            "tag_name": "Audacity-4.0.3", "draft": False, "prerelease": False,
            "assets": [{
                "name": "audacity-macOS-4.0.3-arm64.dmg",
                "browser_download_url": updater.audacity_desktop_url("4.0.3"),
                "digest": "sha256:" + "d" * 64,
            }],
        }
        with tempfile.TemporaryDirectory() as directory:
            source = Path(directory)
            (source / "file").write_text("source")
            git_output = [
                f' {"a" * 40} muse (v1)\n {"b" * 40} muse_deps\n'
                f' {"c" * 40} muse/nested (v2)\n',
                "file\0",
                "e" * 40 + "\n",
            ]
            with patch.object(updater, "git", side_effect=git_output):
                pins = updater.audacity_pins(source, release, "4.0.3")
            self.assertEqual(pins["tree_sha256"], tree_digest(source, [source / "file"]))
        self.assertEqual(pins["submodules"], {"muse": "a" * 40, "muse_deps": "b" * 40, "muse/nested": "c" * 40})
        self.assertEqual(pins["revision"], "e" * 40)
        self.assertEqual(pins["desktop_sha256"], "d" * 64)

    def test_audacity_prereleases_and_missing_asset_digests_are_rejected(self):
        with self.assertRaises(ValueError):
            updater.stable_audacity_version({"tag_name": "Audacity-4.0.3", "draft": False, "prerelease": True})
        release = {"assets": [{
            "name": "audacity-macOS-4.0.3-arm64.dmg",
            "browser_download_url": updater.audacity_desktop_url("4.0.3"),
            "digest": None,
        }]}
        with self.assertRaises(ValueError):
            updater.audacity_pins(Path("."), release, "4.0.3")


if __name__ == "__main__":
    unittest.main()
