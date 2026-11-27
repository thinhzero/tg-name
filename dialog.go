package main

// Hội thoại nhập liệu trong Helper Bot: bấm nút Cài đặt thì bot hỏi, admin trả
// lời bằng tin nhắn thường. Bản Python giữ các bước này trong user_sessions;
// bản Go chỉ có một admin nên chỉ cần một máy trạng thái.

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gotd/td/tg"
)

type dialogStep int

const (
	dlgNone dialogStep = iota
	dlgName
	dlgCity
	dlgWeather
	dlgLastfmUser
	dlgLastfmKey
	dlgTimezone
	dlgAPIID
	dlgAPIHash
	dlgFmtName
	dlgFmtBio
	dlgRandomAdd
)

type dialogState struct {
	mu    sync.Mutex
	step  dialogStep
	apiID string
}

func (d *dialogState) set(step dialogStep) {
	d.mu.Lock()
	d.step = step
	d.mu.Unlock()
}

func (d *dialogState) current() dialogStep {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.step
}

func (d *dialogState) reset() {
	d.mu.Lock()
	d.step, d.apiID = dlgNone, ""
	d.mu.Unlock()
}

// rememberAPIID giữ API_ID giữa bước 1 và bước 2.
func (d *dialogState) rememberAPIID(id string) {
	d.mu.Lock()
	d.apiID, d.step = id, dlgAPIHash
	d.mu.Unlock()
}

func (d *dialogState) takeAPIID() string {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.apiID
}

var (
	reAPIID   = regexp.MustCompile(`^[1-9][0-9]{0,9}$`)
	reAPIHash = regexp.MustCompile(`^[0-9a-fA-F]{32}$`)
	zeroWords = map[string]bool{"0": true, "none": true, "null": true, "tat": true, "tắt": true, "trong": true, "trống": true}
)

func cancelActionKeyboard(lang string) tg.ReplyMarkupClass {
	return keyboard([]btn{{t(lang, "btn_cancel"), "cancel_action"}})
}

// formatKeyboard là danh sách mẫu tên/bio; preset giữ nguyên như bản Python.
func (h *helper) formatKeyboard(lang string) tg.ReplyMarkupClass {
	return keyboard(
		[]btn{{"🎲 {base_name} | HH:mm - DD/MM | GMT | Random", "preset_10"}},
		[]btn{{"🌟 Mẫu 1: {base_name} | HH:mm - DD/MM/YYYY", "preset_1"}},
		[]btn{{"📅 Mẫu 2: {base_name} | {thu}, DD/MM/YYYY - HH:mm", "preset_2"}},
		[]btn{{"🎵 Mẫu 3: {base_name} | {music_or_weather}", "preset_6"}},
		[]btn{{"🎧 Mẫu 4 (Bio): {music_or_weather} ⏰ HH:mm", "preset_7"}},
		[]btn{{"🌤️ Mẫu 5 (Bio): 📍 {city} • {weather_short} ⏰ HH:mm", "preset_8"}},
		[]btn{{"🎶 Mẫu 6 (Bio): {music_or_weather} | 📍 {city}", "preset_9"}},
		[]btn{{"⏰ Mẫu 7: {base_name} | {thu_ngan} • HH:mm", "preset_3"}},
		[]btn{{"⚡ Mẫu 8: {base_name} ⏰ HH:mm (DD/MM)", "preset_4"}},
		[]btn{{t(lang, "btn_preview_bio_detail"), "preview_bio"}},
		[]btn{
			{t(lang, "btn_custom_name_fmt"), "fmt_name"},
			{t(lang, "btn_custom_bio_fmt"), "fmt_bio"},
		},
		[]btn{{t(lang, "btn_reset_fmt"), "fmt_reset"}},
		[]btn{{t(lang, "btn_back"), "menu_settings"}},
	)
}

