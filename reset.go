package main

// /reset: xoá cấu hình cục bộ, chỉ giữ BOT_TOKEN + ADMIN_ID trong .env, rồi
// thoát để supervisor (run.sh hoặc systemd) dựng lại vào màn hình cài đặt.
// Bản Python phải disconnect rồi xoá session; bản Go giữ session trong bộ nhớ
// nên chỉ cần ghi .env và thoát, không có file session nào đang mở.

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/gotd/td/tg"
)

const resetTTL = 5 * time.Minute

var (
	resetMu    sync.Mutex
	resetToken string
	resetExp   time.Time
)

// newResetToken tạo token dùng một lần, hết hạn sau 5 phút.
func newResetToken() string {
	buf := make([]byte, 12)
	if _, err := rand.Read(buf); err != nil {
		return ""
	}
	token := hex.EncodeToString(buf)
	resetMu.Lock()
	resetToken, resetExp = token, time.Now().Add(resetTTL)
	resetMu.Unlock()
	return token
}

// consumeResetToken trả true nếu token khớp và còn hạn; token luôn bị xoá.
func consumeResetToken(token string) bool {
	resetMu.Lock()
	defer resetMu.Unlock()
	ok := resetToken != "" && token == resetToken && time.Now().Before(resetExp)
	resetToken = ""
	return ok
}

func resetNotice(lang string) string {
	if lang == "en" {
		return "⚠️ <b>RESET CONFIGURATION?</b>\n\n" +
			"Keep exactly <b>BOT_TOKEN</b> and <b>ADMIN_ID</b> in .env.\n" +
			"Remove API credentials, other keys, saved Telegram login and profile settings. " +
			"Local bot/userbot session files will be removed too.\n" +
			"<b>name.txt is kept.</b> The bot restarts into button-based setup; enter your API and log in again.\n\n" +
			"This only clears local data, not messages/history or keys issued by Telegram/other services. Confirm within 5 minutes."
	}
	return "⚠️ <b>ĐẶT LẠI CẤU HÌNH?</b>\n\n" +
		"Giữ đúng <b>BOT_TOKEN</b> và <b>ADMIN_ID</b> trong .env.\n" +
		"Xóa API, các key khác, đăng nhập Telegram đã lưu và cấu hình tên/bio. " +
		"File session cục bộ của bot/userbot cũng bị xoá.\n" +
		"<b>Giữ nguyên name.txt.</b> Bot tự khởi động lại vào màn hình nút bấm; bạn nhập API và đăng nhập lại.\n\n" +
		"Chỉ xóa dữ liệu cục bộ, không xóa lịch sử chat hay thu hồi key ở dịch vụ cấp key. Xác nhận trong 5 phút."
}

func resetKeyboard(token, lang string) tg.ReplyMarkupClass {
	confirm, cancel := "✅ Xác nhận reset", "❌ Hủy"
	if lang == "en" {
		confirm, cancel = "✅ Confirm reset", "❌ Cancel"
	}
	return keyboard(
		[]btn{{confirm, "reset_confirm:" + token}, {cancel, "reset_cancel:" + token}},
	)
}

// applyConfigReset ghi .env chỉ còn BOT_TOKEN + ADMIN_ID, nguyên tử như
// Config.Set, rồi xoá session cục bộ còn sót từ bản Python.
func applyConfigReset() error {
	botToken := strings.TrimSpace(cfg.Get("BOT_TOKEN"))
	adminID := strings.TrimSpace(cfg.Get("ADMIN_ID"))
	if botToken == "" || adminID == "" {
		return fmt.Errorf("BOT_TOKEN và ADMIN_ID là bắt buộc để reset an toàn")
	}
	body := fmt.Sprintf("BOT_TOKEN=%q\nADMIN_ID=%q\n", botToken, adminID)
	if err := writeFileAtomic(cfg.path, []byte(body)); err != nil {
		return err
	}
	// Nạp lại tại chỗ: cfg là con trỏ dùng chung, thay giá trị để mọi nơi thấy
	// cấu hình đã xoá mà không phải khởi động lại tiến trình.
	*cfg = *loadConfig(filepath.Dir(cfg.path))
	cleanupSessionFiles()
	return nil
}

// writeFileAtomic ghi file tạm cùng thư mục rồi rename: lỗi giữa chừng không
// làm mất BOT_TOKEN.
func writeFileAtomic(path string, data []byte) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), ".env-reset-*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	defer os.Remove(name)
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(name, path)
}

// cleanupSessionFiles chỉ xoá file .session nằm trong thư mục dự án và không
// phải symlink: không đụng dữ liệu người dùng đặt ở nơi khác.
func cleanupSessionFiles() {
	root := filepath.Dir(cfg.path)
	names := []string{"bot", "helper_bot_session", cfg.Get("SESSION_NAME")}
	for _, name := range names {
		if name == "" {
			continue
		}
		base := filepath.Join(root, name+".session")
		for _, suffix := range []string{"", "-journal", "-wal", "-shm"} {
			path := base + suffix
			if info, err := os.Lstat(path); err != nil || info.Mode()&os.ModeSymlink != 0 {
				continue
			}
			_ = os.Remove(path)
		}
	}
}

// confirmReset áp dụng reset rồi thoát tiến trình; supervisor dựng lại bot và
// nó vào màn hình cài đặt vì .env chỉ còn BOT_TOKEN + ADMIN_ID.
func (h *helper) confirmReset(u *botUser, lang, token string) {
	if !consumeResetToken(token) {
		u.answer(chooseLang(lang, "Xác nhận đã hết hạn/đã dùng. Gửi /reset để mở lại.",
			"Reset expired; send /reset again."), true)
		return
	}
	u.answer(chooseLang(lang, "Đang đặt lại cấu hình...", "Resetting..."), false)
	// Reset ghi .env và xoá session; chạy xen giữa lúc self-update đổi code thì
	// không còn biết trạng thái cuối là gì.
	if isUpdating() {
		u.edit(chooseLang(lang, "⏳ Đang cập nhật code, thử lại sau.",
			"⏳ Update in progress, retry after it finishes."), h.settingsKeyboard(lang))
		return
	}
	if err := applyConfigReset(); err != nil {
		u.edit("❌ <i>Reset chưa hoàn tất:</i> <code>"+esc(err.Error())+"</code>", h.settingsKeyboard(lang))
		return
	}
	u.edit(chooseLang(lang,
		"✅ .env chỉ còn BOT_TOKEN + ADMIN_ID. Bot đang khởi động lại vào màn hình cài đặt...",
		"✅ Kept BOT_TOKEN + ADMIN_ID only. Restarting into setup..."), nil)
	// Thoát để tiến trình cha (run.sh / systemd) dựng lại sạch sẽ; giữ mã 0 để
	// run.sh không coi là văng lỗi.
	go func() {
		time.Sleep(1500 * time.Millisecond)
		os.Exit(0)
	}()
}
