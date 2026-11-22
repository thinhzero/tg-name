"""
helper_bot.py - Trợ lý Telegram (Helper Bot) toàn năng điều khiển và cài đặt hệ thống.

Chức năng:
1. Giao diện bảng điều khiển trực quan với nút bấm Inline trên Telegram.
2. Hỗ trợ CÀI ĐẶT & SETUP toàn bộ qua Telegram:
   - Đăng nhập Telegram Userbot trực tiếp trong khung chat (Nhập SĐT -> Nhập OTP -> Nhập 2FA nếu có).
   - Cài đặt API_ID, API_HASH.
   - Cài đặt và kiểm tra OpenWeatherMap API Key.
   - Đổi Thành phố, Tên cố định (BASE_NAME), Múi giờ (TIMEZONE).
   - Tùy biến định dạng hiển thị NAME_FORMAT & BIO_FORMAT.
3. Điều khiển vòng đời Profile Updater:
   - Bắt đầu chạy (Start), Dừng (Stop), Tạm dừng (Pause), Tiếp tục (Resume).
   - Cập nhật tức thì (Force Update) không cần chờ.
   - Xem trước hiển thị (Preview).
4. Lệnh Userbot (.status, .update, .name, .city, .pause, .resume, .help).
"""

import re
import json
import asyncio
import urllib.request
import urllib.parse
from html import escape as _html_escape
from functools import wraps
from telethon import TelegramClient, events, Button
from telethon.sessions import StringSession
from telethon.errors import (
    SessionPasswordNeededError,
    PhoneCodeInvalidError,
    PhoneCodeExpiredError,
    MessageNotModifiedError
)

from updater_state import state, DEFAULT_NAME_FORMAT
from profile_engine import clip_units, engine, generate_preview, text_units as units
from i18n import get_text
from bot_updater import bot_updater, run_with_restart, run_update_check, run_update_action, update_requests, notify_update_completed
from random_names import random_names
from bot_setup import run_api_setup
from reset_control import reset_requests, reset_notice, reset_buttons, apply_config_reset, cleanup_reset_sessions
import autostart
from shell_commands import shell_runner, run_shell_message, config_secrets, redact
from helper_panel import HelperPanels
from presence import presence, ping_message, parse_afk_args
from bot_commands import register_helper_commands
from network_tools import lookup_message
from file_transfer import file_transfers, link_argument
from chat_logging import chat_log
from speed_test import speed_tests


def escape(value, quote=False):
    """html.escape() chỉ nhận str; state/API có thể trả int, None hoặc list.

    Bản gốc ném AttributeError và làm chết cả tin nhắn, nên ép về str trước.
    """
    return _html_escape("" if value is None else str(value), quote=quote)


# Lưu trạng thái đàm thoại của user: user_id -> {"action": ..., "data": ...}
user_sessions = {}

# Tiền tố lệnh được phép gõ kèm khi đang chờ nhập cho từng bước.
DIALOG_PREFIXES = {
    "input_name": ("/setname ", "/basename ", "/name ", ".name "),
    "input_fmt_name": ("/setnameformat ", "/nameformat ", ".nameformat "),
    "input_fmt_bio": ("/setbioformat ", "/bioformat ", "/setbio ", "/bio ", ".bioformat ", ".bio "),
    "input_city": ("/setcity ", "/city ", ".city "),
    "input_lastfm_user": ("/lastfm ", "/setlastfm ", ".lastfm "),
}


def begin_user_dialog(event, action):
    """Gắn bước nhập với tin đã hỏi, không với kết quả lệnh mới nhất trong chat."""
    session = {"action": action}
    panel = getattr(event, "panel", None)
    if panel is not None:
        session["_panel"] = panel
    user_sessions[event.sender_id] = session
    return session


def get_home_keyboard():
    return [[Button.inline("🏠 Home", data="main_menu")]]


async def cancel_user_dialog(user_id):
    update_requests.cancel(user_id)
    sess = user_sessions.pop(user_id, None)
    if sess and "temp_client" in sess:
        try:
            await sess["temp_client"].disconnect()
        except Exception:
            pass


def get_setup_keyboard(lang=None):
    lang = lang or state.config.get("LANGUAGE", "vi")
    en = lang == "en"
    return [
        [Button.inline("1️⃣ API_ID / API_HASH", data="setup_api_creds")],
        [Button.inline("2️⃣ Telegram login" if en else "2️⃣ Đăng nhập Telegram", data="setup_login")],
        [Button.inline("3️⃣ Display name" if en else "3️⃣ Tên hiển thị", data="setup_name"), Button.inline("🕒 Timezone" if en else "🕒 Múi giờ", data="setup_timezone")],
        [Button.inline("🎨 Name / Bio format" if en else "🎨 Mẫu tên / Bio", data="setup_format")],
        [Button.inline("🌤 City" if en else "🌤 Thành phố", data="setup_city"), Button.inline("🌐 Language" if en else "🌐 Ngôn ngữ", data="menu_language")],
        [Button.inline("▶️ Start / Stop" if en else "▶️ Chạy / Dừng", data="toggle_engine"), Button.inline("⚙️ Other settings" if en else "⚙️ Cài đặt khác", data="menu_settings")],
        [Button.inline("🏠 Home", data="main_menu")],
    ]


def get_reset_keyboard(token, lang="vi"):
    return [[Button.inline(item["text"], data=item["callback_data"]) for item in row] for row in reset_buttons(token, lang)]


async def offer_reset(event):
    if not is_admin(event.sender_id) or not event.is_private:
        return
    await cancel_user_dialog(event.sender_id)
    lang = state.config.get("LANGUAGE", "vi")
    token = reset_requests.create(event.sender_id)
    await event.respond(reset_notice(lang), parse_mode="html", buttons=get_reset_keyboard(token, lang))


async def confirm_reset(event, token):
    if not is_admin(event.sender_id) or not event.is_private:
        return
    lang = state.config.get("LANGUAGE", "vi")
    if state.is_resetting or not reset_requests.consume(event.sender_id, token):
        await event.answer("Reset expired; send /reset again." if lang == "en" else "Xác nhận đã hết hạn/đã dùng. Gửi /reset để mở lại.", alert=True)
        return
    if bot_updater.is_busy:
        await event.answer("An update is in progress. Try /reset later." if lang == "en" else "Đang cập nhật bot. Thử /reset sau khi hoàn tất.", alert=True)
        return
    state.is_resetting = True
    try:
        try:
            await event.answer("Resetting..." if lang == "en" else "Đang đặt lại cấu hình...")
        except Exception:
            pass
        for user_id in list(user_sessions):
            await cancel_user_dialog(user_id)
        await engine.stop()
        apply_config_reset()
    except Exception as exc:
        state.is_resetting = False
        await event.respond(f"❌ Reset chưa hoàn tất ({type(exc).__name__}). Kiểm tra quyền .env rồi thử lại.", parse_mode="html")
        return
    try:
        await event.edit(
            "✅ Kept BOT_TOKEN + ADMIN_ID only. Restarting into setup..." if lang == "en" else
            "✅ .env chỉ còn BOT_TOKEN + ADMIN_ID. Bot đang khởi động lại vào màn hình cài đặt...",
            buttons=None,
        )
    finally:
        bot_updater.request_restart()


