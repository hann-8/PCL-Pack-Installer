import io
import os
import tempfile
import unittest
from contextlib import redirect_stdout
from pathlib import Path
from unittest.mock import patch

import pcl_paths


class GameLocationTests(unittest.TestCase):
    def setUp(self):
        self.base = Path(self.enterContext(tempfile.TemporaryDirectory())).resolve()
        self.enterContext(patch.dict(os.environ, {"APPDATA": str(self.base / "roaming")}))
        self.enterContext(patch.object(pcl_paths, "registered_game_folders", return_value=[]))

    def launcher(self, folder, filename="Plain Craft Launcher 2.exe"):
        path = self.base / folder / filename
        path.parent.mkdir(parents=True, exist_ok=True)
        path.touch()
        return path

    def test_scans_nested_and_renamed_pcl_installations(self):
        normal = self.launcher("games/first")
        renamed = self.launcher("games/library/second", "启动游戏.exe")
        self.launcher("printer", "PCL.exe")
        config = renamed.parent / "PCL" / "Setup.ini"
        config.parent.mkdir()
        config.touch()
        with patch.object(pcl_paths, "is_pcl_launcher", side_effect={normal, renamed}.__contains__):
            self.assertCountEqual(pcl_paths.scan_drive(self.base), [normal, renamed])

    def test_recognizes_relative_and_external_configured_game_directories(self):
        first = self.launcher("first")
        second = self.launcher("second")
        relative = first.parent / "我的整合包"
        custom = self.base / "shared" / "Minecraft"
        relative.mkdir()
        custom.mkdir(parents=True)
        for launcher, selection in ((first, "$我的整合包\\"), (second, str(custom))):
            config = launcher.parent / "PCL" / "Setup.ini"
            config.parent.mkdir()
            config.write_text(f"LaunchFolderSelect:{selection}\n", encoding="utf-8-sig")
        locations = pcl_paths.game_locations([first, second], [])
        self.assertCountEqual(
            locations, [pcl_paths.Location(relative, first), pcl_paths.Location(custom, second)]
        )

    def test_uses_shared_directory_once(self):
        first = self.launcher("first")
        second = self.launcher("second")
        shared = self.base / "shared"
        shared.mkdir()
        self.assertEqual(
            pcl_paths.game_locations([first, second], [shared]), [pcl_paths.Location(shared, first)]
        )

    def test_single_fresh_installation_chooses_default_without_writing(self):
        launcher = self.launcher("first")
        with (patch.object(pcl_paths, "local_launchers", return_value=[launcher]),
              patch("builtins.input") as answer, redirect_stdout(io.StringIO())):
            choice = pcl_paths.choose_location(None)
        self.assertEqual(choice.game_dir, launcher.parent / ".minecraft")
        self.assertFalse(choice.game_dir.exists())
        answer.assert_not_called()

    def test_multiple_installations_select_exact_requested_path(self):
        first = self.launcher("first")
        second = self.launcher("second")
        with (patch.object(pcl_paths, "local_launchers", return_value=[second, first]),
              patch.object(pcl_paths.sys.stdin, "isatty", return_value=True),
              patch("builtins.input", side_effect=["invalid", "2"]),
              redirect_stdout(io.StringIO()) as output):
            choice = pcl_paths.choose_location(None)
        self.assertEqual(choice, pcl_paths.Location(second.parent / ".minecraft", second))
        self.assertIn(str(first.parent / ".minecraft"), output.getvalue())
        self.assertIn(str(second.parent / ".minecraft"), output.getvalue())

    def test_ends_cleanly_when_multiple_installations_cannot_be_selected(self):
        first = self.launcher("first")
        second = self.launcher("second")
        with (patch.object(pcl_paths, "local_launchers", return_value=[first, second]),
              patch.object(pcl_paths.sys.stdin, "isatty", return_value=True),
              patch("builtins.input", side_effect=EOFError),
              redirect_stdout(io.StringIO())):
            with self.assertRaisesRegex(ValueError, "--root"):
                pcl_paths.choose_location(None)

    def test_explicit_directory_skips_discovery(self):
        custom = self.base / "custom"
        with patch.object(pcl_paths, "local_launchers") as discover:
            self.assertEqual(pcl_paths.choose_location(str(custom)), pcl_paths.Location(custom))
        discover.assert_not_called()


if __name__ == "__main__":
    unittest.main()
