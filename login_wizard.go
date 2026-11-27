package main

// Wizard đăng nhập Telegram trong chat, thay cho luồng
// login_wait_phone → login_wait_code → login_wait_password của bản Python.

import (
	"fmt"
	"strings"

	"github.com/gotd/td/tg"
)

// loginPrompt trả câu hỏi tương ứng với bước hiện tại ("" nếu không chờ gì).
func (h *helper) loginPrompt(lang string) string {
	switch h.login.current() {
	case loginPhone:
		if lang == "en" {
			return "🔑 <b>Telegram login</b>\n\nSend your phone number with country code, e.g. <code>+84912345678</code>.\nSend /cancel to abort."
		}
		return "🔑 <b>Đăng nhập Telegram</b>\n\nGửi số điện thoại kèm mã quốc gia, ví dụ <code>+84912345678</code>.\nGõ /cancel để huỷ."
	case loginCode:
		if lang == "en" {
			return "📩 <b>Login code sent</b>\n\nSend the OTP code now.\nSend /cancel to abort."
		}
		return "📩 <b>Đã gửi mã OTP</b>\n\nNhập mã xác nhận ngay bây giờ.\nGõ /cancel để huỷ."
	case loginPassword:
		if lang == "en" {
			return "🔒 <b>Two-step password required</b>\n\nSend your 2FA password.\nSend /cancel to abort."
		}
		return "🔒 <b>Tài khoản có mật khẩu 2 bước</b>\n\nNhập mật khẩu 2FA.\nGõ /cancel để huỷ."
	}
	return ""
}

// startLoginWizard bắt đầu từ bước nhập số điện thoại.
func (h *helper) startLoginWizard(u *botUser, lang string) {
	h.dlg.reset()
	h.cancelLogin()
	h.login.set(loginPhone)
	u.show(h.loginPrompt(lang), cancelKeyboard(lang))
	u.answer("", false)
}

func cancelKeyboard(lang string) tg.ReplyMarkupClass {
	label := "✖️ Huỷ"
	if lang == "en" {
		label = "✖️ Cancel"
	}
	return keyboard([]btn{{label, "cancel_login"}})
}

// cancelLogin đóng client tạm nếu còn mở và xoá trạng thái.
func (h *helper) cancelLogin() {
	h.login.reset()
	h.loginMu.Lock()
	flow := h.flow
	h.flow = nil
	h.loginMu.Unlock()
	flow.close()
}

// currentFlow lấy client tạm đang mở (nil nếu chưa mở).
func (h *helper) currentFlow() *loginFlow {
	h.loginMu.Lock()
	defer h.loginMu.Unlock()
	return h.flow
}

// handleLoginInput xử lý tin nhắn khi wizard đang chờ nhập. Trả true nếu đã
// tiêu thụ tin nhắn, để tin không bị hiểu thành lệnh khác.
func (h *helper) handleLoginInput(u *botUser, lang string) bool {
	switch h.login.current() {
	case loginIdle:
		return false
	case loginPhone:
		phone := strings.ReplaceAll(strings.ReplaceAll(u.text, " ", ""), "-", "")
		if !strings.HasPrefix(phone, "+") {
			u.reply(chooseLang(lang,
				"⚠️ Số điện thoại phải có dấu <b>+</b> và mã quốc gia, ví dụ <code>+84912345678</code>.",
				"⚠️ Phone number must start with <b>+</b> and the country code, e.g. <code>+84912345678</code>."), cancelKeyboard(lang))
			return true
		}
		h.sendLoginCode(u, lang, phone)
		return true
	case loginCode:
		// OTP/2FA là bí mật: xoá tin của admin ngay sau khi đọc.
		u.deleteSelf()
		h.submitLoginCode(u, lang, u.text)
		return true
	case loginPassword:
		u.deleteSelf()
		h.submitLoginPassword(u, lang, u.text)
		return true
	}
	return false
}

func (h *helper) sendLoginCode(u *botUser, lang, phone string) {
	flow, err := startLogin(u.ctx)
	if err != nil {
		h.cancelLogin()
		u.reply(fmt.Sprintf("❌ <b>%s</b>\n<code>%s</code>",
			chooseLang(lang, "Không kết nối được tới Telegram", "Cannot connect to Telegram"), esc(err.Error())), nil)
		return
	}
	h.loginMu.Lock()
	h.flow = flow
	h.loginMu.Unlock()

	codeHash, err := flow.sendLoginCode(u.ctx, phone)
	if err != nil {
		h.cancelLogin()
		u.reply(fmt.Sprintf("❌ <b>%s</b>\n<code>%s</code>",
			chooseLang(lang, "Không gửi được mã OTP", "Could not send the OTP"), esc(err.Error())), nil)
		return
	}
	h.login.remember(phone, codeHash)
	u.reply(h.loginPrompt(lang), cancelKeyboard(lang))
}