// formatPresets: preset → (mẫu, khoá cấu hình).
var formatPresets = map[string][2]string{
	"preset_1":  {"{base_name} | HH:mm - DD/MM/YYYY", "NAME_FORMAT"},
	"preset_2":  {"{base_name} | {thu}, DD/MM/YYYY - HH:mm", "NAME_FORMAT"},
	"preset_3":  {"{base_name} | {thu_ngan} • HH:mm", "NAME_FORMAT"},
	"preset_4":  {"{base_name} ⏰ HH:mm (DD/MM)", "NAME_FORMAT"},
	"preset_5":  {"{base_name} | {city} • HH:mm", "NAME_FORMAT"},
	"preset_6":  {"{base_name} | {music_or_weather}", "NAME_FORMAT"},
	"preset_7":  {"{music_or_weather} ⏰ HH:mm", "BIO_FORMAT"},
	"preset_8":  {"📍 {city} • {weather_short} ⏰ HH:mm", "BIO_FORMAT"},
	"preset_9":  {"{music_or_weather} | 📍 {city}", "BIO_FORMAT"},
	"preset_10": {defaults["NAME_FORMAT"], "NAME_FORMAT"},
}

func (h *helper) formatText(lang string) string {
	name, bio := generatePreview()
	if lang == "en" {
		return fmt.Sprintf(
			"🎨 <b>CUSTOMIZE NAME & BIO FORMAT</b>\n"+
				"━━━━━━━━━━━━━━━━━━━━━━━━━━━━\n"+
				"• <b>NAME_FORMAT:</b> <code>%s</code>\n"+
				"  👉 Current Name: <code>%s</code>\n"+
				"• <b>BIO_FORMAT:</b> <code>%s</code>\n"+
				"  👉 Current Bio: <code>%s</code>\n\n"+
				"<b>Supported tags:</b> <code>HH</code>, <code>mm</code>, <code>ss</code>, <code>DD</code>, <code>MM</code>, <code>YYYY</code>, "+
				"<code>{base_name}</code>, <code>{day}</code>, <code>{city}</code>, <code>{weather}</code>, <code>{music}</code>, "+
				"<code>{music_or_weather}</code>, <code>{track}</code>, <code>{artist}</code>\n\n"+
				"<i>Select a preset below or enter a custom pattern:</i>",
			esc(cfg.Get("NAME_FORMAT")), esc(name), esc(cfg.Get("BIO_FORMAT")), esc(bio),
		)
	}
	return fmt.Sprintf(
		"🎨 <b>TÙY BIẾN ĐỊNH DẠNG TÊN & BIO</b>\n"+
			"━━━━━━━━━━━━━━━━━━━━━━━━━━━━\n"+
			"• <b>NAME_FORMAT:</b> <code>%s</code>\n"+
			"  👉 Tên hiện tại: <code>%s</code>\n"+
			"• <b>BIO_FORMAT:</b> <code>%s</code>\n"+
			"  👉 Bio hiện tại: <code>%s</code>\n\n"+
			"<b>Thẻ hỗ trợ:</b> <code>HH</code>, <code>mm</code>, <code>ss</code>, <code>DD</code>, <code>MM</code>, <code>YYYY</code>, "+
			"<code>{base_name}</code>, <code>{day}</code>, <code>{city}</code>, <code>{weather}</code>, <code>{music}</code>, "+
			"<code>{music_or_weather}</code>, <code>{track}</code>, <code>{artist}</code>\n\n"+
			"<i>Chọn mẫu bên dưới hoặc nhập mẫu riêng:</i>",
		esc(cfg.Get("NAME_FORMAT")), esc(name), esc(cfg.Get("BIO_FORMAT")), esc(bio),
	)
}