def random_settings_panel(page=0, lang="vi"):
    entries = random_names.entries()
    pages = max(1, (len(entries) + 5) // 6)
    page = min(max(0, page), pages - 1)
    visible = entries[page * 6:(page + 1) * 6]
    text = f"🎲 <b>Random — {len(entries)} {'entries' if lang == 'en' else 'mục'}</b> ({page + 1}/{pages})\n"
    rows = []
    for entry in visible:
        display = entry.text[:80] + ("…" if len(entry.text) > 80 else "")
        text += f"\n<code>{entry.uid}</code> — {escape(display)}"
        rows.append([Button.inline(f"🗑 {entry.text[:24]}", data=f"random_remove:{entry.uid}")])
    if not entries:
        text += "\n" + get_text("random_empty", lang)
    rows.append([Button.inline("➕ Add random" if lang == "en" else "➕ Thêm random", data="setup_random_add")])
    navigation = []
    if page:
        navigation.append(Button.inline("⬅️", data=f"menu_random:{page - 1}"))
    if page + 1 < pages:
        navigation.append(Button.inline("➡️", data=f"menu_random:{page + 1}"))
    if navigation:
        rows.append(navigation)
    rows.append([Button.inline(get_text("btn_back", lang), data="menu_settings")])
    return text, rows


def format_setup_guide(lang=None):
    lang = lang or state.config.get("LANGUAGE", "vi")
    api_ok = bool(state.config.get("API_ID") and state.config.get("API_HASH"))
    login_ok = bool(state.config.get("SESSION_STRING") or engine.is_running)
    name = escape(state.config.get("BASE_NAME", ""))
    timezone = escape(state.config.get("TIMEZONE", ""))
    if lang == "en":
        return (
            "🛠 <b>SET UP YOUR USERBOT</b>\n\n"
            f"{'✅' if api_ok else '⬜'} 1. Your Telegram API credentials\n"
            f"{'✅' if login_ok else '⬜'} 2. Telegram account login\n"
            f"• Display name: <code>{name}</code>\n• Timezone: <code>{timezone}</code>\n\n"
            "Choose <b>Telegram login</b>, then send your phone number, login code and 2FA password if required. "
            "The session is saved automatically; ADMIN_ID stays the value from .env.\n"
            "Next choose your name, timezone and format with the buttons.\n\n"
            "API_ID, API hash, login code and password messages are deleted on a best-effort basis. "
            "Only log in to this bot on a machine you control. Use /cancel to cancel, /setup to reopen this guide."
        )
    return (
        "🛠 <b>CÀI ĐẶT USERBOT CỦA BẠN</b>\n\n"
        f"{'✅' if api_ok else '⬜'} 1. API Telegram riêng\n"
        f"{'✅' if login_ok else '⬜'} 2. Đăng nhập tài khoản Telegram\n"
        f"• Tên cố định: <code>{name}</code>\n• Múi giờ: <code>{timezone}</code>\n\n"
        "Bấm <b>Đăng nhập Telegram</b>, nhập số điện thoại, mã xác nhận và mật khẩu 2FA nếu có. "
        "Bot tự lưu session; ADMIN_ID vẫn giữ đúng giá trị trong .env.\n"
        "Sau đó chọn tên, múi giờ và mẫu hiển thị bằng các nút bên dưới.\n\n"
        "Bot cố xóa tin nhắn API_ID, API hash, mã đăng nhập và mật khẩu sau khi xử lý. "
        "Chỉ đăng nhập vào bot chạy trên máy bạn kiểm soát. /cancel để hủy, /setup để mở lại hướng dẫn."
    )


def is_admin(user_id: int) -> bool:
    """Kiểm tra quyền truy cập của Admin"""
    admin_id = state.config.get("ADMIN_ID", "").strip()
    return bool(admin_id) and str(user_id) == admin_id


def secret_status(value, lang="vi"):
    """Chỉ báo đã cài/chưa cài, không gửi lại key vào lịch sử chat."""
    if lang == "en":
        return "Configured (hidden)" if value else "Not configured"
    return "Đã cấu hình (ẩn)" if value else "Chưa cấu hình"

def safe_sync_error(exc, *extra_secrets):
    """Lỗi urllib chứa cả URL kèm appid/api_key; che trước khi gửi vào chat."""
    return redact(str(exc), [*config_secrets(state.config), *extra_secrets])

def test_weather_api_sync(api_key: str, city: str):
    """Kiểm tra API Key OpenWeatherMap đồng bộ"""
    if not api_key:
        return True, "Không dùng OpenWeatherMap API (chỉ hiện tên thành phố)."
    try:
        city_encoded = urllib.parse.quote(city)
        url = f"https://api.openweathermap.org/data/2.5/weather?q={city_encoded}&appid={api_key}&units=metric&lang=vi"
        req = urllib.request.Request(url, headers={"User-Agent": "Mozilla/5.0"})
        with urllib.request.urlopen(req, timeout=6) as resp:
            if resp.status == 200:
                data = json.loads(resp.read().decode("utf-8"))
                temp = data["main"]["temp"]
                desc = data["weather"][0]["description"]
                return True, f"Kết nối thời tiết tốt! {city}: {temp}°C, {desc}"
            return False, f"Mã HTTP: {resp.status}"
    except urllib.error.HTTPError as e:
        if e.code == 401:
            return False, "API Key không hợp lệ (401). Nếu mới tạo, hãy chờ 15-30 phút để OpenWeatherMap kích hoạt."
        elif e.code == 404:
            return False, f"Không tìm thấy thành phố '{city}' (404)."
        return False, f"Lỗi HTTP {e.code}: {e.reason}"
    except Exception as e:
        return False, f"Lỗi kết nối: {safe_sync_error(e, api_key)}"

def test_lastfm_user_sync(username: str, api_key: str = "") -> tuple:
    """Kiểm tra kết nối và tính hợp lệ của tài khoản Last.fm"""
    if not username:
        return True, "Chưa cấu hình Last.fm."
    if not api_key:
        return False, "Chưa có LASTFM_API_KEY riêng. Điền key vào .env hoặc chạy python setup.py."
    try:
        key = api_key
        url = f"https://ws.audioscrobbler.com/2.0/?method=user.getrecenttracks&user={urllib.parse.quote(username)}&api_key={key}&format=json&limit=1"
        req = urllib.request.Request(url, headers={"User-Agent": "TelegramProfileUpdater/1.0"})
        with urllib.request.urlopen(req, timeout=6) as resp:
            if resp.status == 200:
                data = json.loads(resp.read().decode("utf-8"))
                if "error" in data:
                    return False, f"Lỗi Last.fm: {data.get('message', 'Không tìm thấy user')}"
                recent = data.get("recenttracks", {})
                tracks = recent.get("track", [])
                total = recent.get("@attr", {}).get("total", "0")
                if tracks:
                    first = tracks[0] if isinstance(tracks, list) else tracks
                    t_name = first.get("name", "")
                    a_info = first.get("artist", {})
                    a_name = a_info.get("#text") if isinstance(a_info, dict) else str(a_info)
                    is_playing = first.get("@attr", {}).get("nowplaying") == "true"
                    status = "Đang phát 🎧" if is_playing else "Bài gần nhất 🎵"
                    return True, f"Kết nối Last.fm tốt! ({total} scrobbles). {status}: {t_name} - {a_name}"
                return True, f"Kết nối Last.fm tốt! (User {username} chưa có scrobbles)."
            return False, f"Mã HTTP: {resp.status}"
    except Exception as e:
        return False, f"Lỗi kết nối Last.fm: {safe_sync_error(e, api_key)}"

# ============================================================
# BÀN PHÍM NÚT BẤM (INLINE KEYBOARDS)
# ============================================================

def get_main_keyboard(lang: str = None):
    """Bàn phím Menu chính hỗ trợ đa ngôn ngữ (vi/en)"""
    lang = lang or state.config.get("LANGUAGE", "vi")
    run_btn = Button.inline(get_text("btn_stop_updater", lang), data="toggle_engine") if engine.is_running else Button.inline(get_text("btn_start_updater", lang), data="toggle_engine")
    pause_btn = Button.inline(get_text("btn_resume", lang) if state.is_paused else get_text("btn_pause", lang), data="toggle_pause")

    return [
        [Button.inline(get_text("btn_update_now", lang), data="update_now"), Button.inline(get_text("btn_preview_profile", lang), data="preview")],
        [Button.inline(get_text("btn_preview_bio", lang), data="preview_bio"), Button.inline(get_text("btn_weather_card", lang), data="weather_card")],
        [run_btn, pause_btn],
        [Button.inline(get_text("btn_settings", lang), data="menu_settings"), Button.inline(get_text("btn_language", lang), data="menu_language")],
        [Button.inline(get_text("btn_status", lang), data="status"), Button.inline(get_text("btn_help", lang), data="help")],
        [Button.inline("🏓 Ping · IP hidden" if lang == "en" else "🏓 Ping · ẩn IP", data="tool_ping"), Button.inline(get_text("btn_check_updates", lang), data="updatecheck")],
        [Button.inline("🛠 Setup wizard" if lang == "en" else "🛠 Cài đặt từng bước", data="menu_setup"), Button.inline("🎲 Random", data="menu_random")]
    ]

def get_settings_keyboard(lang: str = None):
    """Bàn phím Menu Cài đặt hỗ trợ đa ngôn ngữ"""
    lang = lang or state.config.get("LANGUAGE", "vi")
    has_session = bool(state.config.get("SESSION_STRING"))
    session_label = get_text("btn_change_account", lang) if has_session else get_text("btn_login_account", lang)
    has_lastfm = "✔" if state.config.get("LASTFM_USERNAME") else "➕"
    boot_on = "✔" if autostart.status() else "➕"

    return [
        [Button.inline(session_label, data="setup_login")],
        [Button.inline(get_text("btn_set_name", lang), data="setup_name"), Button.inline(get_text("btn_set_city", lang), data="setup_city")],
        [Button.inline(f"🎵 Last.fm ({has_lastfm})", data="setup_lastfm"), Button.inline("🔑 Last.fm API key", data="setup_lastfm_key")],
        [Button.inline(get_text("btn_set_weather", lang), data="setup_weather"), Button.inline("🎲 Random", data="menu_random")],
        [Button.inline(get_text("btn_set_timezone", lang), data="setup_timezone"), Button.inline(get_text("btn_set_api_creds", lang), data="setup_api_creds")],
        [Button.inline(get_text("btn_set_format", lang), data="setup_format"), Button.inline(get_text("btn_language", lang), data="menu_language")],
        [Button.inline(f"{get_text('btn_autostart', lang)} ({boot_on})", data="toggle_autostart")],
        [Button.inline(get_text("btn_check_updates", lang), data="updatecheck")],
        [Button.inline("🧹 Reset settings" if lang == "en" else "🧹 Đặt lại cấu hình", data="reset_request")],
        [Button.inline("🏠 Home", data="main_menu")]
    ]

def get_cancel_keyboard(lang: str = None):
    """Nút bấm hủy thao tác"""
    lang = lang or state.config.get("LANGUAGE", "vi")
    return [[Button.inline(get_text("btn_cancel", lang), data="cancel_action")]]

def get_language_keyboard(lang: str = None):
    """Bàn phím chọn ngôn ngữ hiển thị (Select Language)"""
    lang = lang or state.config.get("LANGUAGE", "vi")
    vi_chk = " ✔" if lang == "vi" else ""
    en_chk = " ✔" if lang == "en" else ""
    return [
        [Button.inline(f"🇻🇳 Tiếng Việt{vi_chk}", data="set_lang_vi"), Button.inline(f"🇬🇧 English{en_chk}", data="set_lang_en")],
        [Button.inline("🏠 Home", data="main_menu")]
    ]

def get_timezone_keyboard():
    """Bàn phím chọn nhanh múi giờ"""
    return [
        [Button.inline("🇻🇳 Việt Nam (Asia/Ho_Chi_Minh)", data="tz_Asia/Ho_Chi_Minh")],
        [Button.inline("🇹🇭 Thái Lan (Asia/Bangkok)", data="tz_Asia/Bangkok")],
        [Button.inline("🇯🇵 Nhật Bản (Asia/Tokyo)", data="tz_Asia/Tokyo")],
        [Button.inline("🌐 Tự nhập múi giờ khác", data="tz_custom")],
        [Button.inline("⬅️ Quay lại", data="menu_settings")]
    ]

def get_format_keyboard(lang: str = None):
    """Bàn phím cài đặt định dạng với các mẫu có sẵn và tùy biến"""
    lang = lang or state.config.get("LANGUAGE", "vi")
    return [
        [Button.inline("🎲 {base_name} | HH:mm - DD/MM | GMT | Random", data="preset_10")],
        [Button.inline("🌟 Mẫu 1: {base_name} | HH:mm - DD/MM/YYYY", data="preset_1")],
        [Button.inline("📅 Mẫu 2: {base_name} | {thu}, DD/MM/YYYY - HH:mm", data="preset_2")],
        [Button.inline("🎵 Mẫu 3: {base_name} | {music_or_weather}", data="preset_6")],
        [Button.inline("🎧 Mẫu 4 (Bio): {music_or_weather} ⏰ HH:mm", data="preset_7")],
        [Button.inline("🌤️ Mẫu 5 (Bio): 📍 {city} • {weather_short} ⏰ HH:mm", data="preset_8")],
        [Button.inline("🎶 Mẫu 6 (Bio): {music_or_weather} | 📍 {city}", data="preset_9")],
        [Button.inline("⏰ Mẫu 7: {base_name} | {thu_ngan} • HH:mm", data="preset_3")],
        [Button.inline("⚡ Mẫu 8: {base_name} ⏰ HH:mm (DD/MM)", data="preset_4")],
        [Button.inline(get_text("btn_preview_bio_detail", lang), data="preview_bio")],
        [Button.inline(get_text("btn_custom_name_fmt", lang), data="fmt_name"), Button.inline(get_text("btn_custom_bio_fmt", lang), data="fmt_bio")],
        [Button.inline(get_text("btn_reset_fmt", lang), data="fmt_reset"), Button.inline(get_text("btn_back", lang), data="menu_settings")]
    ]

# ============================================================
# ĐỊNH DẠNG NỘI DUNG TIN NHẮN (BILINGUAL i18n)
# ============================================================

def format_dashboard(lang: str = None):
    """Nội dung Bảng điều khiển chính"""
    lang = lang or state.config.get("LANGUAGE", "vi")
    if not engine.is_running:
        status_line = get_text("status_stopped", lang)
    elif state.is_paused:
        status_line = get_text("status_paused", lang)
    else:
        status_line = get_text("status_running", lang)

    account_text = f"{escape(state.account_name)} (ID: <code>{state.account_id}</code>)" if state.account_id else get_text("not_logged_in", lang)
    has_session = get_text("has_session", lang) if state.config.get("SESSION_STRING") else get_text("no_session", lang)
    music_label = get_text("field_music", lang)
    music_line = f"{music_label} {escape(state.current_music)}\n" if state.current_music else ""
    # weather_data có thể chưa có khóa weather_full (dữ liệu cũ/thiếu);
    # get() trả None và escape(None) làm /status ném AttributeError.
    weather_display = ((state.weather_data or {}).get("weather_full")
                       or state.current_weather or get_text("no_info", lang))
    lang_display = "Tiếng Việt 🇻🇳" if lang == "vi" else "English 🇬🇧"

    total_str = get_text("field_total_updates", lang)
    last_update_str = state.last_update_time if state.last_update_time != "Chưa cập nhật" else get_text("not_updated", lang)

    return (
        f"{get_text('dashboard_title', lang)}\n"
        f"━━━━━━━━━━━━━━━━━━━━━━━━━━━━\n"
        f"{get_text('field_status', lang)} {status_line}\n"
        f"{get_text('field_account', lang)} {account_text} ({has_session})\n"
        f"{get_text('field_current_name', lang)} <code>{escape(state.current_name or get_text('not_updated', lang))}</code>\n"
        f"{get_text('field_current_bio', lang)} <code>{escape(state.current_bio or get_text('not_updated', lang))}</code>\n"
        f"{music_line}"
        f"{get_text('field_weather', lang)} {escape(weather_display)}\n"
        f"{get_text('field_base_name', lang)} <code>{escape(state.config.get('BASE_NAME') or '')}</code>\n"
        f"{get_text('field_city', lang)} <code>{escape(state.config.get('CITY') or '')}</code>\n"
        f"{get_text('field_timezone', lang)} <code>{escape(state.config.get('TIMEZONE') or '')}</code>\n"
        f"{get_text('field_language', lang)} <code>{lang_display}</code> (/lang)\n"
        f"{get_text('field_last_update', lang)} <code>{escape(last_update_str)}</code> ({total_str}: {state.update_count})\n"
        + (f"{get_text('field_last_error', lang)} <code>{escape(state.last_error)}</code>\n" if state.last_error else "")
    )

def format_profile_preview(lang="vi"):
    name, bio = generate_preview()
    first = clip_units((state.config.get("BASE_NAME") or "tên").strip(), 64)
    last = name[len(first):].strip() if name.startswith(first) else name
    en = lang == "en"
    return (
        f"👁️ <b>{'PROFILE PREVIEW' if en else 'XEM TRƯỚC PROFILE'}</b>\n\n"
        f"• <b>{'First name' if en else 'Tên'}:</b> <code>{escape(first)}</code> ({units(first)}/64)\n"
        f"• <b>{'Last name · suffix' if en else 'Họ · hậu tố'}:</b> <code>{escape(last) or '—'}</code> ({units(last)}/64)\n"
        f"• <b>Bio:</b> <code>{escape(bio)}</code> ({units(bio)}/70)\n\n"
        + get_text("profile_name_hint", lang)
    )


def format_settings_text(lang: str = None):
    """Nội dung trang Cài đặt"""
    lang = lang or state.config.get("LANGUAGE", "vi")
    if lang == "en":
        has_sess = "✔ Configured" if state.config.get("SESSION_STRING") else "✘ Missing (Login required)"
        has_weather = "✔ OpenWeatherMap API" if state.config.get("WEATHER_API") else "✔ wttr.in (Automatic & Free)"
        lastfm_user = state.config.get("LASTFM_USERNAME") or "Not configured"
        return (
            f"⚙️ <b>SYSTEM CONFIGURATION & SETTINGS</b>\n"
            f"━━━━━━━━━━━━━━━━━━━━━━━━━━━━\n"
            f"• <b>Telegram Account:</b> {has_sess}\n"
            f"• <b>API_ID:</b> {secret_status(state.config.get('API_ID'), lang)}\n"
            f"• <b>API_HASH:</b> {secret_status(state.config.get('API_HASH'), lang)}\n"
            f"• <b>Fixed Name (BASE_NAME):</b> <code>{escape(state.config.get('BASE_NAME') or '')}</code>\n"
            f"• <b>Last.fm Username:</b> <code>{escape(lastfm_user)}</code>\n"
            f"• <b>City:</b> <code>{escape(state.config.get('CITY') or '')}</code>\n"
            f"• <b>Weather Source:</b> {has_weather}\n"
            f"• <b>Timezone:</b> <code>{escape(state.config.get('TIMEZONE') or '')}</code>\n"
            f"• <b>Language:</b> <code>English 🇬🇧</code> (/lang)\n"
            f"• <b>NAME_FORMAT:</b> <code>{escape(state.config.get('NAME_FORMAT') or '')}</code>\n"
            f"• <b>BIO_FORMAT:</b> <code>{escape(state.config.get('BIO_FORMAT') or '')}</code>\n\n"
            + get_text("profile_name_hint", lang) + "\n\n"
            "<i>Tap an option below to configure:</i>"
        )
    else:
        has_sess = "✔ Đã cấu hình" if state.config.get("SESSION_STRING") else "✘ Chưa có (Cần đăng nhập)"
        has_weather = "✔ OpenWeatherMap API" if state.config.get("WEATHER_API") else "✔ wttr.in (Tự động miễn phí)"
        lastfm_user = state.config.get("LASTFM_USERNAME") or "Chưa cấu hình"
        return (
            f"⚙️ <b>CÀI ĐẶT & CẤU HÌNH HỆ THỐNG</b>\n"
            f"━━━━━━━━━━━━━━━━━━━━━━━━━━━━\n"
            f"• <b>Tài khoản Telegram:</b> {has_sess}\n"
            f"• <b>API_ID:</b> {secret_status(state.config.get('API_ID'), lang)}\n"
            f"• <b>API_HASH:</b> {secret_status(state.config.get('API_HASH'), lang)}\n"
            f"• <b>Tên hiển thị cố định:</b> <code>{escape(state.config.get('BASE_NAME') or '')}</code>\n"
            f"• <b>Tài khoản Last.fm:</b> <code>{escape(lastfm_user)}</code>\n"
            f"• <b>Tỉnh / Thành phố:</b> <code>{escape(state.config.get('CITY') or '')}</code>\n"
            f"• <b>Nguồn Thời tiết:</b> {has_weather}\n"
            f"• <b>Múi giờ:</b> <code>{escape(state.config.get('TIMEZONE') or '')}</code>\n"
            f"• <b>Ngôn ngữ:</b> <code>Tiếng Việt 🇻🇳</code> (/lang)\n"
            f"• <b>Định dạng Tên:</b> <code>{escape(state.config.get('NAME_FORMAT') or '')}</code>\n"
            f"• <b>Định dạng Bio:</b> <code>{escape(state.config.get('BIO_FORMAT') or '')}</code>\n\n"
            + get_text("profile_name_hint", lang) + "\n\n"
            "<i>Bấm vào một mục bên dưới để cấu hình:</i>"
        )

def format_weather_card(lang: str = None):
    """Nội dung thẻ Thời tiết chi tiết hỗ trợ vi/en"""
    lang = lang or state.config.get("LANGUAGE", "vi")
    w = state.weather_data or {}
    city = state.config.get("CITY", "Bac Ninh")
    # Giá trị thời tiết đến từ API/wttr.in và tên thành phố do người dùng nhập;
    # escape trước khi ghép vào HTML, nếu không "<" sẽ cắt cụt cả tin nhắn.
    # API trả số (int) cho temp/humidity nên phải str() trước khi escape.
    e = lambda value: escape(str(value))

    temp = w.get("temp") or state.weather_temp or ("N/A" if lang == "en" else "Chưa có")
    feels = w.get("feels_like") or state.weather_feels_like or temp
    desc = w.get("desc") or state.weather_desc or ("Clear" if lang == "en" else "Bình thường")
    icon = w.get("icon") or (str(state.weather_short)[:2] if state.weather_short else "🌤️")
    hum = w.get("humidity") or state.weather_humidity or "N/A"
    wind = w.get("wind") or state.weather_wind or "N/A"
    pressure = w.get("pressure") or "1013hPa"
    sunrise = w.get("sunrise") or "N/A"
    sunset = w.get("sunset") or "N/A"
    short_str = e(w.get("weather_short") or f"{icon} {temp}")
    source = "OpenWeatherMap API" if state.config.get("WEATHER_API") else ("wttr.in (Auto free multi-source)" if lang == "en" else "wttr.in (Tự động đa nguồn)")
    title = get_text("weather_card_title", lang, city=e(city.upper()))
    cond = get_text("weather_condition", lang, icon=e(icon), desc=e(desc))
    t_line = get_text("weather_temp", lang, temp=e(temp), feels=e(feels))
    h_line = get_text("weather_humidity", lang, hum=e(hum))
    w_line = get_text("weather_wind", lang, wind=e(wind))
    p_line = get_text("weather_pressure", lang, pressure=e(pressure))
    sr_line = get_text("weather_sunrise", lang, sunrise=e(sunrise))
    ss_line = get_text("weather_sunset", lang, sunset=e(sunset))
    src_line = get_text("weather_source", lang, source=e(source))
    tags_hdr = get_text("weather_tags_title", lang)

    return (
        f"{title}\n"
        f"━━━━━━━━━━━━━━━━━━━━━━━━━━━━\n"
        f"{cond}\n"
        f"{t_line}\n"
        f"{h_line}\n"
        f"{w_line}\n"
        f"{p_line}\n"
        f"{sr_line}\n"
        f"{ss_line}\n"
        f"{src_line}\n\n"
        f"{tags_hdr}\n"
        f"• <code>{{weather}}</code>\n"
        f"• <code>{{weather_short}}</code> (e.g. <code>{short_str}</code>)\n"
        f"• <code>{{temp}}</code> (<code>{e(temp)}</code>) | <code>{{feels_like}}</code> (<code>{e(feels)}</code>)\n"
        f"• <code>{{humidity}}</code> (<code>{e(hum)}</code>) | <code>{{wind}}</code> (<code>{e(wind)}</code>)\n"
        f"• <code>{{weather_desc}}</code> (<code>{e(desc)}</code>) | <code>{{weather_icon}}</code> (<code>{e(icon)}</code>)"
    )

def format_bio_preview_card(lang: str = None):
    """Nội dung thẻ Xem trước Bio chuyên sâu hỗ trợ vi/en"""
    lang = lang or state.config.get("LANGUAGE", "vi")
    from profile_engine import generate_bio_preview
    bio_data = generate_bio_preview()
    cur_fmt = bio_data["template"]
    cur_bio = bio_data["current"]
    cur_len = bio_data["current_len"]
    status_icon = get_text("bio_valid", lang) if not bio_data["is_over_limit"] else get_text("bio_invalid", lang)

    music_user = state.config.get("LASTFM_USERNAME")
    if music_user:
        music_status = f"✔ <code>{escape(music_user)}</code>"
    else:
        music_status = "✘ Not connected (/lastfm)" if lang == "en" else "✘ Chưa kết nối (/lastfm)"

    return (
        f"{get_text('bio_preview_title', lang)}\n"
        f"━━━━━━━━━━━━━━━━━━━━━━━━━━━━\n"
        f"{get_text('bio_template_label', lang)}\n"
        f"  <code>{escape(cur_fmt)}</code>\n\n"
        f"{get_text('bio_actual_label', lang)}\n"
        f"  👉 <b>{escape(cur_bio)}</b>\n"
        f"  {get_text('bio_length_label', lang, len=cur_len, status=status_icon)}\n"
        f"• <b>Last.fm:</b> {music_status}\n\n"
        f"━━━━━━━━━━━━━━━━━━━━━━━━━━━━\n"
        f"{get_text('bio_scenarios_title', lang)}\n\n"
        f"{get_text('bio_scenario_music', lang)}\n"
        f"👉 <code>{escape(bio_data['with_music'])}</code> ({bio_data['with_music_len']}/70)\n\n"
        f"{get_text('bio_scenario_no_music', lang)}\n"
        f"👉 <code>{escape(bio_data['no_music'])}</code> ({bio_data['no_music_len']}/70)\n\n"
        f"{get_text('bio_tip', lang)}"
    )

# ============================================================
# BỘ XỬ LÝ LỆNH USERBOT (SELF-COMMANDS)
# ============================================================

def update_editor(message, userbot=False):
    async def edit(text, parse_mode="html", buttons=None):
        kwargs = {"parse_mode": parse_mode}
        if buttons is not None and not userbot:
            kwargs["buttons"] = [[Button.inline(item["text"], data=item["callback_data"]) for item in row] for row in buttons]
        await message.edit(text, **kwargs)
    return edit


def update_owner(message, userbot=False):
    owner = getattr(message, "sender_id", None) if userbot else None
    return int(owner or state.config.get("ADMIN_ID") or state.account_id or 0)


async def handle_updatecheck(message, userbot=False):
    """Kiểm tra và hỏi trước; chưa clone/cài/cập nhật mã nguồn."""
    lang = state.config.get("LANGUAGE", "vi")
    if state.is_resetting:
        return

    await run_update_check(update_editor(message, userbot), lang, updater=bot_updater, owner_id=update_owner(message, userbot), userbot=userbot)


async def handle_update_action(message, token, confirm=True, userbot=False):
    if state.is_resetting:
        return
    await run_update_action(
        update_editor(message, userbot), update_owner(message, userbot), token, state.config.get("LANGUAGE", "vi"),
        updater=bot_updater, confirm=confirm, userbot=userbot,
        secret_values=[*config_secrets(state.config), state.config.get("API_ID", "")],
    )


async def handle_link_transfer(event, client, argument, lang, userbot=False):
    if state.is_resetting:
        return
    url = await link_argument(event, argument)

    async def upload(path, filename, progress):
        await client.send_file(
            event.chat_id, str(path), caption=escape(filename), parse_mode="html",
            force_document=True, silent=True, progress_callback=progress,
            reply_to=getattr(event, "reply_to_msg_id", None),
        )
    await file_transfers.run(
        url, event.edit, upload, owner_id=int(event.sender_id), chat_id=event.chat_id,
        userbot=userbot, lang=lang,
    )


def format_random_entries(title, entries):
    """Chia danh sách thành nhiều tin nhắn, không vượt giới hạn Telegram."""
    pages = []
    page = title
    for entry in entries:
        display = entry.text[:160] + ("…" if len(entry.text) > 160 else "")
        line = f"\n• <code>{entry.uid}</code> — <code>{escape(display)}</code>"
        if len((page + line).encode("utf-16-le")) // 2 > 3500:
            pages.append(page)
            page = title
        page += line
    pages.append(page)
    return pages


async def handle_random_command(event, cmd, arg, lang, helper=False):
    try:
        if cmd == "updaterandom":
            if not arg:
                pages = [get_text("random_add_usage", lang)]
            else:
                added = random_names.add(arg)
                if added:
                    state.trigger_update()
                    pages = format_random_entries(get_text("random_added", lang, count=len(added)), added)
                else:
                    pages = [get_text("random_duplicate", lang)]
        elif cmd == "lsrandom":
            entries = random_names.entries()
            pages = format_random_entries(get_text("random_list", lang, count=len(entries)), entries) if entries else [get_text("random_empty", lang)]
        else:
            uid = arg.strip().strip("{}").strip()
            if not uid:
                pages = [get_text("random_remove_usage", lang)]
            else:
                removed = random_names.remove(uid)
                if removed is not None:
                    state.trigger_update()
                    pages = format_random_entries(get_text("random_removed", lang), [removed])
                else:
                    pages = [get_text("random_not_found", lang, uid=escape(uid[:80]))]
    except (OSError, UnicodeError) as exc:
        pages = [get_text("random_file_error", lang, details=escape(str(exc)[:500]))]

    if helper and hasattr(event, "show_pages"):
        await event.show_pages(pages)
        return
    for index, page in enumerate(pages):
        if helper or index:
            await event.reply(page, parse_mode="html")
        else:
            await event.edit(page, parse_mode="html")


def format_help(lang="vi", helper=False):
    p = "/" if helper else "."
    name_cmd = "setname" if helper else "name"
    city_cmd = "setcity" if helper else "city"
    settings_help = ""
    if helper:
        settings_help = (
            "• <code>/settings</code>: settings buttons; <code>/reset</code>: keep only bot token/admin (confirmation required).\n"
            "• <code>/shell &lt;command&gt;</code>: any Linux/Termux command, e.g. <code>/shell ls -la</code> or <code>/shell fastfetch</code> (admin only, 30 seconds).\n"
            if lang == "en" else
            "• <code>/settings</code>: cài bằng nút bấm; <code>/reset</code>: chỉ giữ token bot/admin (cần xác nhận).\n"
            "• <code>/shell &lt;lệnh&gt;</code>: chạy lệnh Linux/Termux bất kỳ, VD <code>/shell ls -la</code>, <code>/shell fastfetch</code> (chỉ admin, 30 giây).\n"
        )
    else:
        settings_help = (
            "• <code>.loghere</code> / <code>.unloghere</code>, <code>.logconfig</code>: inline ✅/❌ log settings; AFK + links required.\n"
            if lang == "en" else
            "• <code>.loghere</code> / <code>.unloghere</code>, <code>.logconfig</code>: bảng log ✅/❌; bắt buộc AFK + link.\n"
        )
    example = (
        f"<code>{p}{name_cmd} HzzMonet</code>\n"
        f"<code>{p}nameformat {DEFAULT_NAME_FORMAT}</code>\n"
        f"<code>{p}updaterandom sleep</code>\n"
        f"<code>{p}preview</code>"
    )
    if lang == "en":
        where = "Send one command per message in this private bot chat. Use /setup for account login and setup buttons." if helper else "Send one command per message from your own account in Saved Messages."
        return (
            f"📖 <b>QUICK START</b>\n{where}\n\n"
            f"<b>1. Name + time + GMT + random</b>\n{example}\n"
            "Replace HzzMonet with your name; keep the {placeholders} unchanged.\n\n"
            f"<b>2. Random entries in name.txt</b>\n"
            f"• <code>{p}updaterandom text</code>: add; multiple lines supported.\n"
            f"• <code>{p}lsrandom</code>: show entries and UIDs.\n"
            f"• <code>{p}rmrandom UID</code>: use the code from the list, not a Telegram user ID.\n\n"
            f"<b>3. Controls</b>\n"
            f"• <code>{p}update</code>: update name/bio now.\n"
            f"• <code>{p}updatecheck</code>: compare GitHub commits; asks before updating CODE.\n"
            f"• <code>{p}status</code>, <code>{p}pause</code>, <code>{p}resume</code>\n"
            f"• <code>{p}afk [10s] [reason]</code>, <code>{p}on</code>: away / back; replies auto-delete (default 10s).\n"
            f"• <code>{p}ping [host]</code>: Telegram + uptime; default host google.com.\n"
            f"• <code>{p}sp</code> / <code>{p}speedtest</code>: speed test, IP hidden.\n"
            f"• <code>{p}whois example.com</code>: domain lookup.\n"
            f"• <code>{p}l URL</code>: direct link → Telegram (max 100 MiB); <code>{p}cancel</code> stops it.\n"
            f"{settings_help}"
            f"• <code>{p}bioformat {{weather_short}} ⏰ HH:mm</code>: change bio.\n"
            f"• <code>{p}previewbio</code>: check the 70-character bio limit.\n"
            f"• <code>{p}{city_cmd} Hanoi</code>, <code>{p}weather</code>\n"
            f"• <code>{p}lastfm username</code>, <code>{p}music</code>: needs your own LASTFM_API_KEY in .env.\n"
            f"• <code>{p}lang vi</code> / <code>{p}lang en</code>\n\n"
            "Setup and troubleshooting: https://github.com/thinhzero/tg-name#readme\n"
            "Never share .env, sessions, OTP or 2FA passwords."
        )
    where = "Gửi từng lệnh riêng trong chat riêng với bot này. /setup mở nút đăng nhập và cài đặt." if helper else "Tự gửi từng lệnh riêng trong Saved Messages bằng tài khoản đã đăng nhập."
    return (
        f"📖 <b>HƯỚNG DẪN NHANH</b>\n{where}\n\n"
        f"<b>1. Tên + giờ + GMT + random</b>\n{example}\n"
        "Thay HzzMonet bằng tên của bạn; giữ nguyên các {từ_khóa} trong mẫu.\n\n"
        f"<b>2. Random trong name.txt</b>\n"
        f"• <code>{p}updaterandom nội dung</code>: thêm; có thể gửi nhiều dòng.\n"
        f"• <code>{p}lsrandom</code>: xem nội dung và UID.\n"
        f"• <code>{p}rmrandom UID</code>: lấy mã mục trong danh sách, không phải ID tài khoản.\n\n"
        f"<b>3. Điều khiển</b>\n"
        f"• <code>{p}update</code>: đổi tên/bio ngay.\n"
        f"• <code>{p}updatecheck</code>: đếm commit GitHub; hỏi trước khi cập nhật CODE.\n"
        f"• <code>{p}status</code>, <code>{p}pause</code>, <code>{p}resume</code>\n"
        f"• <code>{p}afk [10s] [lý do]</code>, <code>{p}on</code>: bật / tắt vắng mặt; tự xóa trả lời (mặc định 10s).\n"
        f"• <code>{p}ping [host]</code>: Telegram + uptime; mặc định ping google.com.\n"
        f"• <code>{p}sp</code> / <code>{p}speedtest</code>: đo mạng, ẩn IP.\n"
        f"• <code>{p}whois example.com</code>: tra tên miền.\n"
        f"• <code>{p}l URL</code>: link trực tiếp → Telegram (tối đa 100 MiB); <code>{p}cancel</code> để hủy.\n"
        f"{settings_help}"
        f"• <code>{p}bioformat {{weather_short}} ⏰ HH:mm</code>: đổi mẫu bio.\n"
        f"• <code>{p}previewbio</code>: kiểm tra giới hạn 70 ký tự bio.\n"
        f"• <code>{p}{city_cmd} Hanoi</code>, <code>{p}weather</code>\n"
        f"• <code>{p}lastfm username</code>, <code>{p}music</code>: cần LASTFM_API_KEY riêng trong .env.\n"
        f"• <code>{p}lang vi</code> / <code>{p}lang en</code>\n\n"
        "Cài đặt và sửa lỗi: https://github.com/thinhzero/tg-name#readme\n"
        "Không chia sẻ .env, session, OTP hoặc mật khẩu 2FA."
    )


def register_userbot_handlers(client: TelegramClient):
    """Đăng ký các lệnh tự điều khiển trên Userbot (.status, .name, .update, ...)"""
    @client.on(events.NewMessage(outgoing=True, pattern=r"^\.(help|status|update|updatecheck|updateconfirm|updatecancel|updaterandom|lsrandom|rmrandom|afk|on|ping|whois|l|cancel|loghere|unloghere|logconfig|logtypes|speedtest|speetest|speed|sp|name|setname|basename|city|pause|resume|nameformat|setnameformat|bioformat|setbio|lastfm|music|bio|previewbio|preview|weather|lang)(?:\s+([\s\S]+))?$"))
    async def userbot_command_handler(event):
        cmd = event.pattern_match.group(1).lower()
        arg = (event.pattern_match.group(2) or "").strip()
        cur_lang = state.config.get("LANGUAGE", "vi")
        chat_log.emit("command", {"command": f".{cmd}"})

        if cmd in ("loghere", "unloghere", "logconfig", "logtypes"):
            if not state.is_resetting:
                await chat_log.command(event, cmd, arg, client, state)

        elif cmd in ("speedtest", "speetest", "speed", "sp"):
            if not state.is_resetting:
                await speed_tests.run(event.edit, owner_id=event.sender_id, chat_id=event.chat_id, userbot=True, lang=cur_lang, secret_values=config_secrets(state.config))

        elif cmd == "whois":
            if not state.is_resetting:
                await lookup_message(cmd, arg, event.edit, cur_lang)

        elif cmd == "l":
            await handle_link_transfer(event, client, arg, cur_lang, userbot=True)

        elif cmd == "cancel":
            if not state.is_resetting:
                cancelled = file_transfers.cancel(int(event.sender_id), event.chat_id, userbot=True)
                cancelled = speed_tests.cancel(int(event.sender_id), event.chat_id, userbot=True) or cancelled
                await event.edit(get_text("tasks_cancelled" if cancelled else "tasks_not_running", cur_lang), parse_mode="html")

        elif cmd == "afk":
            try:
                delete_after, reason = parse_afk_args(arg)
            except ValueError:
                await event.edit(get_text("afk_usage", cur_lang), parse_mode="html")
                return
            presence.enable(reason, delete_after=delete_after)
            await event.edit(presence.notice(cur_lang), parse_mode="html")

        elif cmd == "on":
            presence.disable()
            await event.delete()

        elif cmd == "ping":
            await ping_message(arg, event.edit, cur_lang)

        elif cmd == "help":
            await event.edit(format_help(cur_lang), parse_mode="html")

        elif cmd == "lang":
            arg_l = arg.lower()
            if arg_l in ("en", "english", "anh"):
                state.update_config({"LANGUAGE": "en"})
                state.trigger_update()
                await event.edit(get_text("lang_switched", "en"), parse_mode="html")
            elif arg_l in ("vi", "vietnamese", "viet", "tiengviet"):
                state.update_config({"LANGUAGE": "vi"})
                state.trigger_update()
                await event.edit(get_text("lang_switched", "vi"), parse_mode="html")
            else:
                msg = f"🌐 <b>Current Language / Ngôn ngữ hiện tại:</b> <code>{cur_lang}</code>\n• Switch: <code>.lang en</code> (English) or <code>.lang vi</code> (Tiếng Việt)"
                await event.edit(msg, parse_mode="html")

        elif cmd == "status":
            await event.edit(format_dashboard(), parse_mode="html")

        elif cmd == "update":
            state.trigger_update()
            await event.edit("🔄 <i>Đã gửi yêu cầu cập nhật profile ngay lập tức...</i>", parse_mode="html")

        elif cmd == "updatecheck":
            await event.edit(get_text("self_update_checking", cur_lang), parse_mode="html")
            await handle_updatecheck(event, userbot=True)

        elif cmd in ("updateconfirm", "updatecancel"):
            await handle_update_action(event, arg, confirm=cmd == "updateconfirm", userbot=True)

        elif cmd in ("updaterandom", "lsrandom", "rmrandom"):
            await handle_random_command(event, cmd, arg, cur_lang)

        elif cmd in ("previewbio", "bio", "setbio", "bioformat"):
            if arg:
                state.update_config({"BIO_FORMAT": arg})
                state.trigger_update()
                _, p_bio = generate_preview()
                if cur_lang == "en":
                    await event.edit(f"✅ <i>Updated BIO_FORMAT!</i>\n• <b>Pattern:</b> <code>{escape(arg)}</code>\n• <b>Preview Bio:</b> <code>{escape(p_bio)}</code> ({units(p_bio)}/70)", parse_mode="html")
                else:
                    await event.edit(f"✅ <i>Đã đổi BIO_FORMAT!</i>\n• <b>Mẫu:</b> <code>{escape(arg)}</code>\n• <b>Bio hiển thị mới:</b> <code>{escape(p_bio)}</code> ({units(p_bio)}/70 ký tự)", parse_mode="html")
            else:
                await event.edit(format_bio_preview_card(cur_lang), parse_mode="html")

        elif cmd == "preview":
            await event.edit(format_profile_preview(cur_lang), parse_mode="html")

        elif cmd == "weather":
            await event.edit(format_weather_card(), parse_mode="html")

        elif cmd in ("name", "setname", "basename"):
            if not arg:
                prompt = "⚠️ <i>Please enter new name. Example:</i> <code>.name HzzMonet</code>" if cur_lang == "en" else "⚠️ <i>Vui lòng nhập tên mới. Ví dụ:</i> <code>.name HzzMonet</code>"
                await event.edit(prompt, parse_mode="html")
                return
            state.update_config({"BASE_NAME": arg})
            state.trigger_update()
            p_name, _ = generate_preview()
            if cur_lang == "en":
                await event.edit(f"✅ <i>Changed BASE_NAME to:</i> <b>{escape(arg)}</b>\n• <b>Preview Name:</b> <code>{escape(p_name)}</code> ({units(p_name)}/64)", parse_mode="html")
            else:
                await event.edit(f"✅ <i>Đã đổi BASE_NAME thành:</i> <b>{escape(arg)}</b>\n• <b>Tên hiển thị mới:</b> <code>{escape(p_name)}</code> ({units(p_name)}/64 ký tự)", parse_mode="html")

        elif cmd in ("nameformat", "setnameformat"):
            if not arg:
                prompt = "⚠️ <i>Please enter pattern. Example:</i> <code>.nameformat {base_name} | HH:mm - DD/MM/YYYY</code>" if cur_lang == "en" else "⚠️ <i>Vui lòng nhập mẫu. Ví dụ:</i> <code>.nameformat {base_name} | HH:mm - DD/MM/YYYY</code>"
                await event.edit(prompt, parse_mode="html")
                return
            state.update_config({"NAME_FORMAT": arg})
            state.trigger_update()
            p_name, _ = generate_preview()
            if cur_lang == "en":
                await event.edit(f"✅ <i>Updated NAME_FORMAT!</i>\n• <b>Pattern:</b> <code>{escape(arg)}</code>\n• <b>Preview Name:</b> <code>{escape(p_name)}</code> ({units(p_name)}/64)", parse_mode="html")
            else:
                await event.edit(f"✅ <i>Đã đổi NAME_FORMAT!</i>\n• <b>Mẫu:</b> <code>{escape(arg)}</code>\n• <b>Tên hiển thị mới:</b> <code>{escape(p_name)}</code> ({units(p_name)}/64 ký tự)", parse_mode="html")

        elif cmd == "lastfm":
            if not arg:
                curr_u = state.config.get("LASTFM_USERNAME") or "Chưa cấu hình"
                await event.edit(f"🎵 <i>Tài khoản Last.fm hiện tại:</i> <code>{escape(curr_u)}</code>\n<i>Để đổi:</i> <code>.lastfm &lt;username&gt;</code>", parse_mode="html")
                return
            state.update_config({"LASTFM_USERNAME": arg})
            state.trigger_update()
            await event.edit(f"✅ <i>Đã kết nối Last.fm:</i> <b>{escape(arg)}</b> (Đang kiểm tra nhạc...)", parse_mode="html")

        elif cmd == "music":
            if state.current_music:
                await event.edit(f"🎧 <b>ĐANG NGHE:</b> {escape(state.current_music)}\n• <b>Bài:</b> <code>{escape(state.music_track)}</code>\n• <b>Ca sĩ:</b> <code>{escape(state.music_artist)}</code>\n• <b>Tổng scrobbles:</b> <code>{escape(state.music_scrobbles)}</code>", parse_mode="html")
            else:
                lastfm_user = state.config.get("LASTFM_USERNAME")
                if not lastfm_user:
                    await event.edit("⚠️ <i>Chưa cấu hình Last.fm! Gõ</i> <code>.lastfm &lt;username&gt;</code> <i>để kết nối.</i>", parse_mode="html")
                else:
                    await event.edit(f"🎵 <i>Không có bài hát nào đang phát trên tài khoản Last.fm:</i> <code>{escape(lastfm_user)}</code>", parse_mode="html")

        elif cmd == "city":
            if not arg:
                await event.edit("⚠️ <i>Vui lòng nhập thành phố mới. Ví dụ:</i> <code>.city Ha Noi</code>", parse_mode="html")
                return
            state.update_config({"CITY": arg})
            state.trigger_update()
            await event.edit(f"✅ <i>Đã đổi thành phố thành:</i> <b>{escape(arg)}</b> (Đang cập nhật...)", parse_mode="html")

        elif cmd == "pause":
            state.is_paused = True
            await event.edit("⏸️ <i>Đã tạm dừng tự động cập nhật profile!</i>", parse_mode="html")

        elif cmd == "resume":
            state.is_paused = False
            state.trigger_update()
            await event.edit("▶️ <i>Đã tiếp tục tự động cập nhật profile!</i>", parse_mode="html")

    @client.on(events.NewMessage(incoming=True))
    async def afk_incoming_handler(event):
        await presence.incoming(
            event, state.account_id, state.config.get("BASE_NAME", ""), state.config.get("LANGUAGE", "vi"),
        )

# ============================================================
# BỘ XỬ LÝ LỆNH & SỰ KIỆN HELPER BOT (BOTFATHER)
# ============================================================

def register_bot_handlers(bot_client: TelegramClient):
    """Đăng ký toàn bộ xử lý tin nhắn và nút bấm cho Helper Bot"""
    panels = HelperPanels(get_home_keyboard)

    def on(builder):
        def register(handler):
            @wraps(handler)
            async def dispatch(event):
                session = user_sessions.get(event.sender_id)
                if is_admin(event.sender_id) and getattr(event, "is_private", True):
                    if getattr(builder, "pattern", None) and getattr(event, "data", None) is None:
                        command = re.match(r"^/(\w+)", getattr(event, "raw_text", ""))
                        if command:
                            chat_log.emit("command", {"command": "/" + command[1]})
                    input_panel = session.get("_panel") if session else None
                    event = panels.wrap(event, panel=input_panel if getattr(event, "data", None) is None else None)
                try:
                    return await handler(event)
                except Exception as exc:
                    chat_log.emit("error", {"action": handler.__name__, "error": type(exc).__name__})
                    raise
            return bot_client.on(builder)(dispatch)
        return register

    @bot_client.on(events.NewMessage)
    @bot_client.on(events.CallbackQuery)
    async def private_chat_only(event):
        log_button = (getattr(event, "data", None) or b"").startswith(b"logcfg:")
        if (not event.is_private and not log_button) or state.is_resetting:
            raise events.StopPropagation

    @bot_client.on(events.CallbackQuery(pattern=rb"^logcfg:"))
    async def log_settings_callback(event):
        await chat_log.button(event, state)
        raise events.StopPropagation

    @bot_client.on(events.InlineQuery(pattern=r"^tgname_log "))
    async def log_settings_inline(event):
        await chat_log.inline(event, state)

    @on(events.NewMessage(pattern=r"^/cancel(?:@\w+)?\s*$"))
    async def cancel_cmd(event):
        if not is_admin(event.sender_id) or not getattr(event, "is_private", True) or state.is_resetting: return
        file_transfers.cancel(event.sender_id, getattr(event, "chat_id", event.sender_id))
        speed_tests.cancel(event.sender_id, getattr(event, "chat_id", event.sender_id))
        await cancel_user_dialog(event.sender_id)
        await event.reply("❌ <b>Đã hủy thao tác hiện tại!</b>", parse_mode="html", buttons=get_main_keyboard())

    @on(events.NewMessage(pattern=r"^/(?:start|home)(?:@\w+)?(?:\s+\S+)?\s*$"))
    async def start_cmd(event):
        if not is_admin(event.sender_id):
            await event.reply("⛔ <b>Bạn không có quyền sử dụng bot này!</b>", parse_mode="html")
            return
        await cancel_user_dialog(event.sender_id)
        lang = state.config.get("LANGUAGE", "vi")
        await register_helper_commands(bot_client, event.sender_id, lang)
        if not state.config.get("SESSION_STRING") and not engine.is_running:
            await event.reply(format_setup_guide(lang), parse_mode="html", buttons=get_setup_keyboard(lang))
        else:
            await event.reply(format_dashboard(lang), parse_mode="html", buttons=get_main_keyboard(lang))

        async def send_completed(text, parse_mode="html"):
            await bot_client.send_message(event.sender_id, text, parse_mode=parse_mode)
        await notify_update_completed(send_completed, event.sender_id, lang)

    @on(events.NewMessage(pattern=r"^/setup(?:@\w+)?\s*$"))
    async def setup_cmd(event):
        if not is_admin(event.sender_id): return
        await cancel_user_dialog(event.sender_id)
        lang = state.config.get("LANGUAGE", "vi")
        await event.reply(format_setup_guide(lang), parse_mode="html", buttons=get_setup_keyboard(lang))

    @on(events.NewMessage(pattern=r"^/reset(?:@\w+)?\s*$"))
    async def reset_cmd(event):
        if not is_admin(event.sender_id) or not event.is_private: return
        await offer_reset(event)

    @on(events.NewMessage(pattern=r"^/settings(?:@\w+)?\s*$"))
    async def settings_cmd(event):
        if not is_admin(event.sender_id): return
        await cancel_user_dialog(event.sender_id)
        lang = state.config.get("LANGUAGE", "vi")
        await event.reply(format_settings_text(lang), parse_mode="html", buttons=get_settings_keyboard(lang))

    @on(events.NewMessage(pattern=r"^/(?:lang|language)(?:@\w+)?(?:\s+(.*))?$"))
    async def lang_cmd(event):
        if not is_admin(event.sender_id): return
        arg = (event.pattern_match.group(1) or "").strip().lower()
        if arg in ("en", "english", "anh"):
            state.update_config({"LANGUAGE": "en"})
            state.trigger_update()
            await register_helper_commands(bot_client, event.sender_id, "en")
            await event.reply(get_text("lang_switched", "en"), parse_mode="html", buttons=get_main_keyboard("en"))
        elif arg in ("vi", "vietnamese", "viet", "tiengviet"):
            state.update_config({"LANGUAGE": "vi"})
            state.trigger_update()
            await register_helper_commands(bot_client, event.sender_id, "vi")
            await event.reply(get_text("lang_switched", "vi"), parse_mode="html", buttons=get_main_keyboard("vi"))
        else:
            lang = state.config.get("LANGUAGE", "vi")
            await event.reply(get_text("choose_language", lang), parse_mode="html", buttons=get_language_keyboard(lang))

    @on(events.NewMessage(pattern=r"^/help(?:@\w+)?\s*$"))
    async def help_cmd(event):
        if not is_admin(event.sender_id): return
        lang = state.config.get("LANGUAGE", "vi")
        msg = format_help(lang, helper=True)
        await event.reply(msg, parse_mode="html", buttons=get_main_keyboard(lang))

    @on(events.NewMessage(pattern=r"^/login(?:@\w+)?\s*$"))
    async def login_cmd(event):
        if not is_admin(event.sender_id): return
        await cancel_user_dialog(event.sender_id)
        begin_user_dialog(event, "login_wait_phone")
        msg = (
            "📱 <b>ĐĂNG NHẬP TELEGRAM USERBOT</b>\n"
            "━━━━━━━━━━━━━━━━━━━━━━━━━━━━\n"
            "Vui lòng nhập <b>Số điện thoại</b> tài khoản Telegram của bạn:\n"
            "<i>(Bắt buộc có dấu '+' và mã quốc gia, ví dụ: <code>+84912345678</code>)</i>"
        )
        await event.reply(msg, parse_mode="html", buttons=get_cancel_keyboard())

    @on(events.NewMessage(pattern=r"^/status(?:@\w+)?\s*$"))
    async def status_cmd(event):
        if not is_admin(event.sender_id): return
        await event.reply(format_dashboard(), parse_mode="html", buttons=get_main_keyboard())

    @on(events.NewMessage(pattern=r"^/update(?:@\w+)?\s*$"))
    async def update_cmd(event):
        if not is_admin(event.sender_id): return
        state.trigger_update()
        await event.reply("🔄 <b>Đã gửi lệnh cập nhật profile!</b>", parse_mode="html", buttons=get_main_keyboard())

    @on(events.NewMessage(pattern=r"^/updatecheck(?:@\w+)?\s*$"))
    async def updatecheck_cmd(event):
        if not is_admin(event.sender_id): return
        lang = state.config.get("LANGUAGE", "vi")
        message = await event.reply(get_text("self_update_checking", lang), parse_mode="html")
        await handle_updatecheck(message)

    @bot_client.on(events.NewMessage(pattern=r"^/shell(?:@\w+)?(?:\s+([\s\S]+))?\s*$"))
    async def shell_cmd(event):
        if not is_admin(event.sender_id) or not event.is_private or state.is_resetting: return
        lang = state.config.get("LANGUAGE", "vi")
        command = (event.pattern_match.group(1) or "").strip()
        chat_log.emit("command", {"command": "/shell"})
        async def reply_result(text, parse_mode="html"):
            await event.reply(text, parse_mode=parse_mode, silent=True)
        await run_shell_message(command, reply_result, lang, runner=shell_runner, secret_values=config_secrets(state.config))

    @on(events.NewMessage(pattern=r"^/(afk|on|ping)(?:@\w+)?(?:\s+([\s\S]+))?\s*$"))
    async def presence_cmd(event):
        if not is_admin(event.sender_id): return
        cmd = event.pattern_match.group(1)
        arg = (event.pattern_match.group(2) or "").strip()
        lang = state.config.get("LANGUAGE", "vi")
        if cmd == "ping":
            await ping_message(arg, event.edit, lang)
        elif cmd == "on":
            presence.disable()
            await event.reply(get_text("afk_disabled", lang), parse_mode="html")
        elif not engine.is_running:
            await event.reply(get_text("afk_login_required", lang), parse_mode="html")
        else:
            try:
                delete_after, reason = parse_afk_args(arg)
            except ValueError:
                await event.reply(get_text("afk_usage", lang), parse_mode="html")
                return
            presence.enable(reason, delete_after=delete_after)
            await event.reply(presence.notice(lang), parse_mode="html")

    @on(events.NewMessage(pattern=r"^/(whois)(?:@\w+)?(?:\s+([\s\S]+))?\s*$"))
    async def lookup_cmd(event):
        if not is_admin(event.sender_id) or not event.is_private or state.is_resetting: return
        await lookup_message(
            event.pattern_match.group(1), (event.pattern_match.group(2) or "").strip(),
            event.edit, state.config.get("LANGUAGE", "vi"),
        )

    @on(events.NewMessage(pattern=r"^/(?:speedtest|speetest|speed|sp)(?:@\w+)?\s*$"))
    async def speedtest_cmd(event):
        if not is_admin(event.sender_id) or not event.is_private or state.is_resetting: return
        await speed_tests.run(event.edit, owner_id=event.sender_id, chat_id=event.chat_id, lang=state.config.get("LANGUAGE", "vi"), secret_values=config_secrets(state.config))

    @on(events.NewMessage(pattern=r"^/l(?:@\w+)?(?:\s+([\s\S]+))?\s*$"))
    async def link_transfer_cmd(event):
        if not is_admin(event.sender_id) or not event.is_private or state.is_resetting: return
        await handle_link_transfer(event, bot_client, (event.pattern_match.group(1) or "").strip(), state.config.get("LANGUAGE", "vi"))

    @on(events.NewMessage(pattern=r"^/(updaterandom|lsrandom|rmrandom)(?:@\w+)?(?:\s+([\s\S]+))?$"))
    async def random_cmd(event):
        if not is_admin(event.sender_id): return
        cmd = event.pattern_match.group(1)
        arg = (event.pattern_match.group(2) or "").strip()
        lang = state.config.get("LANGUAGE", "vi")
        await handle_random_command(event, cmd, arg, lang, helper=True)

    @on(events.NewMessage(pattern=r"^/preview(?:@\w+)?\s*$"))
    async def preview_cmd(event):
        if not is_admin(event.sender_id): return
        lang = state.config.get("LANGUAGE", "vi")
        await event.reply(format_profile_preview(lang), parse_mode="html", buttons=get_main_keyboard(lang))

    @on(events.NewMessage(pattern=r"^/previewbio(?:@\w+)?$"))
    async def previewbio_cmd(event):
        if not is_admin(event.sender_id): return
        lang = state.config.get("LANGUAGE", "vi")
        await event.reply(format_bio_preview_card(lang), parse_mode="html", buttons=get_main_keyboard(lang))

    @on(events.NewMessage(pattern=r"^/weather(?:@\w+)?$"))
    async def weather_cmd(event):
        if not is_admin(event.sender_id): return
        lang = state.config.get("LANGUAGE", "vi")
        await event.reply(format_weather_card(lang), parse_mode="html", buttons=get_main_keyboard(lang))

    @on(events.NewMessage(pattern=r"^/(?:setname|basename|name)(?:@\w+)?(?:\s+([\s\S]+))?$"))
    async def setname_cmd(event):
        if not is_admin(event.sender_id): return
        val = (event.pattern_match.group(1) or "").strip()
        lang = state.config.get("LANGUAGE", "vi")
        if not val:
            begin_user_dialog(event, "input_name")
            curr = state.config.get("BASE_NAME", "tên")
            if lang == "en":
                prompt = (
                    f"✏️ <b>CHANGE FIXED NAME (BASE_NAME)</b>\n"
                    f"Current: <code>{escape(curr)}</code>\n\n"
                    f"👉 <b>Please enter your new name (e.g. <code>HzzMonet</code>):</b>"
                )
            else:
                prompt = (
                    f"✏️ <b>ĐỔI TÊN CỐ ĐỊNH (BASE_NAME)</b>\n"
                    f"Tên hiện tại: <code>{escape(curr)}</code>\n\n"
                    f"👉 <b>Vui lòng gửi tên mới của bạn (Ví dụ: <code>HzzMonet</code>):</b>"
                )
            await event.reply(prompt, parse_mode="html", buttons=get_cancel_keyboard(lang))
            return
        state.update_config({"BASE_NAME": val})
        state.trigger_update()
        p_name, _ = generate_preview()
        if lang == "en":
            resp_msg = (
                f"✅ <b>Changed BASE_NAME to:</b> <code>{escape(val)}</code>\n"
                f"• <b>New display name:</b> <code>{escape(p_name)}</code> ({units(p_name)}/64)\n\n"
                f"<i>Telegram Profile is updating...</i>"
            )
        else:
            resp_msg = (
                f"✅ <b>Đã đổi BASE_NAME thành:</b> <code>{escape(val)}</code>\n"
                f"• <b>Tên hiển thị mới:</b> <code>{escape(p_name)}</code> ({units(p_name)}/64 ký tự)\n\n"
                f"<i>Profile Telegram đang được cập nhật...</i>"
            )
        await event.reply(resp_msg, parse_mode="html", buttons=get_main_keyboard(lang))

    @on(events.NewMessage(pattern=r"^/(?:set)?nameformat(?:@\w+)?(?:\s+([\s\S]+))?$"))
    async def nameformat_cmd(event):
        if not is_admin(event.sender_id): return
        val = (event.pattern_match.group(1) or "").strip()
        lang = state.config.get("LANGUAGE", "vi")
        if not val:
            begin_user_dialog(event, "input_fmt_name")
            if lang == "en":
                prompt = (
                    "🎨 <b>CUSTOMIZE NAME FORMAT (NAME_FORMAT)</b>\n\n"
                    "Examples:\n"
                    "• <code>{base_name} | HH:mm - DD/MM/YYYY</code>\n"
                    "• <code>HzzMonet | HH:mm - DD/MM/YYYY</code>\n"
                    "• <code>{base_name} | {thu}, DD/MM/YYYY - HH:mm</code>\n\n"
                    "👉 <b>Please send your custom name format:</b>"
                )
            else:
                prompt = (
                    "🎨 <b>CÀI ĐẶT ĐỊNH DẠNG TÊN (NAME_FORMAT)</b>\n\n"
                    "Ví dụ mẫu:\n"
                    "• <code>{base_name} | HH:mm - DD/MM/YYYY</code>\n"
                    "• <code>HzzMonet | HH:mm - DD/MM/YYYY</code>\n"
                    "• <code>{base_name} | {thu}, DD/MM/YYYY - HH:mm</code>\n\n"
                    "👉 <b>Vui lòng gửi mẫu định dạng mới của bạn:</b>"
                )
            await event.reply(prompt, parse_mode="html", buttons=get_cancel_keyboard(lang))
            return
        state.update_config({"NAME_FORMAT": val})
        state.trigger_update()
        p_name, _ = generate_preview()
        if lang == "en":
            resp_msg = (
                f"✅ <b>Updated Name format!</b>\n\n"
                f"• <b>Format:</b> <code>{escape(val)}</code>\n"
                f"• <b>Preview Name:</b> <code>{escape(p_name)}</code> ({units(p_name)}/64)\n\n"
                f"<i>Telegram Profile is updating...</i>"
            )
        else:
            resp_msg = (
                f"✅ <b>Đã cập nhật định dạng tên!</b>\n\n"
                f"• <b>Mẫu:</b> <code>{escape(val)}</code>\n"
                f"• <b>Tên hiển thị mới:</b> <code>{escape(p_name)}</code> ({units(p_name)}/64 ký tự)\n\n"
                f"<i>Profile Telegram đang được cập nhật...</i>"
            )
        await event.reply(resp_msg, parse_mode="html", buttons=get_main_keyboard(lang))

    @on(events.NewMessage(pattern=r"^/(?:setbioformat|bioformat|setbio|bio)(?:@\w+)?(?:\s+([\s\S]+))?$"))
    async def bioformat_cmd(event):
        if not is_admin(event.sender_id): return
        val = (event.pattern_match.group(1) or "").strip()
        cmd_word = event.raw_text.split()[0].lower().split("@")[0]
        lang = state.config.get("LANGUAGE", "vi")

        # Gõ /bio không có tham số -> Xem trước thẻ Bio
        if not val and cmd_word == "/bio":
            await event.reply(format_bio_preview_card(lang), parse_mode="html", buttons=get_main_keyboard(lang))
            return

        if not val:
            begin_user_dialog(event, "input_fmt_bio")
            if lang == "en":
                msg = (
                    "📝 <b>ENTER NEW BIO FORMAT (BIO_FORMAT)</b>\n\n"
                    "Examples:\n"
                    "• <code>{weather} ⏰ HH:mm</code>\n"
                    "• <code>📍 {city} | ⏰ HH:mm</code>\n"
                    "• <code>{music_or_weather} ⏰ HH:mm</code>\n\n"
                    "👉 <b>Please send your custom bio format:</b>"
                )
            else:
                msg = (
                    "📝 <b>CÀI ĐẶT ĐỊNH DẠNG TIỂU SỬ (BIO_FORMAT)</b>\n\n"
                    "Ví dụ mẫu:\n"
                    "• <code>{weather} ⏰ HH:mm</code>\n"
                    "• <code>📍 {city} | ⏰ HH:mm - DD/MM</code>\n"
                    "• <code>{music_or_weather} ⏰ HH:mm</code>\n\n"
                    "👉 <b>Vui lòng gửi mẫu bio mới của bạn:</b>"
                )
            await event.reply(msg, parse_mode="html", buttons=get_cancel_keyboard(lang))
            return
        state.update_config({"BIO_FORMAT": val})
        state.trigger_update()
        _, p_bio = generate_preview()
        if lang == "en":
            resp_msg = (
                f"✅ <b>Updated Bio format!</b>\n\n"
                f"• <b>Format:</b> <code>{escape(val)}</code>\n"
                f"• <b>Preview Bio:</b> <code>{escape(p_bio)}</code> ({units(p_bio)}/70)\n\n"
                f"<i>Telegram Profile is updating...</i>"
            )
        else:
            resp_msg = (
                f"✅ <b>Đã cập nhật định dạng Bio!</b>\n\n"
                f"• <b>Mẫu:</b> <code>{escape(val)}</code>\n"
                f"• <b>Bio hiển thị mới:</b> <code>{escape(p_bio)}</code> ({units(p_bio)}/70 ký tự)\n\n"
                f"<i>Profile Telegram đang được cập nhật...</i>"
            )
        await event.reply(resp_msg, parse_mode="html", buttons=get_main_keyboard(lang))

    @on(events.NewMessage(pattern=r"^/setcity(?:@\w+)?(?:\s+(.*))?$"))
    async def setcity_cmd(event):
        if not is_admin(event.sender_id): return
        val = (event.pattern_match.group(1) or "").strip()
        if not val:
            begin_user_dialog(event, "input_city")
            await event.reply("📍 <b>Vui lòng gửi tên Tỉnh/Thành phố mới:</b>\n<i>(Ví dụ: Hanoi, Ho Chi Minh, Da Nang, Bac Ninh)</i>", parse_mode="html", buttons=get_cancel_keyboard())
            return
        state.update_config({"CITY": val})
        state.trigger_update()
        await event.reply(f"✅ Đã đổi <b>Thành phố</b> thành: <code>{escape(val)}</code>", parse_mode="html", buttons=get_main_keyboard())

    @on(events.NewMessage(pattern=r"^/pause(?:@\w+)?\s*$"))
    async def pause_cmd(event):
        if not is_admin(event.sender_id): return
        state.is_paused = True
        await event.reply("⏸️ <b>Đã tạm dừng tự động cập nhật profile!</b>", parse_mode="html", buttons=get_main_keyboard())

    @on(events.NewMessage(pattern=r"^/resume(?:@\w+)?\s*$"))
    async def resume_cmd(event):
        if not is_admin(event.sender_id): return
        state.is_paused = False
        state.trigger_update()
        await event.reply("▶️ <b>Đã tiếp tục tự động cập nhật profile!</b>", parse_mode="html", buttons=get_main_keyboard())

    @on(events.NewMessage(pattern=r"^/(?:set)?lastfm(?:@\w+)?(?:\s+(.*))?$"))
    async def lastfm_cmd(event):
        if not is_admin(event.sender_id): return
        val = (event.pattern_match.group(1) or "").strip()
        if not val:
            begin_user_dialog(event, "input_lastfm_user")
            curr = state.config.get("LASTFM_USERNAME") or "Chưa cấu hình"
            await event.reply(
                f"🎵 <b>CẤU HÌNH TÀI KHOẢN LAST.FM (NGHE NHẠC)</b>\n"
                f"• Tài khoản hiện tại: <code>{escape(curr)}</code>\n\n"
                f"👉 <b>Vui lòng gửi Username Last.fm của bạn (hoặc gõ '0' để tắt):</b>",
                parse_mode="html",
                buttons=get_cancel_keyboard()
            )
            return
        lastfm_u = "" if val.lower() in ("0", "none", "null", "tat", "tắt") else val
        state.update_config({"LASTFM_USERNAME": lastfm_u})
        state.trigger_update()
        if lastfm_u:
            ok, msg = test_lastfm_user_sync(lastfm_u, state.config.get("LASTFM_API_KEY"))
            res_icon = "✔" if ok else "⚠️"
            await event.reply(f"✅ Đã kết nối Last.fm: <code>{escape(lastfm_u)}</code>\n{res_icon} <i>{escape(msg)}</i>", parse_mode="html", buttons=get_main_keyboard())
        else:
            await event.reply("✅ Đã tắt liên kết Last.fm.", parse_mode="html", buttons=get_main_keyboard())

    @on(events.NewMessage(pattern=r"^/(?:music|nowplaying)(?:@\w+)?\s*$"))
    async def music_cmd(event):
        if not is_admin(event.sender_id): return
        lastfm_user = state.config.get("LASTFM_USERNAME")
        if not lastfm_user:
            await event.reply("⚠️ <i>Chưa cấu hình Last.fm! Dùng lệnh</i> <code>/lastfm &lt;username&gt;</code> <i>hoặc vào [⚙️ Cài đặt] để kết nối.</i>", parse_mode="html", buttons=get_main_keyboard())
            return
        if state.current_music:
            status_text = "Đang phát 🎧" if state.is_now_playing else "Bài gần nhất 🎵"
            msg = (
                f"🎵 <b>THÔNG TIN ÂM NHẠC (LAST.FM)</b>\n"
                f"━━━━━━━━━━━━━━━━━━━━━━━━━━━━\n"
                f"• <b>Trạng thái:</b> {status_text}\n"
                f"• <b>Bài hát:</b> <code>{escape(state.music_track)}</code>\n"
                f"• <b>Nghệ sĩ:</b> <code>{escape(state.music_artist)}</code>\n"
                f"• <b>Tài khoản:</b> <code>{escape(lastfm_user)}</code>\n"
                f"• <b>Tổng scrobbles:</b> <code>{escape(state.music_scrobbles)}</code>\n"
                f"• <b>Chuỗi hiển thị:</b> <code>{escape(state.current_music)}</code>\n"
            )
        else:
            msg = f"🎵 <i>Tài khoản Last.fm:</i> <code>{escape(lastfm_user)}</code>\n<i>Hiện chưa có bài hát nào đang phát hoặc chưa nhận được dữ liệu. Hãy nghe nhạc trên Spotify/Apple Music và kiểm tra lại!</i>"
        await event.reply(msg, parse_mode="html", buttons=get_main_keyboard())

    # ========================================================
    # XỬ LÝ NỘI DUNG NHẬP TỪ NGƯỜI DÙNG (CONVERSATIONAL INPUT)
    # ========================================================
    @on(events.NewMessage)
    async def user_input_handler(event):
        if not is_admin(event.sender_id): return
        action = user_sessions.get(event.sender_id, {}).get("action")
        sensitive = action in ("input_api_id", "input_api_hash", "input_weather_api", "input_lastfm_key", "login_wait_phone", "login_wait_code", "login_wait_password")
        # Lệnh điều hướng không phải dữ liệu API/OTP và không được xóa như dữ liệu nhập.
        if sensitive and event.raw_text.lstrip().startswith("/"):
            return
        try:
            await _user_input_handler_impl(event)
        finally:
            if sensitive:
                try:
                    await event.delete()
                except Exception:
                    pass

    async def _user_input_handler_impl(event):
        if not is_admin(event.sender_id): return

        sess = user_sessions.get(event.sender_id)
        if not sess: return

        action = sess.get("action")
        text = event.raw_text.strip()
        lang = state.config.get("LANGUAGE", "vi")

        # Lệnh có sẵn tham số (VD: "/setcity Hanoi") do handler lệnh xử lý; ở đây chỉ
        # đóng hội thoại để không lưu lặp lại và không nuốt lệnh thành dữ liệu nhập.
        # "/setname@Bot Bob" cũng là lệnh có tham số; bỏ hậu tố @bot trước khi so.
        command_text = re.sub(r"^(/\w+)@\w+", r"\1", text, count=1).lower()
        for pfx in DIALOG_PREFIXES.get(action, ()):
            if command_text.startswith(pfx) and command_text[len(pfx):].strip():
                user_sessions.pop(event.sender_id, None)
                return
        # Lệnh khác (gõ "/..." khi đang chờ nhập) cũng không phải dữ liệu nhập.
        if text.startswith("/"):
            return

        # 1. Đổi tên
        if action == "input_name":
            user_sessions.pop(event.sender_id, None)
            state.update_config({"BASE_NAME": text})
            state.trigger_update()
            p_name, _ = generate_preview()
            if lang == "en":
                ack = (
                    f"✅ <b>Updated BASE_NAME:</b> <code>{escape(text)}</code>\n"
                    f"• <b>Preview Name:</b> <code>{escape(p_name)}</code> ({units(p_name)}/64)\n\n"
                    f"<i>Telegram Profile is updating automatically...</i>"
                )
            else:
                ack = (
                    f"✅ <b>Đã cập nhật BASE_NAME:</b> <code>{escape(text)}</code>\n"
                    f"• <b>Tên xem trước:</b> <code>{escape(p_name)}</code> ({units(p_name)}/64 ký tự)\n\n"
                    f"<i>Profile Telegram đang được cập nhật tự động...</i>"
                )
            await event.reply(ack, parse_mode="html", buttons=get_settings_keyboard(lang))

        # 2. Đổi thành phố
        elif action == "input_city":
            user_sessions.pop(event.sender_id, None)
            state.update_config({"CITY": text})
            state.trigger_update()
            # Test thời tiết
            ok, msg = test_weather_api_sync(state.config.get("WEATHER_API"), text)
            extra = f"\n<i>{escape(msg)}</i>" if ok else f"\n⚠️ <i>{escape(msg)}</i>"
            ack = f"✅ Updated <b>City</b>: <code>{escape(text)}</code>{extra}" if lang == "en" else f"✅ Đã cập nhật <b>Thành phố</b>: <code>{escape(text)}</code>{extra}"
            await event.reply(ack, parse_mode="html", buttons=get_settings_keyboard(lang))

        # Đổi tài khoản Last.fm
        elif action == "input_lastfm_user":
            user_sessions.pop(event.sender_id, None)
            lastfm_u = "" if text.lower() in ("0", "none", "null", "tat", "tắt", "trong", "trống") else text
            state.update_config({"LASTFM_USERNAME": lastfm_u})
            state.trigger_update()
            if lastfm_u:
                ok, msg = test_lastfm_user_sync(lastfm_u, state.config.get("LASTFM_API_KEY"))
                res_icon = "✔" if ok else "⚠️"
                ack = f"✅ Connected Last.fm: <code>{escape(lastfm_u)}</code>\n{res_icon} <i>{escape(msg)}</i>" if lang == "en" else f"✅ Đã kết nối Last.fm: <code>{escape(lastfm_u)}</code>\n{res_icon} <i>{escape(msg)}</i>"
                await event.reply(ack, parse_mode="html", buttons=get_settings_keyboard(lang))
            else:
                ack = "✅ Disconnected Last.fm." if lang == "en" else "✅ Đã tắt liên kết Last.fm."
                await event.reply(ack, parse_mode="html", buttons=get_settings_keyboard(lang))

        elif action == "input_lastfm_key":
            value = "" if text.lower() in ("0", "none", "null") else text
            if value and not re.fullmatch(r"[0-9a-fA-F]{32}", value):
                await event.reply("⚠️ Last.fm API key cần 32 ký tự hex. Nhập lại, gửi 0 để xóa hoặc /cancel.")
                return
            state.update_config({"LASTFM_API_KEY": value})
            user_sessions.pop(event.sender_id, None)
            state.trigger_update()
            await event.reply("✅ Last.fm API key đã lưu (ẩn)." if value else "✅ Đã xóa Last.fm API key.", buttons=get_settings_keyboard(lang))

        elif action == "input_random_add":
            user_sessions.pop(event.sender_id, None)
            await handle_random_command(event, "updaterandom", text, lang, helper=True)
            panel, buttons = random_settings_panel(lang=lang)
            await event.reply(panel, parse_mode="html", buttons=buttons)

        # 3. Đổi API Key thời tiết
        elif action == "input_weather_api":
            user_sessions.pop(event.sender_id, None)
            api_key = "" if text.lower() in ("none", "null", "trong", "trống", "0") else text
            state.update_config({"WEATHER_API": api_key})
            state.trigger_update()
            ok, msg = test_weather_api_sync(api_key, state.config.get("CITY"))
            res_icon = "✔" if ok else "⚠️"
            ack = f"✅ Updated <b>WEATHER_API</b>!\n{res_icon} <i>{escape(msg)}</i>" if lang == "en" else f"✅ Đã cập nhật <b>WEATHER_API</b>!\n{res_icon} <i>{escape(msg)}</i>"
            await event.reply(ack, parse_mode="html", buttons=get_settings_keyboard(lang))

        # 4. Đổi Múi giờ tùy chỉnh
        elif action == "input_tz_custom":
            user_sessions.pop(event.sender_id, None)
            state.update_config({"TIMEZONE": text})
            state.trigger_update()
            ack = f"✅ Updated <b>TIMEZONE</b>: <code>{escape(text)}</code>" if lang == "en" else f"✅ Đã cập nhật <b>TIMEZONE</b>: <code>{escape(text)}</code>"
            await event.reply(ack, parse_mode="html", buttons=get_settings_keyboard(lang))

        # 5. Đổi API_ID & HASH
        elif action == "input_api_id":
            if not re.fullmatch(r"[1-9][0-9]{0,9}", text) or int(text) > 2147483647:
                warn = "⚠️ <b>API_ID must be digits.</b> Please re-enter (or /cancel):" if lang == "en" else "⚠️ <b>API_ID phải là chữ số.</b> Vui lòng nhập lại (hoặc /cancel):"
                await event.reply(warn, parse_mode="html")
                return
            sess["api_id"] = text
            sess["action"] = "input_api_hash"
            prompt = "🔑 <b>Step 2/2:</b> Enter your own <b>API_HASH</b> from my.telegram.org/apps:" if lang == "en" else "🔑 <b>Bước 2/2:</b> Nhập <b>API_HASH</b> riêng từ my.telegram.org/apps:"
            await event.reply(prompt, parse_mode="html", buttons=get_cancel_keyboard(lang))

        elif action == "input_api_hash":
            if not re.fullmatch(r"[0-9a-fA-F]{32}", text):
                await event.reply("⚠️ API_HASH cần đúng 32 ký tự hex từ my.telegram.org/apps. Nhập lại hoặc /cancel.", parse_mode="html")
                return
            api_id = sess.get("api_id")
            user_sessions.pop(event.sender_id, None)
            state.update_config({"API_ID": api_id, "API_HASH": text})
            ack = "✅ Saved <b>API_ID</b> and <b>API_HASH</b> (hidden)." if lang == "en" else "✅ Đã lưu <b>API_ID</b> và <b>API_HASH</b> (ẩn)."
            await event.reply(ack, parse_mode="html", buttons=get_settings_keyboard(lang))

        # 6. Sửa định dạng Format
        elif action == "input_fmt_name":
            user_sessions.pop(event.sender_id, None)
            state.update_config({"NAME_FORMAT": text})
            state.trigger_update()
            p_name, _ = generate_preview()
            if lang == "en":
                ack = (
                    f"✅ <b>Saved NAME_FORMAT:</b> <code>{escape(text)}</code>\n"
                    f"• <b>Preview Name:</b> <code>{escape(p_name)}</code> ({units(p_name)}/64)\n\n"
                    f"<i>Telegram Profile is updating automatically...</i>"
                )
            else:
                ack = (
                    f"✅ <b>Đã lưu NAME_FORMAT:</b> <code>{escape(text)}</code>\n"
                    f"• <b>Tên xem trước:</b> <code>{escape(p_name)}</code> ({units(p_name)}/64 ký tự)\n\n"
                    f"<i>Profile Telegram đang được cập nhật tự động...</i>"
                )
            await event.reply(ack, parse_mode="html", buttons=get_format_keyboard(lang))

        elif action == "input_fmt_bio":
            user_sessions.pop(event.sender_id, None)
            state.update_config({"BIO_FORMAT": text})
            state.trigger_update()
            _, p_bio = generate_preview()
            if lang == "en":
                ack = (
                    f"✅ <b>Saved BIO_FORMAT:</b> <code>{escape(text)}</code>\n"
                    f"• <b>Preview Bio:</b> <code>{escape(p_bio)}</code> ({units(p_bio)}/70)\n\n"
                    f"<i>Telegram Profile is updating automatically...</i>"
                )
            else:
                ack = (
                    f"✅ <b>Đã lưu BIO_FORMAT:</b> <code>{escape(text)}</code>\n"
                    f"• <b>Bio xem trước:</b> <code>{escape(p_bio)}</code> ({units(p_bio)}/70 ký tự)\n\n"
                    f"<i>Profile Telegram đang được cập nhật tự động...</i>"
                )
            await event.reply(ack, parse_mode="html", buttons=get_format_keyboard(lang))

        # 7. QUY TRÌNH ĐĂNG NHẬP TELEGRAM (LOGIN WIZARD)
        elif action == "login_wait_phone":
            phone = text.replace(" ", "").replace("-", "")
            if not phone.startswith("+"):
                await event.reply("⚠️ <b>Số điện thoại phải kèm dấu '+' và mã quốc gia</b> (Ví dụ: <code>+84912345678</code>). Vui lòng nhập lại:", parse_mode="html", buttons=get_cancel_keyboard())
                return

            msg_wait = await event.reply("⏳ <i>Đang kết nối tới máy chủ Telegram và gửi mã OTP...</i>", parse_mode="html")

            raw_api_id = state.config.get("API_ID", "")
            api_id = int(raw_api_id) if raw_api_id.isdigit() else 0
            api_hash = state.config.get("API_HASH", "")

            try:
                temp_client = TelegramClient(StringSession(), api_id, api_hash)
                sess["temp_client"] = temp_client
                await temp_client.connect()
                send_result = await temp_client.send_code_request(phone)

                sess["phone"] = phone
                sess["phone_code_hash"] = send_result.phone_code_hash
                sess["action"] = "login_wait_code"

                await msg_wait.delete()
                await event.reply(
                    f"📩 <b>Mã xác nhận (OTP) đã được gửi tới ứng dụng Telegram của số {escape(phone)}!</b>\n\n"
                    f"👉 <b>Vui lòng nhập mã OTP vào đây:</b>\n"
                    f"<i>(Nếu mã có định dạng 12345, bạn có thể gõ 12345 hoặc 1 2 3 4 5)</i>",
                    parse_mode="html",
                    buttons=get_cancel_keyboard()
                )
            except Exception as e:
                await cancel_user_dialog(event.sender_id)
                await msg_wait.delete()
                await event.reply(f"❌ <b>Không thể gửi mã OTP:</b> {type(e).__name__}\n\nVui lòng thử lại sau.", parse_mode="html", buttons=get_settings_keyboard())

        elif action == "login_wait_code":
            otp_code = text.replace(" ", "").replace("-", "")
            temp_client = sess.get("temp_client")
            phone = sess.get("phone")
            phone_code_hash = sess.get("phone_code_hash")

            msg_verifying = await event.reply("⏳ <i>Đang xác minh mã OTP...</i>", parse_mode="html")

            try:
                await temp_client.sign_in(phone=phone, code=otp_code, phone_code_hash=phone_code_hash)
                # Đăng nhập thành công (Không có 2FA)
                session_string = temp_client.session.save()
                me = await temp_client.get_me()
                await temp_client.disconnect()
                user_sessions.pop(event.sender_id, None)

                # Lưu vào .env
                state.update_config({"SESSION_STRING": session_string})
                await msg_verifying.delete()

                success_msg = (
                    f"🎉 <b>ĐĂNG NHẬP THÀNH CÔNG!</b>\n"
                    f"━━━━━━━━━━━━━━━━━━━━━━━━━━━━\n"
                    f"• <b>Tên tài khoản:</b> {escape(me.first_name or '')} {escape(me.last_name or '')}\n"
                    f"• <b>Username:</b> @{escape(me.username) if me.username else 'Không có'}\n"
                    f"• <b>ID:</b> <code>{me.id}</code>\n\n"
                    f"✔ Đã tự động lưu <b>SESSION_STRING</b> vào file <code>.env</code>!\n"
                    f"Bot sẽ tự chạy cập nhật profile; bạn có thể dùng <b>/setup</b> để chọn tên, múi giờ và định dạng."
                )
                await event.reply(success_msg, parse_mode="html", buttons=get_main_keyboard())

                # Tự động kích hoạt updater nếu chưa chạy
                if not engine.is_running:
                    await engine.start()

            except SessionPasswordNeededError:
                # Cần mật khẩu 2 bước (2FA)
                sess["action"] = "login_wait_password"
                await msg_verifying.delete()
                await event.reply(
                    "🔐 <b>Tài khoản của bạn đã kích hoạt bảo mật 2 lớp (2FA)!</b>\n\n"
                    "👉 <b>Vui lòng gửi mật khẩu 2FA của bạn vào đây:</b>",
                    parse_mode="html",
                    buttons=get_cancel_keyboard()
                )
            except (PhoneCodeInvalidError, PhoneCodeExpiredError) as e:
                await msg_verifying.delete()
                await event.reply(f"⚠️ <b>Mã OTP không chính xác hoặc đã hết hạn ({type(e).__name__})!</b>\nVui lòng nhập lại mã hoặc hủy để xin mã mới:", parse_mode="html", buttons=get_cancel_keyboard())
            except Exception as e:
                user_sessions.pop(event.sender_id, None)
                if temp_client and temp_client.is_connected():
                    await temp_client.disconnect()
                await msg_verifying.delete()
                await event.reply(f"❌ <b>Lỗi đăng nhập:</b> {type(e).__name__}", parse_mode="html", buttons=get_settings_keyboard())

        elif action == "login_wait_password":
            temp_client = sess.get("temp_client")
            password = text
            msg_pwd = await event.reply("⏳ <i>Đang kiểm tra mật khẩu 2FA...</i>", parse_mode="html")

            try:
                await temp_client.sign_in(password=password)
                session_string = temp_client.session.save()
                me = await temp_client.get_me()
                await temp_client.disconnect()
                user_sessions.pop(event.sender_id, None)

                # Lưu vào .env
                state.update_config({"SESSION_STRING": session_string})
                await msg_pwd.delete()

                success_msg = (
                    f"🎉 <b>ĐĂNG NHẬP 2FA THÀNH CÔNG!</b>\n"
                    f"━━━━━━━━━━━━━━━━━━━━━━━━━━━━\n"
                    f"• <b>Tên tài khoản:</b> {escape(me.first_name or '')} {escape(me.last_name or '')}\n"
                    f"• <b>Username:</b> @{escape(me.username) if me.username else 'Không có'}\n"
                    f"• <b>ID:</b> <code>{me.id}</code>\n\n"
                    f"✔ Đã tự động lưu <b>SESSION_STRING</b> vào file <code>.env</code>!"
                )
                await event.reply(success_msg, parse_mode="html", buttons=get_main_keyboard())

                if not engine.is_running:
                    await engine.start()

            except Exception as e:
                await msg_pwd.delete()
                await event.reply(f"⚠️ <b>Chưa hoàn tất đăng nhập 2FA ({type(e).__name__})!</b>\nKiểm tra mật khẩu rồi thử lại (hoặc bấm Hủy bỏ):", parse_mode="html", buttons=get_cancel_keyboard())

    # ========================================================
    # XỬ LÝ NÚT BẤM (CALLBACK QUERIES)
    # ========================================================
    @on(events.CallbackQuery)
    async def callback_handler(event):
        try:
            await _callback_handler_impl(event)
        except MessageNotModifiedError:
            try:
                await event.answer("Nội dung đã ở trạng thái mới nhất!")
            except Exception:
                pass
        except Exception as e:
            print(f"[⚠️] Callback error: {e}")

    async def _callback_handler_impl(event):
        if not is_admin(event.sender_id):
            await event.answer("⛔ Bạn không có quyền truy cập!", alert=True)
            return

        data = event.data.decode("utf-8")
        lang = state.config.get("LANGUAGE", "vi")
        if data.startswith(("update_confirm:", "update_cancel:")):
            if not event.is_private or state.is_resetting: return
            await event.answer()
            action, token = data.split(":", 1)
            await handle_update_action(event, token, confirm=action == "update_confirm")
            return
        if data.startswith("panel_page:"):
            page = data.split(":", 1)[1]
            pages = event.panel.get("pages", [])
            if pages and page.isdigit():
                await event.show_pages(pages, int(page))
            await event.answer()
            return
        if data == "tool_ping":
            if not event.is_private or state.is_resetting: return
            await event.answer()
            await ping_message("", event.edit, lang)
            return
        if data == "updatecheck":
            if not event.is_private or state.is_resetting: return
            await event.answer()
            message = await event.respond(get_text("self_update_checking", lang), parse_mode="html")
            await handle_updatecheck(message)
            return
        if data == "reset_request":
            await offer_reset(event)
            await event.answer()
            return
        if data == "toggle_autostart":
            if not event.is_private or state.is_resetting:
                return
            enabled, backend, message = autostart.toggle()
            await event.edit(format_settings_text(lang), parse_mode="html", buttons=get_settings_keyboard(lang))
            if enabled:
                await event.answer(get_text("autostart_on", lang, backend=backend, note=get_text(f"autostart_note_{backend}", lang)), alert=True)
            elif not message:
                await event.answer(get_text("autostart_off", lang), alert=True)
            else:
                await event.answer(get_text("autostart_failed", lang, error=message), alert=True)
            return
        if data.startswith("reset_confirm:"):
            if event.is_private:
                await confirm_reset(event, data.split(":", 1)[1])
            return
        if data.startswith("reset_cancel:"):
            reset_requests.consume(event.sender_id, data.split(":", 1)[1])
            await event.edit("Cancelled." if lang == "en" else "Đã hủy reset; cấu hình được giữ nguyên.", buttons=get_settings_keyboard(lang))
            await event.answer()
            return
        if data in ("bootstrap_vi", "bootstrap_en"):
            # Nút ngôn ngữ ở màn cài đặt API cũ vẫn bấm được sau khi bot chuyển
            # sang Helper; trước đây bị gộp thành menu_setup nên đổi ngôn ngữ mất.
            lang = data.rsplit("_", 1)[1]
            state.update_config({"LANGUAGE": lang})
            state.trigger_update()
            await register_helper_commands(bot_client, event.sender_id, lang)
        if data.startswith("bootstrap_"):
            data = "menu_setup"
        if data.startswith(("setup_", "menu_")) or data == "main_menu":
            await cancel_user_dialog(event.sender_id)

        if data.startswith("menu_random"):
            page = data.split(":", 1)[1] if ":" in data else "0"
            panel, buttons = random_settings_panel(int(page) if page.isdigit() else 0, lang)
            await event.edit(panel, parse_mode="html", buttons=buttons)
            await event.answer()
            return
        if data == "setup_random_add":
            begin_user_dialog(event, "input_random_add")
            await event.respond("🎲 Gửi nội dung random muốn thêm (mỗi dòng một mục), hoặc /cancel:", buttons=get_cancel_keyboard(lang))
            await event.answer()
            return
        if data == "setup_lastfm_key":
            begin_user_dialog(event, "input_lastfm_key")
            await event.respond("🔑 Gửi Last.fm API key riêng (32 ký tự hex), 0 để xóa hoặc /cancel. Tin nhắn chứa key sẽ được cố xóa sau khi xử lý.", buttons=get_cancel_keyboard(lang))
            await event.answer()
            return
        if data.startswith("random_remove:"):
            uid = data.split(":", 1)[1]
            entry = next((entry for entry in random_names.entries() if entry.uid == uid), None)
            if entry is None:
                await event.answer("Không tìm thấy mục này.", alert=True)
                return
            await event.edit(f"🗑 Xóa <code>{escape(entry.text[:160])}</code>?", parse_mode="html", buttons=[
                [Button.inline("✅ Xóa", data=f"random_confirm_remove:{uid}"), Button.inline("❌ Hủy", data="menu_random")],
            ])
            await event.answer()
            return
        if data.startswith("random_confirm_remove:"):
            removed = random_names.remove(data.split(":", 1)[1])
            if removed:
                state.trigger_update()
            panel, buttons = random_settings_panel(lang=lang)
            await event.edit(panel, parse_mode="html", buttons=buttons)
            await event.answer("Đã xóa." if removed else "Mục này không còn tồn tại.")
            return

        # 1. Hủy thao tác
        if data == "cancel_action":
            sess = user_sessions.pop(event.sender_id, None)
            if sess and "temp_client" in sess:
                try:
                    await sess["temp_client"].disconnect()
                except Exception:
                    pass
            await event.edit(format_dashboard(lang), parse_mode="html", buttons=get_main_keyboard(lang))
            await event.answer("Cancelled." if lang == "en" else "Đã hủy thao tác.")

        # 2. Điều hướng Menu
        elif data == "menu_setup":
            await event.edit(format_setup_guide(lang), parse_mode="html", buttons=get_setup_keyboard(lang))
            await event.answer()

        elif data == "main_menu":
            user_sessions.pop(event.sender_id, None)
            await event.edit(format_dashboard(lang), parse_mode="html", buttons=get_main_keyboard(lang))
            await event.answer()

        elif data == "menu_settings":
            user_sessions.pop(event.sender_id, None)
            await event.edit(format_settings_text(lang), parse_mode="html", buttons=get_settings_keyboard(lang))
            await event.answer()

        # 2b. Menu Ngôn ngữ (Language Menu)
        elif data == "menu_language":
            user_sessions.pop(event.sender_id, None)
            await event.edit(get_text("choose_language", lang), parse_mode="html", buttons=get_language_keyboard(lang))
            await event.answer()

        elif data == "set_lang_vi":
            state.update_config({"LANGUAGE": "vi"})
            state.trigger_update()
            await register_helper_commands(bot_client, event.sender_id, "vi")
            await event.answer(get_text("lang_switched", "vi"), alert=True)
            await event.edit(format_dashboard("vi"), parse_mode="html", buttons=get_main_keyboard("vi"))

        elif data == "set_lang_en":
            state.update_config({"LANGUAGE": "en"})
            state.trigger_update()
            await register_helper_commands(bot_client, event.sender_id, "en")
            await event.answer(get_text("lang_switched", "en"), alert=True)
            await event.edit(format_dashboard("en"), parse_mode="html", buttons=get_main_keyboard("en"))

        # 3. Làm mới trạng thái
        elif data == "status":
            await event.edit(format_dashboard(lang), parse_mode="html", buttons=get_main_keyboard(lang))
            await event.answer("Updated!" if lang == "en" else "Đã làm mới thông tin!")

        # 4. Cập nhật profile ngay lập tức
        elif data == "update_now":
            if not engine.is_running:
                stop_warn = "⚠️ Updater is stopped. Please click 'Start' first!" if lang == "en" else "⚠️ Updater đang dừng. Vui lòng bấm '▶️ Chạy Updater' trước!"
                await event.answer(stop_warn, alert=True)
                return
            state.trigger_update()
            await event.answer("Updating now..." if lang == "en" else "🔄 Đã kích hoạt cập nhật ngay...")
            await asyncio.sleep(1)
            await event.edit(format_dashboard(lang), parse_mode="html", buttons=get_main_keyboard(lang))

        # 5. Bật / Tắt Profile Engine
        elif data == "toggle_engine":
            if engine.is_running:
                await engine.stop()
                await event.answer("Profile Updater stopped." if lang == "en" else "⏹️ Đã dừng Profile Updater.")
            else:
                ok, msg = await engine.start()
                if ok:
                    await event.answer("Profile Updater started!" if lang == "en" else "▶️ Đã khởi chạy Profile Updater!")
                else:
                    await event.answer(f"⚠️ {msg}", alert=True)
            await event.edit(format_dashboard(lang), parse_mode="html", buttons=get_main_keyboard(lang))

        # 6. Tạm dừng / Tiếp tục
        elif data == "toggle_pause":
            state.is_paused = not state.is_paused
            if not state.is_paused:
                state.trigger_update()
                await event.answer("Resumed!" if lang == "en" else "▶️ Đã tiếp tục cập nhật!")
            else:
                await event.answer("Paused!" if lang == "en" else "⏸️ Đã tạm dừng cập nhật!")
            await event.edit(format_dashboard(lang), parse_mode="html", buttons=get_main_keyboard(lang))

        # 7. Xem trước (Preview)
        elif data == "preview":
            await event.respond(format_profile_preview(lang), parse_mode="html")
            await event.answer()

        # 7b. Xem trước Bio chuyên sâu
        elif data == "preview_bio":
            await event.respond(format_bio_preview_card(lang), parse_mode="html")
            await event.answer()

        # 7c. Thẻ thông tin thời tiết chi tiết
        elif data == "weather_card":
            await event.respond(format_weather_card(lang), parse_mode="html")
            await event.answer()

        # 8. Cài đặt Đăng nhập
        elif data == "setup_login":
            begin_user_dialog(event, "login_wait_phone")
            if lang == "en":
                msg = (
                    "📱 <b>TELEGRAM USERBOT LOGIN</b>\n"
                    "━━━━━━━━━━━━━━━━━━━━━━━━━━━━\n"
                    "Please enter your Telegram account's <b>Phone Number</b>:\n"
                    "<i>(Must include '+' and country code, e.g. <code>+84912345678</code>)</i>"
                )
            else:
                msg = (
                    "📱 <b>ĐĂNG NHẬP TELEGRAM USERBOT</b>\n"
                    "━━━━━━━━━━━━━━━━━━━━━━━━━━━━\n"
                    "Vui lòng nhập <b>Số điện thoại</b> tài khoản Telegram của bạn:\n"
                    "<i>(Bắt buộc có dấu '+' và mã quốc gia, ví dụ: <code>+84912345678</code>)</i>"
                )
            await event.respond(msg, parse_mode="html", buttons=get_cancel_keyboard(lang))
            await event.answer()

        # 9. Cài đặt Tên cố định
        elif data == "setup_name":
            begin_user_dialog(event, "input_name")
            curr = state.config.get("BASE_NAME", "tên")
            if lang == "en":
                msg = f"✏️ <b>CHANGE FIXED NAME (BASE_NAME)</b>\nCurrent: <code>{escape(curr)}</code>\n\n👉 <b>Enter your new name:</b>"
            else:
                msg = f"✏️ <b>ĐỔI TÊN CỐ ĐỊNH (BASE_NAME)</b>\nHiện tại: <code>{escape(curr)}</code>\n\n👉 <b>Nhập tên mới của bạn:</b>"
            await event.respond(msg + "\n\n" + get_text("profile_name_hint", lang), parse_mode="html", buttons=get_cancel_keyboard(lang))
            await event.answer()

        # 10. Cài đặt Thành phố
        elif data == "setup_city":
            begin_user_dialog(event, "input_city")
            curr = state.config.get("CITY", "Bac Ninh")
            if lang == "en":
                msg = f"📍 <b>CHANGE CITY</b>\nCurrent: <code>{escape(curr)}</code>\n\n👉 <b>Enter new city name:</b>\n<i>(e.g. Hanoi, Ho Chi Minh, Da Nang, London, New York)</i>"
            else:
                msg = f"📍 <b>ĐỔI TỈNH / THÀNH PHỐ</b>\nHiện tại: <code>{escape(curr)}</code>\n\n👉 <b>Nhập tên thành phố mới:</b>\n<i>(Ví dụ: Hanoi, Ho Chi Minh, Da Nang, Bac Ninh)</i>"
            await event.respond(msg, parse_mode="html", buttons=get_cancel_keyboard(lang))
            await event.answer()

        # 11. Cài đặt Thời tiết
        elif data == "setup_weather":
            begin_user_dialog(event, "input_weather_api")
            curr = secret_status(state.config.get("WEATHER_API"), lang)
            if lang == "en":
                msg = (
                    f"⛅ <b>CONFIGURE OPENWEATHERMAP API</b>\n"
                    f"Current API Key: <code>{escape(curr)}</code>\n\n"
                    f"Get free API Key at: https://home.openweathermap.org/api_keys\n\n"
                    f"👉 <b>Send your new API Key here (or enter '0' to disable):</b>"
                )
            else:
                msg = (
                    f"⛅ <b>CẤU HÌNH OPENWEATHERMAP API</b>\n"
                    f"API Key hiện tại: <code>{escape(curr)}</code>\n\n"
                    f"Lấy API Key miễn phí tại: https://home.openweathermap.org/api_keys\n\n"
                    f"👉 <b>Gửi API Key mới vào đây (hoặc gõ '0' để tắt):</b>"
                )
            await event.respond(msg, parse_mode="html", buttons=get_cancel_keyboard(lang))
            await event.answer()

        # 12. Cài đặt Last.fm (Nhạc)
        elif data == "setup_lastfm":
            begin_user_dialog(event, "input_lastfm_user")
            curr = state.config.get("LASTFM_USERNAME") or ("Not configured" if lang == "en" else "Chưa cấu hình")
            if lang == "en":
                msg = (
                    "🎵 <b>CONFIGURE LAST.FM ACCOUNT (MUSIC)</b>\n"
                    "━━━━━━━━━━━━━━━━━━━━━━━━━━━━\n"
                    f"• Current account: <code>{escape(curr)}</code>\n\n"
                    "Last.fm scrobbles tracks you play on Spotify, Apple Music, YouTube Music...\n\n"
                    "👉 <b>Please enter your Last.fm Username (or enter '0' to disable):</b>"
                )
            else:
                msg = (
                    "🎵 <b>CẤU HÌNH TÀI KHOẢN LAST.FM (NGHE NHẠC)</b>\n"
                    "━━━━━━━━━━━━━━━━━━━━━━━━━━━━\n"
                    f"• Tài khoản hiện tại: <code>{escape(curr)}</code>\n\n"
                    "Last.fm tự động scrobble (ghi nhận) bài hát bạn đang nghe từ Spotify, Apple Music, YouTube Music...\n\n"
                    "👉 <b>Vui lòng gửi Username Last.fm của bạn (hoặc gõ '0' để tắt):</b>"
                )
            await event.respond(msg, parse_mode="html", buttons=get_cancel_keyboard(lang))
            await event.answer()

        # 13. Cài đặt Múi giờ
        elif data == "setup_timezone":
            tz_hdr = "🕒 <b>SELECT TIMEZONE</b>\nPlease select a common timezone below or enter manually:" if lang == "en" else "🕒 <b>CHỌN MÚI GIỜ (TIMEZONE)</b>\n\nVui lòng chọn múi giờ phổ biến bên dưới hoặc tự nhập:"
            await event.edit(tz_hdr, parse_mode="html", buttons=get_timezone_keyboard())
            await event.answer()

        elif data.startswith("tz_"):
            tz_val = data.replace("tz_", "")
            if tz_val == "custom":
                begin_user_dialog(event, "input_tz_custom")
                tz_prompt = "🕒 <b>Enter standard IANA timezone:</b>\n<i>(e.g. Asia/Ho_Chi_Minh, America/New_York, Europe/London)</i>" if lang == "en" else "🕒 <b>Nhập múi giờ chuẩn IANA:</b>\n<i>(Ví dụ: Asia/Ho_Chi_Minh, America/New_York, Europe/London)</i>"
                await event.respond(tz_prompt, parse_mode="html", buttons=get_cancel_keyboard(lang))
            else:
                state.update_config({"TIMEZONE": tz_val})
                state.trigger_update()
                tz_ack = f"✅ Timezone set to: <code>{escape(tz_val)}</code>" if lang == "en" else f"✅ Đã chọn múi giờ: <code>{escape(tz_val)}</code>"
                await event.edit(tz_ack, parse_mode="html", buttons=get_settings_keyboard(lang))
            await event.answer()

        # 14. Cài đặt API Creds
        elif data == "setup_api_creds":
            begin_user_dialog(event, "input_api_id")
            if lang == "en":
                msg = (
                    "🆔 <b>CONFIGURE TELEGRAM API_ID & API_HASH</b>\n"
                    "Get from https://my.telegram.org\n\n"
                    f"• API_ID: {secret_status(state.config.get('API_ID'), lang)}\n"
                    f"• API_HASH: {secret_status(state.config.get('API_HASH'), lang)}\n\n"
                    "👉 <b>Step 1/2: Enter your new API_ID:</b>"
                )
            else:
                msg = (
                    "🆔 <b>CẤU HÌNH TELEGRAM API_ID & API_HASH</b>\n"
                    "Lấy tại https://my.telegram.org\n\n"
                    f"• API_ID: {secret_status(state.config.get('API_ID'), lang)}\n"
                    f"• API_HASH: {secret_status(state.config.get('API_HASH'), lang)}\n\n"
                    "👉 <b>Bước 1/2: Nhập API_ID mới:</b>"
                )
            await event.respond(msg, parse_mode="html", buttons=get_cancel_keyboard(lang))
            await event.answer()

        # 15. Cài đặt Định dạng Format
        elif data == "setup_format":
            p_name, p_bio = generate_preview()
            if lang == "en":
                msg = (
                    f"🎨 <b>CUSTOMIZE NAME & BIO FORMAT</b>\n"
                    f"━━━━━━━━━━━━━━━━━━━━━━━━━━━━\n"
                    f"• <b>NAME_FORMAT:</b> <code>{escape(state.config.get('NAME_FORMAT') or '')}</code>\n"
                    f"  👉 Current Name: <code>{escape(p_name)}</code>\n"
                    f"• <b>BIO_FORMAT:</b> <code>{escape(state.config.get('BIO_FORMAT') or '')}</code>\n"
                    f"  👉 Current Bio: <code>{escape(p_bio)}</code>\n\n"
                    f"<b>Supported tags:</b> <code>HH</code>, <code>mm</code>, <code>ss</code>, <code>DD</code>, <code>MM</code>, <code>YYYY</code>, <code>{{base_name}}</code>, <code>{{day}}</code>, <code>{{city}}</code>, <code>{{weather}}</code>, <code>{{music}}</code>, <code>{{music_or_weather}}</code>, <code>{{track}}</code>, <code>{{artist}}</code>\n\n"
                    f"<i>Select a preset below or enter a custom pattern:</i>"
                )
            else:
                msg = (
                    f"🎨 <b>TÙY BIẾN ĐỊNH DẠNG TÊN & BIO</b>\n"
                    f"━━━━━━━━━━━━━━━━━━━━━━━━━━━━\n"
                    f"• <b>NAME_FORMAT:</b> <code>{escape(state.config.get('NAME_FORMAT') or '')}</code>\n"
                    f"  👉 Tên hiện tại: <code>{escape(p_name)}</code>\n"
                    f"• <b>BIO_FORMAT:</b> <code>{escape(state.config.get('BIO_FORMAT') or '')}</code>\n"
                    f"  👉 Bio hiện tại: <code>{escape(p_bio)}</code>\n\n"
                    f"<b>Từ khóa hỗ trợ:</b> <code>HH</code>, <code>mm</code>, <code>ss</code>, <code>DD</code>, <code>MM</code>, <code>YYYY</code>, <code>{{base_name}}</code>, <code>{{thu}}</code>, <code>{{city}}</code>, <code>{{weather}}</code>, <code>{{music}}</code>, <code>{{music_or_weather}}</code>, <code>{{track}}</code>, <code>{{artist}}</code>\n\n"
                    f"<i>Hãy bấm chọn một trong các mẫu bên dưới hoặc tự nhập mẫu riêng:</i>"
                )
            await event.edit(msg, parse_mode="html", buttons=get_format_keyboard(lang))
            await event.answer()

        elif data.startswith("preset_"):
            presets = {
                "preset_1": ("{base_name} | HH:mm - DD/MM/YYYY", "NAME_FORMAT"),
                "preset_2": ("{base_name} | {thu}, DD/MM/YYYY - HH:mm", "NAME_FORMAT"),
                "preset_3": ("{base_name} | {thu_ngan} • HH:mm", "NAME_FORMAT"),
                "preset_4": ("{base_name} ⏰ HH:mm (DD/MM)", "NAME_FORMAT"),
                "preset_5": ("{base_name} | {city} • HH:mm", "NAME_FORMAT"),
                "preset_6": ("{base_name} | {music_or_weather}", "NAME_FORMAT"),
                "preset_7": ("{music_or_weather} ⏰ HH:mm", "BIO_FORMAT"),
                "preset_8": ("📍 {city} • {weather_short} ⏰ HH:mm", "BIO_FORMAT"),
                "preset_9": ("{music_or_weather} | 📍 {city}", "BIO_FORMAT"),
                "preset_10": (DEFAULT_NAME_FORMAT, "NAME_FORMAT"),
            }
            preset_info = presets.get(data)
            if preset_info:
                chosen, target_field = preset_info
                state.update_config({target_field: chosen})
                state.trigger_update()
                p_name, p_bio = generate_preview()
                if lang == "en":
                    field_title = "NAME FORMAT" if target_field == "NAME_FORMAT" else "BIO FORMAT"
                    await event.answer("✔ Applied new format preset!", alert=True)
                    msg = (
                        f"🎨 <b>APPLIED NEW {field_title}!</b>\n"
                        f"━━━━━━━━━━━━━━━━━━━━━━━━━━━━\n"
                        f"• <b>Preset:</b> <code>{escape(chosen)}</code>\n"
                        f"• <b>Preview Name:</b> <code>{escape(p_name)}</code> ({units(p_name)}/64)\n"
                        f"• <b>Preview Bio:</b> <code>{escape(p_bio)}</code> ({units(p_bio)}/70)\n\n"
                        f"<i>Telegram Profile is updating automatically...</i>"
                    )
                else:
                    field_title = "ĐỊNH DẠNG TÊN" if target_field == "NAME_FORMAT" else "ĐỊNH DẠNG BIO"
                    await event.answer("✔ Đã áp dụng mẫu định dạng mới!", alert=True)
                    msg = (
                        f"🎨 <b>ĐÃ ÁP DỤNG {field_title} MỚI!</b>\n"
                        f"━━━━━━━━━━━━━━━━━━━━━━━━━━━━\n"
                        f"• <b>Mẫu:</b> <code>{escape(chosen)}</code>\n"
                        f"• <b>Tên xem trước:</b> <code>{escape(p_name)}</code> ({units(p_name)}/64 ký tự)\n"
                        f"• <b>Bio xem trước:</b> <code>{escape(p_bio)}</code> ({units(p_bio)}/70 ký tự)\n\n"
                        f"<i>Profile Telegram đang được cập nhật tự động...</i>"
                    )
                await event.edit(msg, parse_mode="html", buttons=get_format_keyboard(lang))

        elif data == "fmt_name":
            begin_user_dialog(event, "input_fmt_name")
            if lang == "en":
                msg = (
                    "✏️ <b>ENTER NEW NAME_FORMAT PATTERN</b>\n\n"
                    "Examples:\n"
                    "• <code>{base_name} | HH:mm - DD/MM/YYYY</code>\n"
                    "• <code>HzzMonet | HH:mm - DD/MM/YYYY</code>\n"
                    "• <code>{base_name} | {day}, DD/MM/YYYY - HH:mm</code>\n\n"
                    "👉 <b>Please send your custom name format:</b>"
                )
            else:
                msg = (
                    "✏️ <b>NHẬP MẪU NAME_FORMAT MỚI</b>\n\n"
                    "Ví dụ mẫu:\n"
                    "• <code>{base_name} | HH:mm - DD/MM/YYYY</code>\n"
                    "• <code>HzzMonet | HH:mm - DD/MM/YYYY</code>\n"
                    "• <code>{base_name} | {thu}, DD/MM/YYYY - HH:mm</code>\n\n"
                    "👉 <b>Vui lòng gửi tin nhắn chứa mẫu định dạng của bạn:</b>"
                )
            await event.respond(msg, parse_mode="html", buttons=get_cancel_keyboard(lang))
            await event.answer()

        elif data == "fmt_bio":
            begin_user_dialog(event, "input_fmt_bio")
            if lang == "en":
                msg = (
                    "📝 <b>ENTER NEW BIO_FORMAT PATTERN</b>\n\n"
                    "Examples:\n"
                    "• <code>{weather} ⏰ HH:mm</code>\n"
                    "• <code>📍 {city} | ⏰ HH:mm - DD/MM</code>\n"
                    "• <code>{music_or_weather} ⏰ HH:mm</code>\n\n"
                    "👉 <b>Please send your custom bio format:</b>"
                )
            else:
                msg = (
                    "📝 <b>NHẬP MẪU BIO_FORMAT MỚI</b>\n\n"
                    "Ví dụ mẫu:\n"
                    "• <code>{weather} ⏰ HH:mm</code>\n"
                    "• <code>📍 {city} | ⏰ HH:mm - DD/MM</code>\n\n"
                    "👉 <b>Vui lòng gửi tin nhắn chứa mẫu bio của bạn:</b>"
                )
            await event.respond(msg, parse_mode="html", buttons=get_cancel_keyboard(lang))
            await event.answer()

        elif data == "fmt_reset":
            state.update_config({
                "NAME_FORMAT": DEFAULT_NAME_FORMAT,
                "BIO_FORMAT": "{weather} ⏰ HH:mm"
            })
            state.trigger_update()
            rst_alert = "✔ Reset to default format!" if lang == "en" else "✔ Đã đặt lại định dạng mặc định!"
            await event.answer(rst_alert, alert=True)
            p_name, p_bio = generate_preview()
            if lang == "en":
                msg = (
                    f"🎨 <b>RESTORED DEFAULT FORMATS!</b>\n"
                    f"━━━━━━━━━━━━━━━━━━━━━━━━━━━━\n"
                    f"• <b>Name:</b> <code>{escape(p_name)}</code>\n"
                    f"• <b>Bio:</b> <code>{escape(p_bio)}</code>\n"
                )
            else:
                msg = (
                    f"🎨 <b>ĐÃ KHÔI PHỤC ĐỊNH DẠNG MẶC ĐỊNH!</b>\n"
                    f"━━━━━━━━━━━━━━━━━━━━━━━━━━━━\n"
                    f"• <b>Tên:</b> <code>{escape(p_name)}</code>\n"
                    f"• <b>Bio:</b> <code>{escape(p_bio)}</code>\n"
                )
            await event.edit(msg, parse_mode="html", buttons=get_format_keyboard(lang))

        # 15. Trợ giúp
        elif data == "help":
            await event.respond(format_help(lang, helper=True), parse_mode="html")
            await event.answer()

    return panels

async def run_standalone_bot():
    """Chạy Helper Bot độc lập"""
    state.reload_config()
    raw_api_id = state.config.get("API_ID", "")
    api_id = int(raw_api_id) if raw_api_id.isdigit() else 0
    api_hash = state.config.get("API_HASH", "")
    bot_token = state.config.get("BOT_TOKEN", "").strip()

    if not bot_token:
        print("[❌] Chưa cấu hình BOT_TOKEN trong file .env!")
        print("Vui lòng cấu hình BOT_TOKEN (lấy từ @BotFather) để khởi chạy Helper Bot.")
        return

    admin_id = state.config.get("ADMIN_ID", "")
    if not admin_id.isdigit() or int(admin_id) <= 0:
        print("[❌] Cần ADMIN_ID của bạn để dùng Helper Bot. Không tự cấp admin cho người nhắn đầu tiên.")
        return

    if api_id <= 0 or not api_hash:
        if not await run_api_setup(bot_token, admin_id):
            return
        state.reload_config()
        raw_api_id = state.config.get("API_ID", "")
        api_id = int(raw_api_id) if raw_api_id.isdigit() else 0
        api_hash = state.config.get("API_HASH", "")
        if api_id <= 0 or not api_hash:
            print("[❌] Chưa lưu được API Telegram. Mở bot và /setup để thử lại.")
            return

    print("=" * 60)
    print("🤖 KHỞI ĐỘNG TELEGRAM HELPER BOT...")
    print("=" * 60)

    bot_client = TelegramClient("helper_bot_session", api_id, api_hash, connection_retries=None)
    panels = register_bot_handlers(bot_client)

    try:
        await bot_client.start(bot_token=bot_token)
        me = await bot_client.get_me()
        chat_log.bind_controls(bot_client, lambda: state.config, me.username)
        await register_helper_commands(bot_client, int(admin_id), state.config.get("LANGUAGE", "vi"))
        print(f"[✅] Helper Bot đang hoạt động: @{me.username} (ID: {me.id})")
        print(f"[ℹ️] ADMIN_ID được cấp phép: {admin_id}")

        # Tự động khởi động Profile Updater nếu đã có SESSION_STRING
        if state.config.get("SESSION_STRING"):
            print("[🚀] Tự động khởi động Profile Updater...")
            ok, msg = await engine.start()
            print(f"[{'✅' if ok else '⚠️'}] {msg}")
        else:
            print("[ℹ️] Chưa có SESSION_STRING. Hãy nhắn tin /start với bot trên Telegram và chọn 'Đăng nhập Telegram' để bắt đầu!")

        if not engine.is_running:
            lang = state.config.get("LANGUAGE", "vi")
            try:
                message = await bot_client.send_message(int(admin_id), format_setup_guide(lang), parse_mode="html", buttons=get_setup_keyboard(lang), silent=True)
                panels.remember(int(admin_id), message)
            except Exception:
                print("[ℹ️] Hãy mở chat riêng với Helper Bot và nhấn Start / gửi /setup để tiếp tục.")

        async def send_completed(text, parse_mode="html"):
            await bot_client.send_message(int(admin_id), text, parse_mode=parse_mode)
        await notify_update_completed(send_completed, int(admin_id), state.config.get("LANGUAGE", "vi"))

        print("\nNhấn Ctrl+C để dừng bot.")
        await bot_client.run_until_disconnected()
    finally:
        try:
            await speed_tests.close(userbot=False)
            await file_transfers.close(userbot=False)
            for user_id in list(user_sessions):
                await cancel_user_dialog(user_id)
            await engine.stop()
        finally:
            if chat_log.controls is bot_client:
                chat_log.controls = None
            await bot_client.disconnect()
            if state.is_resetting:
                cleanup_reset_sessions()

if __name__ == "__main__":
    try:
        run_with_restart(run_standalone_bot)
    except (KeyboardInterrupt, SystemExit):
        print("\n[👋] Đã dừng Helper Bot.")