func (h *helper) submitLoginCode(u *botUser, lang, raw string) {
	code := strings.NewReplacer(" ", "", "-", "", "\t", "").Replace(strings.TrimSpace(raw))
	flow := h.currentFlow()
	if flow == nil {
		h.cancelLogin()
		u.reply(chooseLang(lang, "⚠️ Phiên đăng nhập đã hết hạn, bấm lại nút đăng nhập.",
			"⚠️ Login session expired, press the login button again."), nil)
		return
	}
	phone, codeHash := h.login.credentials()
	err := flow.signIn(u.ctx, phone, code, codeHash)
	switch {
	case err == nil:
		h.finishLogin(u, lang)
	case err == errPasswordNeeded:
		h.login.set(loginPassword)
		u.reply(h.loginPrompt(lang), cancelKeyboard(lang))
	default:
		h.cancelLogin()
		u.reply(fmt.Sprintf("❌ <b>%s</b>\n<code>%s</code>",
			chooseLang(lang, "Mã OTP không đúng hoặc đã hết hạn", "The OTP is wrong or expired"), esc(err.Error())),
			h.settingsKeyboard(lang))
	}
}

func (h *helper) submitLoginPassword(u *botUser, lang, password string) {
	flow := h.currentFlow()
	if flow == nil {
		h.cancelLogin()
		u.reply(chooseLang(lang, "⚠️ Phiên đăng nhập đã hết hạn, bấm lại nút đăng nhập.",
			"⚠️ Login session expired, press the login button again."), nil)
		return
	}
	// Không echo mật khẩu vào chat, kể cả trong thông báo lỗi.
	if err := flow.signInPassword(u.ctx, strings.TrimSpace(password)); err != nil {
		h.cancelLogin()
		u.reply(fmt.Sprintf("❌ <b>%s</b>\n<code>%s</code>",
			chooseLang(lang, "Mật khẩu 2FA không đúng", "Wrong 2FA password"), esc(err.Error())),
			h.settingsKeyboard(lang))
		return
	}
	h.finishLogin(u, lang)
}

// finishLogin lấy SESSION_STRING, ghi vào .env rồi đóng client tạm. Userbot
// trong main đọc lại .env nên tự khởi động, không cần khởi động lại tiến trình.
func (h *helper) finishLogin(u *botUser, lang string) {
	flow := h.currentFlow()
	if flow == nil {
		h.cancelLogin()
		u.reply(chooseLang(lang, "⚠️ Phiên đăng nhập đã hết hạn, bấm lại nút đăng nhập.",
			"⚠️ Login session expired, press the login button again."), nil)
		return
	}
	me, _ := flow.self(u.ctx)
	sessionValue, err := flow.sessionString()
	h.cancelLogin()
	if err != nil {
		u.reply(fmt.Sprintf("❌ <b>%s</b>\n<code>%s</code>",
			chooseLang(lang, "Không lấy được session sau khi đăng nhập", "Could not read the session after login"),
			esc(err.Error())), h.settingsKeyboard(lang))
		return
	}
	if err := cfg.Set(map[string]string{"SESSION_STRING": sessionValue}); err != nil {
		u.reply("❌ <i>Không ghi được .env:</i> <code>"+esc(err.Error())+"</code>", h.settingsKeyboard(lang))
		return
	}
	title := chooseLang(lang, "🎉 <b>ĐĂNG NHẬP THÀNH CÔNG</b>", "🎉 <b>LOGIN SUCCESSFUL</b>")
	who := ""
	if me != nil {
		who = fmt.Sprintf("\n• <b>%s:</b> <code>%s</code> (%s <code>%d</code>)",
			chooseLang(lang, "Tài khoản", "Account"), esc(strings.TrimSpace(me.FirstName+" "+me.LastName)),
			chooseLang(lang, "ID", "ID"), me.ID)
	}
	u.reply(title+who+"\n\n"+chooseLang(lang,
		"Session đã lưu vào <code>.env</code>. Updater sẽ khởi động trong vài giây.",
		"Session saved to <code>.env</code>. The updater starts in a few seconds."),
		h.mainKeyboard(lang))
	restartUserbot()
}

func chooseLang(lang, vi, en string) string {
	if lang == "en" {
		return en
	}
	return vi
}