// dialogPrompt trả câu hỏi cho bước đang chờ.
func (h *helper) dialogPrompt(step dialogStep, lang string) string {
	en := lang == "en"
	switch step {
	case dlgName:
		if en {
			return "✏️ <b>CHANGE FIXED NAME (BASE_NAME)</b>\nCurrent: <code>" + esc(cfg.Get("BASE_NAME")) +
				"</code>\n\n👉 <b>Enter your new name:</b>\n\n" + t(lang, "profile_name_hint")
		}
		return "✏️ <b>ĐỔI TÊN CỐ ĐỊNH (BASE_NAME)</b>\nHiện tại: <code>" + esc(cfg.Get("BASE_NAME")) +
			"</code>\n\n👉 <b>Nhập tên mới của bạn:</b>\n\n" + t(lang, "profile_name_hint")
	case dlgCity:
		if en {
			return "📍 <b>CHANGE CITY</b>\nCurrent: <code>" + esc(cfg.Get("CITY")) +
				"</code>\n\n👉 <b>Enter new city name:</b>\n<i>(e.g. Hanoi, Ho Chi Minh, Da Nang, London)</i>"
		}
		return "📍 <b>ĐỔI TỈNH / THÀNH PHỐ</b>\nHiện tại: <code>" + esc(cfg.Get("CITY")) +
			"</code>\n\n👉 <b>Nhập tên thành phố mới:</b>\n<i>(Ví dụ: Hanoi, Ho Chi Minh, Da Nang, Bac Ninh)</i>"
	case dlgWeather:
		cur := secretStatus("WEATHER_API")
		if en {
			return "⛅ <b>CONFIGURE OPENWEATHERMAP API</b>\nCurrent API Key: <code>" + esc(cur) +
				"</code>\n\nGet a free key at: https://home.openweathermap.org/api_keys\n\n" +
				"👉 <b>Send your new API Key here (or enter '0' to disable):</b>"
		}
		return "⛅ <b>CẤU HÌNH OPENWEATHERMAP API</b>\nAPI Key hiện tại: <code>" + esc(cur) +
			"</code>\n\nLấy API Key miễn phí tại: https://home.openweathermap.org/api_keys\n\n" +
			"👉 <b>Gửi API Key mới vào đây (hoặc gõ '0' để tắt):</b>"
	case dlgLastfmUser:
		cur := orDefault(cfg.Get("LASTFM_USERNAME"), "Chưa cấu hình")
		if en {
			return "🎵 <b>CONFIGURE LAST.FM ACCOUNT</b>\n━━━━━━━━━━━━━━━━━━━━━━━━━━━━\n• Current account: <code>" +
				esc(cur) + "</code>\n\nLast.fm scrobbles the tracks you play on Spotify, Apple Music, YouTube Music...\n\n" +
				"👉 <b>Enter your Last.fm username (or '0' to disable):</b>"
		}
		return "🎵 <b>CẤU HÌNH TÀI KHOẢN LAST.FM</b>\n━━━━━━━━━━━━━━━━━━━━━━━━━━━━\n• Tài khoản hiện tại: <code>" +
			esc(cur) + "</code>\n\nLast.fm tự động ghi nhận bài hát bạn nghe từ Spotify, Apple Music, YouTube Music...\n\n" +
			"👉 <b>Gửi Username Last.fm (hoặc gõ '0' để tắt):</b>"
	case dlgLastfmKey:
		if en {
			return "🔑 <b>LAST.FM API KEY</b>\n\nSend your own key (32 hex characters), '0' to remove, or /cancel.\n" +
				"The message is deleted after handling."
		}
		return "🔑 <b>LAST.FM API KEY</b>\n\nGửi key riêng (32 ký tự hex), gõ 0 để xoá, hoặc /cancel.\n" +
			"Tin nhắn chứa key sẽ được xoá sau khi xử lý."
	case dlgTimezone:
		if en {
			return "🕒 <b>Enter a standard IANA timezone:</b>\n<i>(e.g. Asia/Ho_Chi_Minh, America/New_York, Europe/London)</i>"
		}
		return "🕒 <b>Nhập múi giờ chuẩn IANA:</b>\n<i>(Ví dụ: Asia/Ho_Chi_Minh, America/New_York, Europe/London)</i>"
	case dlgAPIID:
		if en {
			return "🆔 <b>Step 1/2:</b> Send your <b>API_ID</b> (a positive number):"
		}
		return "🆔 <b>Bước 1/2:</b> Gửi <b>API_ID</b> của bạn (số dương):"
	case dlgAPIHash:
		if en {
			return "🔑 <b>Step 2/2:</b> Send your own <b>API_HASH</b> from my.telegram.org/apps:"
		}
		return "🔑 <b>Bước 2/2:</b> Nhập <b>API_HASH</b> riêng từ my.telegram.org/apps:"
	case dlgFmtName:
		if en {
			return "🎨 <b>Send the new NAME_FORMAT</b>, e.g. <code>{base_name} | HH:mm - DD/MM</code>:"
		}
		return "🎨 <b>Gửi NAME_FORMAT mới</b>, ví dụ <code>{base_name} | HH:mm - DD/MM</code>:"
	case dlgFmtBio:
		if en {
			return "📄 <b>Send the new BIO_FORMAT</b>, e.g. <code>{weather} ⏰ HH:mm</code>:"
		}
		return "📄 <b>Gửi BIO_FORMAT mới</b>, ví dụ <code>{weather} ⏰ HH:mm</code>:"
	case dlgRandomAdd:
		if en {
			return "🎲 Send the entries to add (one per line), or /cancel:"
		}
		return "🎲 Gửi nội dung random muốn thêm (mỗi dòng một mục), hoặc /cancel:"
	}
	return ""
}

