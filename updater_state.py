"""
updater_state.py - Quản lý trạng thái chung giữa Profile Updater và Helper Bot.
"""

import os
import asyncio
import tempfile
from pathlib import Path
from dotenv import load_dotenv, dotenv_values

ENV_FILE = os.path.join(os.path.dirname(os.path.abspath(__file__)), ".env")
DEFAULT_NAME_FORMAT = "{base_name} | HH:mm - DD/MM | {gmt} | {random}"

class UpdaterState:
    def __init__(self):
        self.is_running = False
        self.is_paused = False
        self.is_resetting = False
        self._env_keys = set()
        self.account_name = ""
        self.account_id = ""
        self.last_update_time = "Chưa cập nhật"
        self.update_count = 0
        self.current_name = ""
        self.current_bio = ""
        self.current_weather = ""
        self.weather_data = {}
        self.weather_short = ""
        self.weather_temp = ""
        self.weather_desc = ""
        self.weather_humidity = ""
        self.weather_wind = ""
        self.weather_feels_like = ""
        self.current_music = ""
        self.is_now_playing = False
        self.music_track = ""
        self.music_artist = ""
        self.music_scrobbles = ""
        self.last_error = ""
        self._force_update_event = None
        self.config = {}
        self.reload_config()

    def reload_config(self):
        """Tải lại biến môi trường từ .env"""
        self._env_keys.update(dotenv_values(ENV_FILE))
        load_dotenv(ENV_FILE, override=True)

        def value(key, default=""):
            return os.getenv(key, "").strip() or default

        bio_val = value("BIO_FORMAT", "{weather} ⏰ HH:mm").replace("\\n", "\n")
        name_val = value("NAME_FORMAT", DEFAULT_NAME_FORMAT).replace("\\n", "\n")
        self.config = {
            "API_ID": value("API_ID"),
            "API_HASH": value("API_HASH"),
            "SESSION_STRING": value("SESSION_STRING"),
            "SESSION_NAME": value("SESSION_NAME", "bot"),
            "BOT_TOKEN": value("BOT_TOKEN"),
            "ADMIN_ID": value("ADMIN_ID"),
            "LOG_CHAT_ID": value("LOG_CHAT_ID"),
            "LOG_TYPES": value("LOG_TYPES", "afk,error,update"),
            "LOG_AFK_FIELDS": value("LOG_AFK_FIELDS", "chat,sender,reason,duration,status"),
            "WEATHER_API": value("WEATHER_API"),
            "CITY": value("CITY", "Bac Ninh"),
            "LASTFM_API_KEY": value("LASTFM_API_KEY"),
            "LASTFM_USERNAME": value("LASTFM_USERNAME"),
            "BASE_NAME": value("BASE_NAME", "tên"),
            "TIMEZONE": value("TIMEZONE", "Asia/Ho_Chi_Minh"),
            "NAME_FORMAT": name_val.strip(),
            "BIO_FORMAT": bio_val.strip(),
            "LANGUAGE": value("LANGUAGE", "vi").lower()
        }

    def update_config(self, updates: dict):
        """Cập nhật cấu hình vào file .env và nạp lại, bảo toàn dấu # và ký tự đặc biệt"""
        if self.is_resetting:
            raise RuntimeError("Configuration reset is in progress")
        lines = []
        if os.path.exists(ENV_FILE):
            with open(ENV_FILE, "r", encoding="utf-8") as f:
                lines = f.readlines()

        def format_env_val(v) -> str:
            if v is None:
                return '""'
            s = str(v).replace("\r", "")
            s = s.replace("\\", "\\\\").replace('"', '\\"').replace("\n", "\\n")
            return f'"{s}"'

        def split_comment(rest):
            """Tách chú thích cuối dòng kiểu python-dotenv: '#' ngoài nháy, đứng sau khoảng trắng."""
            quote = ""
            escaped = False
            for index, char in enumerate(rest):
                if escaped:
                    escaped = False
                elif char == "\\" and quote:
                    escaped = True
                elif quote:
                    if char == quote:
                        quote = ""
                elif char in "\"'":
                    quote = char
                elif char == "#" and (index == 0 or rest[index - 1].isspace()):
                    return rest[:index], rest[index:]
            return rest, ""

        handled = set()
        new_lines = []
        for line in lines:
            stripped = line.strip()
            if stripped and not stripped.startswith("#") and "=" in stripped:
                k, rest = stripped.split("=", 1)
                k = k.strip()
                if k in updates:
                    _, comment = split_comment(rest)
                    tail = f" {comment.rstrip()}" if comment else ""
                    new_lines.append(f"{k}={format_env_val(updates[k])}{tail}\n")
                    handled.add(k)
                    continue
            new_lines.append(line)

        for k, v in updates.items():
            if k not in handled:
                # .env thiếu newline cuối dòng sẽ bị nối liền key mới.
                if new_lines and not new_lines[-1].endswith("\n"):
                    new_lines[-1] += "\n"
                new_lines.append(f"{k}={format_env_val(v)}\n")

        # Ghi qua file tạm rồi thay thế: mất điện/đầy đĩa giữa chừng không làm
        # .env bị cắt cụt (mất BOT_TOKEN/API_ID). resolve() để .env symlink vẫn
        # trỏ đúng file thật thay vì bị thay bằng file thường.
        target = Path(ENV_FILE).resolve()
        temporary = None
        try:
            with tempfile.NamedTemporaryFile(mode="w", encoding="utf-8", dir=target.parent,
                                             prefix=".env-", delete=False) as handle:
                temporary = Path(handle.name)
                if os.name == "posix":
                    os.fchmod(handle.fileno(), 0o600)
                handle.writelines(new_lines)
                handle.flush()
                os.fsync(handle.fileno())
            os.replace(temporary, target)
        finally:
            if temporary is not None:
                temporary.unlink(missing_ok=True)

        self.reload_config()

    def reset_config(self):
        """Thay .env nguyên tử, giữ đúng BOT_TOKEN + ADMIN_ID, bỏ cả env đã cache."""
        keep = {key: self.config.get(key, "").strip() for key in ("BOT_TOKEN", "ADMIN_ID")}
        if not keep["BOT_TOKEN"] or not keep["ADMIN_ID"].isdigit() or int(keep["ADMIN_ID"]) <= 0:
            raise ValueError("BOT_TOKEN and ADMIN_ID are required for a safe reset")
        remove = (set(self.config) | self._env_keys | set(dotenv_values(ENV_FILE))) - set(keep)
        # .env có thể là symlink: thay file thật để không để lại bản còn secret.
        target = Path(ENV_FILE).resolve()
        temp_path = None
        try:
            with tempfile.NamedTemporaryFile(mode="w", encoding="utf-8", dir=target.parent,
                                             prefix=".env.reset-", delete=False) as handle:
                temp_path = Path(handle.name)
                for key, value in keep.items():
                    escaped = value.replace("\\", "\\\\").replace('"', '\\"').replace("\n", "\\n").replace("\r", "")
                    handle.write(f'{key}="{escaped}"\n')
                handle.flush()
                os.fsync(handle.fileno())
            os.replace(temp_path, target)
        finally:
            if temp_path is not None:
                temp_path.unlink(missing_ok=True)
        for key in remove:
            os.environ.pop(key, None)
        os.environ.update(keep)
        self._env_keys = set(keep)
        self.reload_config()

    @property
    def force_update_event(self) -> asyncio.Event:
        """Event gắn đúng Event Loop đang chạy mà không nuốt tín hiệu đang chờ.

        Event chưa wait() có _loop = None. Bản cũ đổi Event cả khi _loop là None,
        nên trigger_update() vừa set bị bỏ (lệnh cập nhật ngay bị mất). Chỉ đổi
        khi Event đã gắn với loop khác, và giữ nguyên trạng thái set().
        """
        event = self._force_update_event
        if event is None:
            self._force_update_event = asyncio.Event()
            return self._force_update_event

        try:
            current_loop = asyncio.get_running_loop()
        except RuntimeError:
            return event
        bound = getattr(event, "_loop", None)  # ponytail: asyncio.Event không có get_loop(); đổi sang API công khai khi có
        if bound is not None and bound is not current_loop:
            was_set = event.is_set()
            event = self._force_update_event = asyncio.Event()
            if was_set:
                event.set()
        return event

    def trigger_update(self):
        """Kích hoạt cập nhật profile ngay lập tức"""
        try:
            self.force_update_event.set()
        except Exception as e:
            print(f"[⚠️] Không thể trigger update: {e}")

state = UpdaterState()
