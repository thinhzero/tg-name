package main

// Chuỗi i18n cần cho bản Go; giữ nguyên nội dung với i18n.py.

import (
	"fmt"
	"html"
	"strings"
)

var texts = map[string]map[string]string{
	"afk_no_reason": {
		"vi": "Không có",
		"en": "Not specified",
	},
	"afk_enabled": {
		"vi": "😴 <b>AFK</b>\nLý do: {reason}\nTin tự trả lời xóa sau {delete_after}s.\nDùng <code>.on</code> hoặc <code>/on</code> để tắt.",
		"en": "😴 <b>AFK</b>\nReason: {reason}\nAutomatic replies delete after {delete_after}s.\nUse <code>.on</code> or <code>/on</code> to return.",
	},
	"afk_reply": {
		"vi": "😴 <b>{name} đang AFK</b>\nThời gian: {duration}\nLý do: {reason}",
		"en": "😴 <b>{name} is AFK</b>\nTime: {duration}\nReason: {reason}",
	},
	"afk_usage": {
		"vi": "⚠️ Dùng <code>.afk [thời gian] [lý do]</code>. Ví dụ: <code>.afk 30s đi ngủ</code>. Mặc định 10s; nhận số giây hoặc s/m/h, từ 1s đến 24h.",
		"en": "⚠️ Use <code>.afk [time] [reason]</code>. Example: <code>.afk 30s sleeping</code>. Default: 10s; accepts seconds or s/m/h, from 1s to 24h.",
	},
	"afk_disabled": {
		"vi": "🟢 Đã tắt AFK.",
		"en": "🟢 AFK disabled.",
	},
	"ping_result": {
		"vi": "🏓 <b>Pong!</b>\nĐộ trễ Telegram: <code>{latency} ms</code>\nUptime: <code>{uptime}</code>",
		"en": "🏓 <b>Pong!</b>\nTelegram latency: <code>{latency} ms</code>\nUptime: <code>{uptime}</code>",
	},
	"ping_usage": {
		"vi": "🏓 Dùng <code>.ping</code> hoặc <code>.ping example.com</code>. Chỉ nhập hostname/IP, không phải URL hay tùy chọn.",
		"en": "🏓 Use <code>.ping</code> or <code>.ping example.com</code>. Enter a hostname/IP, not a URL or flags.",
	},
	"ping_missing": {
		"vi": "Chưa có lệnh ping. Termux: pkg install iputils.",
		"en": "ping is not installed. Termux: pkg install iputils.",
	},
	"ping_failed": {
		"vi": "Không ping được host hoặc đã hết thời gian chờ.",
		"en": "Host ping failed or timed out.",
	},
	"lang_switched": {
		"vi": "🌐 Đã chuyển sang Tiếng Việt.",
		"en": "🌐 Switched to English.",
	},
}

func t(lang, key string) string {
	byLang, ok := texts[key]
	if !ok {
		return key
	}
	if v, ok := byLang[lang]; ok {
		return v
	}
	return byLang["vi"]
}

// tf thay {placeholder}; giá trị được escape sẵn bởi nơi gọi khi cần.
func tf(lang, key string, args map[string]string) string {
	out := t(lang, key)
	for k, v := range args {
		out = strings.ReplaceAll(out, "{"+k+"}", v)
	}
	return out
}

func esc(v any) string {
	switch value := v.(type) {
	case nil:
		return ""
	case string:
		return html.EscapeString(value)
	default:
		return html.EscapeString(fmt.Sprint(value))
	}
}