// handleDialogInput xử lý tin nhắn khi đang chờ nhập. Trả true nếu đã tiêu thụ.
func (h *helper) handleDialogInput(u *botUser, lang string) bool {
	step := h.dlg.current()
	if step == dlgNone {
		return false
	}
	text := strings.TrimSpace(u.text)
	// Bước nhập bí mật (API key, Last.fm key): xoá tin vừa gửi, kể cả khi sai
	// định dạng, vì nội dung đã lộ trong lịch sử chat.
	if step == dlgWeather || step == dlgLastfmKey || step == dlgAPIHash || step == dlgAPIID {
		u.deleteSelf()
	}
	// Bắt đầu bằng "/" là lệnh, không phải dữ liệu nhập: đóng hội thoại và để
	// lệnh chạy bình thường.
	if strings.HasPrefix(text, "/") {
		h.dlg.reset()
		return false
	}
	if text == "" {
		return true
	}

	switch step {
	case dlgName:
		h.finishDialog(u, lang, "BASE_NAME", clipUnits(text, 64))
	case dlgCity:
		h.finishDialog(u, lang, "CITY", clipUnits(text, 64))
	case dlgWeather:
		value := text
		if zeroWords[strings.ToLower(value)] {
			value = ""
		}
		h.finishDialog(u, lang, "WEATHER_API", strings.TrimSpace(value))
	case dlgLastfmUser:
		value := text
		if zeroWords[strings.ToLower(value)] {
			value = ""
		}
		h.finishDialog(u, lang, "LASTFM_USERNAME", strings.TrimSpace(value))
	case dlgLastfmKey:
		value := text
		if zeroWords[strings.ToLower(value)] {
			value = ""
		} else if !reAPIHash.MatchString(value) {
			// Cùng dạng 32 hex với API_HASH nhưng dùng regex riêng cho dễ đọc.
			u.reply(chooseLang(lang,
				"⚠️ Last.fm API key cần đúng 32 ký tự hex. Nhập lại, gửi 0 để xoá hoặc /cancel.",
				"⚠️ A Last.fm API key is exactly 32 hex characters. Retry, send 0 to remove, or /cancel."),
				cancelActionKeyboard(lang))
			return true
		}
		h.finishDialog(u, lang, "LASTFM_API_KEY", value)
	case dlgTimezone:
		if _, err := time.LoadLocation(text); err != nil {
			u.reply(chooseLang(lang,
				"⚠️ Múi giờ không hợp lệ. Dùng tên IANA, ví dụ <code>Asia/Ho_Chi_Minh</code>.",
				"⚠️ Invalid timezone. Use an IANA name, e.g. <code>Asia/Ho_Chi_Minh</code>."),
				cancelActionKeyboard(lang))
			return true
		}
		h.finishDialog(u, lang, "TIMEZONE", text)
	case dlgAPIID:
		// Giới hạn 32-bit giống bản Python: Telegram từ chối ID lớn hơn.
		id, err := strconv.ParseInt(text, 10, 64)
		if !reAPIID.MatchString(text) || err != nil || id > 2147483647 {
			u.reply(chooseLang(lang,
				"⚠️ <b>API_ID phải là chữ số.</b> Nhập lại (hoặc /cancel):",
				"⚠️ <b>API_ID must be digits.</b> Re-enter (or /cancel):"), nil)
			return true
		}
		h.dlg.rememberAPIID(text)
		u.reply(h.dialogPrompt(dlgAPIHash, lang), cancelActionKeyboard(lang))
	case dlgAPIHash:
		if !reAPIHash.MatchString(text) {
			u.reply(chooseLang(lang,
				"⚠️ API_HASH cần đúng 32 ký tự hex từ my.telegram.org/apps. Nhập lại hoặc /cancel.",
				"⚠️ API_HASH is exactly 32 hex characters from my.telegram.org/apps. Retry or /cancel."), nil)
			return true
		}
		updates := map[string]string{"API_ID": h.dlg.takeAPIID(), "API_HASH": text}
		h.dlg.reset()
		if err := cfg.Set(updates); err != nil {
			u.reply(envWriteError(err), h.settingsKeyboard(lang))
			return true
		}
		u.reply(chooseLang(lang,
			"✅ Đã lưu <b>API_ID</b> và <b>API_HASH</b> (ẩn). Khởi động lại bot để dùng credential mới.",
			"✅ Saved <b>API_ID</b> and <b>API_HASH</b> (hidden). Restart the bot to use them."),
			h.settingsKeyboard(lang))
	case dlgFmtName:
		h.dlg.reset()
		if err := cfg.Set(map[string]string{"NAME_FORMAT": text}); err != nil {
			u.reply(envWriteError(err), h.settingsKeyboard(lang))
			return true
		}
		h.engine.Trigger()
		name, _ := generatePreview()
		u.reply(tf(lang, "format_name_saved", map[string]string{
			"format": esc(text), "name": esc(name), "units": fmt.Sprint(textUnits(name)),
		}), h.formatKeyboard(lang))
	case dlgFmtBio:
		h.dlg.reset()
		if err := cfg.Set(map[string]string{"BIO_FORMAT": text}); err != nil {
			u.reply(envWriteError(err), h.settingsKeyboard(lang))
			return true
		}
		h.engine.Trigger()
		_, bio := generatePreview()
		u.reply(tf(lang, "format_bio_saved", map[string]string{
			"format": esc(text), "bio": esc(bio), "units": fmt.Sprint(textUnits(bio)),
		}), h.formatKeyboard(lang))
	case dlgRandomAdd:
		h.dlg.reset()
		for _, page := range randomCommand(h.engine.names, "updaterandom", text, lang) {
			u.reply(page, h.mainKeyboard(lang))
		}
		text, kb := h.randomPanel(0, lang)
		u.reply(text, kb)
	}
	return true
}

