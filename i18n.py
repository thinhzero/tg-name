"""
i18n.py - Tra chuỗi song ngữ. Dữ liệu nằm trong i18n.json để bản Go (i18n.go)
đọc đúng cùng một nguồn; không chép chuỗi sang ngôn ngữ thứ hai.
"""

import json
from pathlib import Path
from typing import Dict

DATA: Dict[str, object] = json.loads(
    (Path(__file__).resolve().parent / "i18n.json").read_text(encoding="utf-8")
)

LANGUAGES = DATA["languages"]
WEEKDAYS = DATA["weekdays"]
WEEKDAYS_SHORT = DATA["weekdays_short"]
MONTHS = DATA["months"]
TEXTS: Dict[str, Dict[str, str]] = DATA["texts"]


def get_text(key: str, lang: str = "vi", **kwargs) -> str:
    """Lấy văn bản dịch theo ngôn ngữ đã chọn"""
    l = lang if lang in ("vi", "en") else "vi"
    tmpl = TEXTS.get(key, {}).get(l) or TEXTS.get(key, {}).get("vi") or key
    if kwargs:
        try:
            return tmpl.format(**kwargs)
        except Exception:
            return tmpl
    return tmpl


def get_weekday(idx: int, lang: str = "vi", short: bool = False) -> str:
    """Lấy tên thứ trong tuần (0: Thứ Hai / Monday ... 6: Chủ Nhật / Sunday)"""
    l = lang if lang in ("vi", "en") else "vi"
    table = WEEKDAYS_SHORT[l] if short else WEEKDAYS[l]
    return table[idx % 7]


def get_month_name(month_idx: int, lang: str = "vi") -> str:
    """Lấy tên tháng (1-12)"""
    l = lang if lang in ("vi", "en") else "vi"
    return MONTHS[l][(month_idx - 1) % 12]
