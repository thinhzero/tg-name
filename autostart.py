"""Bật/tắt chạy bot cùng hệ điều hành: systemd user unit, Termux:Boot, hoặc crontab @reboot.

Chỉ ghi vào thư mục của chính người dùng, không cần sudo. Bot đã tự nối lại khi rớt
mạng; phần này lo trường hợp máy/khởi động lại hoặc tiến trình bị văng hẳn.
"""

import os
import shlex
import shutil
import subprocess
import sys
from pathlib import Path

PROJECT_DIR = Path(__file__).resolve().parent
UNIT_NAME = "tg-name.service"
CRON_MARK = "# tg-name-autostart"


def _run(args):
    """Chạy lệnh hệ thống, trả (ok, output). Không ném để handler bot không chết."""
    try:
        result = subprocess.run(args, capture_output=True, text=True, timeout=20)
        return result.returncode == 0, (result.stdout or result.stderr or "").strip()
    except (OSError, subprocess.SubprocessError) as exc:
        return False, str(exc)


def command():
    """Lệnh khởi động bot: ưu tiên Python trong .venv, giống lúc chạy tay."""
    python = PROJECT_DIR / ".venv" / ("Scripts/python.exe" if os.name == "nt" else "bin/python")
    exe = python if python.is_file() else Path(sys.executable)
    return [str(exe), str(PROJECT_DIR / "name.py")]


def is_termux():
    return "com.termux" in os.environ.get("PREFIX", "") or Path("/data/data/com.termux").is_dir()


def unit_path():
    return Path.home() / ".config" / "systemd" / "user" / UNIT_NAME


def wants_path():
    return Path.home() / ".config" / "systemd" / "user" / "default.target.wants" / UNIT_NAME


def termux_script():
    return Path.home() / ".termux" / "boot" / "start-tg-name.sh"


def unit_text():
    exec_start = " ".join(shlex.quote(part) for part in command())
    return (
        "[Unit]\n"
        "Description=Telegram Profile Updater\n"
        "After=network-online.target\n"
        "\n"
        "[Service]\n"
        "Type=simple\n"
        f"WorkingDirectory={PROJECT_DIR}\n"
        f"ExecStart={exec_start}\n"
        "Restart=always\n"
        "RestartSec=10\n"
        "\n"
        "[Install]\n"
        "WantedBy=default.target\n"
    )


def termux_text():
    exec_start = " ".join(shlex.quote(part) for part in command())
    return f"#!/data/data/com.termux/files/usr/bin/sh\ncd {shlex.quote(str(PROJECT_DIR))} || exit 1\nexec {exec_start}\n"


def _systemd_enabled():
    # Kiểm tra symlink enable thay vì gọi systemctl: menu vẽ lại mỗi lần bấm nút.
    return wants_path().is_symlink() or wants_path().exists()


def _cron_has_entry():
    ok, out = _run(["crontab", "-l"])
    return ok and CRON_MARK in out


def status():
    """Trả backend đang bật: "systemd", "termux", "cron", hoặc "" nếu chưa bật."""
    if unit_path().is_file() and _systemd_enabled():
        return "systemd"
    if termux_script().is_file():
        return "termux"
    if _cron_has_entry():
        return "cron"
    return ""


def backend():
    """Backend sẽ dùng khi bật: systemd > Termux:Boot > cron."""
    if not is_termux() and shutil.which("systemctl"):
        return "systemd"
    if is_termux():
        return "termux"
    if shutil.which("crontab"):
        return "cron"
    return ""


def enable():
    """Bật tự chạy cùng OS. Trả (ok, backend, message)."""
    choice = backend()
    if choice == "systemd":
        path = unit_path()
        try:
            path.parent.mkdir(parents=True, exist_ok=True)
            path.write_text(unit_text())
        except OSError as exc:
            return False, choice, f"Không ghi được {path}: {exc}"
        _run(["systemctl", "--user", "daemon-reload"])
        ok, out = _run(["systemctl", "--user", "enable", "--now", UNIT_NAME])
        if ok:
            # systemctl enable tạo symlink này; tự tạo nếu nó không làm (status đọc đây).
            try:
                wants_path().parent.mkdir(parents=True, exist_ok=True)
                if not wants_path().exists():
                    wants_path().symlink_to(path)
            except OSError:
                pass
        # enable-linger: khởi động cùng máy, không cần đăng nhập.
        _run(["loginctl", "enable-linger", os.environ.get("USER", "")])
        return ok, choice, out
    if choice == "termux":
        path = termux_script()
        try:
            path.parent.mkdir(parents=True, exist_ok=True)
            path.write_text(termux_text())
            path.chmod(0o700)
        except OSError as exc:
            return False, choice, f"Không ghi được {path}: {exc}"
        return True, choice, "Cần cài app Termux:Boot để script trong ~/.termux/boot chạy."
    if choice == "cron":
        ok, current = _run(["crontab", "-l"])
        lines = [line for line in current.splitlines() if line.strip() and CRON_MARK not in line] if ok else []
        exec_start = " ".join(shlex.quote(part) for part in command())
        lines.append(f"@reboot cd {shlex.quote(str(PROJECT_DIR))} && {exec_start} >/dev/null 2>&1 {CRON_MARK}")
        try:
            result = subprocess.run(["crontab", "-"], input="\n".join(lines) + "\n", text=True, timeout=20)
        except (OSError, subprocess.SubprocessError) as exc:
            return False, choice, str(exc)
        return result.returncode == 0, choice, ""
    return False, "", "Không tìm thấy systemd, Termux:Boot hay crontab."


def disable():
    """Tắt tự chạy cùng OS, dọn cả các backend từng bật trước đó."""
    errors = []
    if unit_path().is_file():
        _run(["systemctl", "--user", "disable", "--now", UNIT_NAME])
        for path in (wants_path(), unit_path()):
            try:
                path.unlink()
            except FileNotFoundError:
                pass
            except OSError as exc:
                errors.append(str(exc))
        _run(["systemctl", "--user", "daemon-reload"])
    if termux_script().is_file():
        try:
            termux_script().unlink()
        except OSError as exc:
            errors.append(str(exc))
    if shutil.which("crontab"):
        ok, current = _run(["crontab", "-l"])
        if ok and CRON_MARK in current:
            kept = [line for line in current.splitlines() if CRON_MARK not in line]
            try:
                subprocess.run(["crontab", "-"], input="\n".join(kept) + ("\n" if kept else ""), text=True, timeout=20)
            except (OSError, subprocess.SubprocessError) as exc:
                errors.append(str(exc))
    return not errors, "; ".join(errors)


def toggle():
    """Đảo trạng thái, trả (đang bật, backend, message)."""
    if status():
        ok, message = disable()
        return False, "", message if not ok else ""
    ok, choice, message = enable()
    return (ok and bool(status())), choice, message