func envWriteError(err error) string {
	return "❌ <i>Không ghi được .env:</i> <code>" + esc(err.Error()) + "</code>"
}

// finishDialog lưu một khoá cấu hình, kích hoạt cập nhật profile và báo lại.
func (h *helper) finishDialog(u *botUser, lang, key, value string) {
	h.dlg.reset()
	if err := cfg.Set(map[string]string{key: value}); err != nil {
		u.reply(envWriteError(err), h.settingsKeyboard(lang))
		return
	}
	h.engine.Trigger()

	label := key
	switch key {
	case "BASE_NAME":
		name, _ := generatePreview()
		u.reply(tf(lang, "name_saved", map[string]string{
			"name": esc(value), "preview": esc(name), "units": fmt.Sprint(textUnits(name)),
		}), h.settingsKeyboard(lang))
		return
	case "CITY":
		label = "Thành phố"
	case "LASTFM_USERNAME":
		label = "Last.fm"
	case "LASTFM_API_KEY":
		u.reply(chooseLang(lang,
			"✅ Last.fm API key đã lưu (ẩn).",
			"✅ Last.fm API key saved (hidden)."), h.settingsKeyboard(lang))
		return
	case "WEATHER_API":
		u.reply(chooseLang(lang,
			"✅ Đã cập nhật <b>WEATHER_API</b>.",
			"✅ <b>WEATHER_API</b> updated."), h.settingsKeyboard(lang))
		return
	case "TIMEZONE":
		u.reply(chooseLang(lang,
			"✅ Đã cập nhật <b>TIMEZONE</b>: <code>"+esc(value)+"</code>",
			"✅ <b>TIMEZONE</b> updated: <code>"+esc(value)+"</code>"), h.settingsKeyboard(lang))
		return
	}
	shown := value
	if shown == "" {
		shown = chooseLang(lang, "(đã tắt)", "(disabled)")
	}
	u.reply(chooseLang(lang,
		"✅ Đã cập nhật <b>"+esc(label)+"</b>: <code>"+esc(shown)+"</code>",
		"✅ <b>"+esc(label)+"</b> updated: <code>"+esc(shown)+"</code>"), h.settingsKeyboard(lang))
}

