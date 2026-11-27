package main

// Gợi ý lệnh khi admin gõ "/" trong chat riêng của bot. Chỉ là menu gợi ý:
// quyền admin vẫn do helper.isAdmin kiểm tra, menu không thay thế kiểm tra đó.

import (
	"context"
	"time"

	"github.com/gotd/td/tg"
)

type commandHint struct{ command, vi, en string }

var commandHints = []commandHint{
	{"start", "Mở bảng điều khiển", "Open the dashboard"},
	{"home", "Về Home, hủy bước nhập đang chờ", "Go Home and cancel pending input"},
	{"help", "Hướng dẫn dùng các lệnh", "Show command help"},
	{"setup", "Cài đặt từng bước qua nút bấm", "Open the setup wizard"},
	{"settings", "Cài đặt tên, múi giờ, API, nhạc...", "Open profile and API settings"},
	{"login", "Đăng nhập tài khoản Telegram", "Log in to your Telegram account"},
	{"status", "Xem trạng thái Userbot", "Show Userbot status"},
	{"update", "Cập nhật tên và bio ngay", "Update your name and bio now"},
	{"updatecheck", "Đếm commit GitHub, hỏi trước khi cập nhật", "Check GitHub commits; ask before updating"},
	{"shell", "Chạy lệnh Linux/Termux, VD: /shell ls -la", "Run Linux/Termux commands, e.g. /shell ls -la"},
	{"ping", "Ping Telegram + mạng, ẩn IP", "Telegram + network ping, IP hidden"},
	{"speedtest", "Đo mạng, ẩn IP; alias /sp", "Test network speed, hide IP; alias /sp"},
	{"sp", "Đo tốc độ mạng, ẩn IP", "Test network speed without showing IP"},
	{"whois", "Tra tên miền: /whois example.com", "Look up a domain: /whois example.com"},
	{"l", "Tải link trực tiếp lên Telegram; tối đa 100 MiB", "Send a direct download to Telegram; max 100 MiB"},
	{"afk", "Bật AFK: /afk [10s] [lý do]; tự xóa trả lời", "Enable AFK: /afk [10s] [reason]; auto-delete replies"},
	{"on", "Tắt AFK", "Disable AFK"},
	{"preview", "Xem trước tên và bio", "Preview name and bio"},
	{"previewbio", "Xem bio và giới hạn ký tự", "Preview bio and character limits"},
	{"weather", "Xem thời tiết", "Show weather"},
	{"pause", "Tạm dừng cập nhật profile", "Pause profile updates"},
	{"resume", "Tiếp tục cập nhật profile", "Resume profile updates"},
	{"setname", "Đổi tên cố định", "Change your base name"},
	{"nameformat", "Đổi mẫu tên", "Change the name format"},
	{"bioformat", "Đổi mẫu bio", "Change the bio format"},
	{"setcity", "Đổi thành phố", "Change the city"},
	{"lastfm", "Đặt username Last.fm", "Set your Last.fm username"},
	{"music", "Xem nhạc đang nghe", "Show current music"},
	{"updaterandom", "Thêm nội dung random", "Add random entries"},
	{"lsrandom", "Xem random và UID", "List random entries and UIDs"},
	{"rmrandom", "Xóa random bằng UID", "Remove a random entry by UID"},
	{"lang", "Đổi ngôn ngữ: /lang vi hoặc /lang en", "Change language: /lang vi or /lang en"},
	{"reset", "Đặt lại cấu hình, cần xác nhận", "Reset settings, with confirmation"},
	{"cancel", "Hủy bước nhập, tải file hoặc speedtest", "Cancel input, file transfer or speedtest"},
}

// setupCommands là menu rút gọn khi bot chưa cấu hình xong.
var setupCommands = map[string]bool{
	"start": true, "home": true, "setup": true, "updatecheck": true,
	"shell": true, "ping": true, "whois": true, "reset": true, "cancel": true,
}

// registerCommandHints đặt menu lệnh cho chat riêng của admin. Lỗi không chặn
// bot: menu chỉ là gợi ý, thiếu nó vẫn dùng lệnh bằng tay được.
func (h *helper) registerCommandHints(ctx context.Context, bootstrap bool) {
	api, _, pm := h.conn()
	if api == nil || pm == nil || h.admin == 0 {
		return
	}
	lang := h.lang()
	commands := make([]tg.BotCommand, 0, len(commandHints))
	for _, hint := range commandHints {
		if bootstrap && !setupCommands[hint.command] {
			continue
		}
		description := hint.vi
		if lang == "en" {
			description = hint.en
		}
		commands = append(commands, tg.BotCommand{Command: hint.command, Description: description})
	}
	peer, err := pm.ResolveUserID(ctx, h.admin)
	if err != nil {
		return
	}
	callCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	if _, err := api.BotsSetBotCommands(callCtx, &tg.BotsSetBotCommandsRequest{
		Scope:    &tg.BotCommandScopePeer{Peer: peer.InputPeer()},
		LangCode: "",
		Commands: commands,
	}); err != nil {
		logf("[ℹ️] Chưa đồng bộ gợi ý lệnh; gửi /start để thử lại.")
	}
}
