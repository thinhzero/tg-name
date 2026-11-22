import tempfile
import unittest
from pathlib import Path
from unittest.mock import patch

import autostart


class AutostartTests(unittest.TestCase):
    def setUp(self):
        self.temp = tempfile.TemporaryDirectory(prefix="tg-name-autostart-test-")
        self.addCleanup(self.temp.cleanup)
        self.home = Path(self.temp.name)
        self.project = self.home / "repo"
        self.project.mkdir()
        (self.project / "name.py").write_text("")

    def patch_common(self, which="/usr/bin/systemctl", termux=False, run=None):
        for patcher in (
            patch.object(autostart.Path, "home", return_value=self.home),
            patch.object(autostart, "PROJECT_DIR", self.project),
            patch.object(autostart.shutil, "which", side_effect=lambda name: which if name == "systemctl" else None),
            patch.object(autostart, "is_termux", return_value=termux),
        ):
            patcher.start()
            self.addCleanup(patcher.stop)
        if run is not None:
            patcher = patch.object(autostart, "_run", side_effect=run)
            patcher.start()
            self.addCleanup(patcher.stop)

    def test_status_is_empty_before_enabling(self):
        self.patch_common(run=lambda args: (True, ""))
        self.assertEqual(autostart.status(), "")

    def test_enable_writes_systemd_unit_that_restarts_on_crash(self):
        calls = []

        def fake_run(args):
            calls.append(args)
            return True, ""

        self.patch_common(run=fake_run)
        ok, backend, _ = autostart.enable()
        self.assertTrue(ok)
        self.assertEqual(backend, "systemd")
        text = (self.home / ".config/systemd/user/tg-name.service").read_text()
        self.assertIn("Restart=always", text)
        self.assertIn(f"WorkingDirectory={self.project}", text)
        self.assertIn("WantedBy=default.target", text)
        self.assertIn(["systemctl", "--user", "enable", "--now", "tg-name.service"], calls)
        # Linger: chạy cả khi chưa đăng nhập.
        self.assertTrue(any(call[:2] == ["loginctl", "enable-linger"] for call in calls))

    def test_enable_then_disable_removes_the_unit(self):
        self.patch_common(run=lambda args: (True, ""))
        autostart.enable()
        unit = self.home / ".config/systemd/user/tg-name.service"
        self.assertTrue(unit.is_file())
        ok, errors = autostart.disable()
        self.assertTrue(ok, errors)
        self.assertFalse(unit.exists())

    def test_termux_uses_boot_script(self):
        self.patch_common(termux=True, run=lambda args: (True, ""))
        ok, backend, _ = autostart.enable()
        self.assertTrue(ok)
        self.assertEqual(backend, "termux")
        script = self.home / ".termux/boot/start-tg-name.sh"
        self.assertTrue(script.is_file())
        self.assertIn("name.py", script.read_text())
        self.assertTrue(script.stat().st_mode & 0o100)

    def test_cron_entry_is_added_once(self):
        written = {}

        class Result:
            returncode = 0

        def fake_subprocess_run(args, input=None, **kwargs):
            written["input"] = input
            return Result()

        # Không có systemd: rơi xuống crontab.
        self.patch_common(
            which=None,
            run=lambda args: (False, "") if args == ["crontab", "-l"] else (True, ""),
        )
        with patch.object(autostart.shutil, "which", side_effect=lambda n: "/usr/bin/crontab" if n == "crontab" else None):
            with patch.object(autostart.subprocess, "run", side_effect=fake_subprocess_run):
                ok, backend, _ = autostart.enable()
                self.assertTrue(ok)
                self.assertEqual(backend, "cron")
                self.assertEqual(written["input"].count(autostart.CRON_MARK), 1)
                autostart.enable()
                self.assertEqual(written["input"].count(autostart.CRON_MARK), 1)

    def test_toggle_reports_off_when_autostart_was_on(self):
        self.patch_common(run=lambda args: (True, ""))
        autostart.enable()
        enabled, _, _ = autostart.toggle()
        self.assertFalse(enabled)
        self.assertEqual(autostart.status(), "")

    def test_unsupported_machine_fails_without_raising(self):
        self.patch_common(which=None, termux=False, run=lambda args: (False, ""))
        ok, backend, message = autostart.enable()
        self.assertFalse(ok)
        self.assertEqual(backend, "")
        self.assertIn("systemd", message)


if __name__ == "__main__":
    unittest.main()