// startDialog mở hội thoại cho một nút Cài đặt hoặc lệnh không tham số.
func (h *helper) startDialog(u *botUser, step dialogStep, lang string) {
	h.cancelLogin()
	h.dlg.set(step)
	u.show(h.dialogPrompt(step, lang), cancelActionKeyboard(lang))
	u.answer("", false)
}

// newBioPreviewCard là thẻ phân tích bio dùng cho cả userbot (.previewbio).
func newBioPreviewCard(lang string) string { return (&helper{}).bioPreviewText(lang) }

// bioPreviewText là thẻ xem trước Bio chi tiết: mẫu hiện tại, độ dài, và hai
// kịch bản (đang nghe nhạc / không nghe nhạc).
func (h *helper) bioPreviewText(lang string) string {
	template := orDefault(cfg.Get("BIO_FORMAT"), defaults["BIO_FORMAT"])
	tz := loadTZ(cfg.Get("TIMEZONE"))
	base := orDefault(cfg.Get("BASE_NAME"), "tên")
	city := cfg.Get("CITY")
	now := time.Now().In(tz)
	randomText := ""
	if strings.Contains(template, "{random}") {
		randomText = previewRandom()
	}

	render := func(music Music) string {
		return renderInput{
			Template: template, BaseName: base, Weather: cfgWeather(), City: city,
			TZ: tz.String(), Music: music, Random: randomText, Lang: lang, Now: now,
		}.render()
	}
	dummy := Music{
		Formatted: "🎧 Blinding Lights - The Weeknd", IsPlaying: true,
		Track: "Blinding Lights", Artist: "The Weeknd", Album: "After Hours", Scrobbles: "1234",
	}
	current := render(cfgMusic())
	withMusic := render(dummy)
	noMusic := render(Music{})

	status := t(lang, "bio_valid")
	if textUnits(current) > 70 {
		status = t(lang, "bio_invalid")
	}
	musicUser := cfg.Get("LASTFM_USERNAME")
	musicStatus := chooseLang(lang, "✘ Chưa kết nối ", "✘ Not connected ")
	if musicUser != "" {
		musicStatus = "✔ <code>" + esc(musicUser) + "</code>"
	} else {
		musicStatus += "(/lastfm)"
	}

	return t(lang, "bio_preview_title") + "\n━━━━━━━━━━━━━━━━━━━━━━━━━━━━\n" +
		t(lang, "bio_template_label") + "\n • <code>" + esc(template) + "</code>\n\n" +
		t(lang, "bio_actual_label") + "\n 👉 <b>" + esc(clipUnits(current, 70)) + "</b>\n " +
		tf(lang, "bio_length_label", map[string]string{"len": fmt.Sprint(textUnits(current)), "status": status}) + "\n" +
		"• <b>Last.fm:</b> " + musicStatus + "\n\n" +
		"━━━━━━━━━━━━━━━━━━━━━━━━━━━━\n" +
		t(lang, "bio_scenarios_title") + "\n\n" +
		t(lang, "bio_scenario_music") + "\n👉 <code>" + esc(clipUnits(withMusic, 70)) + "</code> (" + fmt.Sprint(textUnits(withMusic)) + "/70)\n\n" +
		t(lang, "bio_scenario_no_music") + "\n👉 <code>" + esc(clipUnits(noMusic, 70)) + "</code> (" + fmt.Sprint(textUnits(noMusic)) + "/70)\n\n" +
		t(lang, "bio_tip")
}
