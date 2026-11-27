package main

// Helper Bot trên BotFather: bảng điều khiển có nút bấm, dùng chung .env với
// userbot nên không cần đăng nhập lại. Chỉ admin (ADMIN_ID) điều khiển được.

import (
	"context"
	"fmt"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gotd/td/telegram"
	"github.com/gotd/td/telegram/auth"
	"github.com/gotd/td/telegram/message/markup"
	"github.com/gotd/td/telegram/peers"
	"github.com/gotd/td/tg"
)

// btn là một nút inline: nhãn + callback data.
type btn struct {
	text string
	data string
}

func rows(items ...[]btn) []tg.KeyboardInlineButtonRow {
	out := make([]tg.KeyboardInlineButtonRow, 0, len(items))
	for _, row := range items {
		if len(row) == 0 {
			continue
		}
		buttons := make([]tg.KeyboardInlineButton, 0, len(row))
		for _, item := range row {
			buttons = append(buttons, markup.Callback(item.text, []byte(item.data)))
		}
		out = append(out, markup.InlineButtonRow(buttons...))
	}
	return out
}

func keyboard(rowsIn ...[]btn) tg.ReplyMarkupClass {
	return markup.InlineKeyboard(rows(rowsIn...)...)
}

var homeRow = []btn{{"🏠 Home", "main_menu"}}

func (h *helper) lang() string { return cfg.Lang() }

// mainKeyboard là menu chính, trạng thái nút phụ thuộc engine đang chạy hay dừng.
func (h *helper) mainKeyboard(lang string) tg.ReplyMarkupClass {
	h.engine.mu.Lock()
	running := h.engine.running
	paused := h.engine.paused
	h.engine.mu.Unlock()

	runBtn := btn{text: t(lang, "btn_start_updater"), data: "toggle_engine"}
	if running && !paused {
		runBtn.text = t(lang, "btn_stop_updater")
	}
	pauseBtn := btn{text: t(lang, "btn_pause"), data: "toggle_pause"}
	if paused {
		pauseBtn.text = t(lang, "btn_resume")
	}
	ping := "🏓 Ping · ẩn IP"
	check := t(lang, "btn_check_updates")
	setup := "🛠 Cài đặt từng bước"
	if lang == "en" {
		ping = "🏓 Ping · IP hidden"
		setup = "🛠 Setup wizard"
	}
	return keyboard(
		[]btn{
			{t(lang, "btn_update_now"), "update_now"},
			{t(lang, "btn_preview_profile"), "preview"},
		},
		[]btn{
			{t(lang, "btn_preview_bio"), "preview_bio"},
			{t(lang, "btn_weather_card"), "weather_card"},
		},
		[]btn{runBtn, pauseBtn},
		[]btn{
			{t(lang, "btn_settings"), "menu_settings"},
			{t(lang, "btn_language"), "menu_language"},
		},
		[]btn{
			{t(lang, "btn_status"), "status"},
			{t(lang, "btn_help"), "help"},
		},
		[]btn{{ping, "tool_ping"}, {check, "updatecheck"}},
		[]btn{{setup, "menu_setup"}, {"🎲 Random", "menu_random"}},
	)
}

// settingsKeyboard giữ đúng thứ tự nút của bản Python; autostart đọc trạng thái
// từ đĩa nên vẽ lại menu mỗi lần bấm là chấp nhận được.
func (h *helper) settingsKeyboard(lang string) tg.ReplyMarkupClass {
	loginLabel := t(lang, "btn_login_account")
	if strings.TrimSpace(cfg.Get("SESSION_STRING")) != "" {
		loginLabel = t(lang, "btn_change_account")
	}
	lastfm := "➕"
	if cfg.Get("LASTFM_USERNAME") != "" {
		lastfm = "✔"
	}
	boot := "➕"
	if autostartStatus() != "" {
		boot = "✔"
	}
	resetLabel := "🧹 Đặt lại cấu hình"
	if lang == "en" {
		resetLabel = "🧹 Reset settings"
	}
	return keyboard(
		[]btn{{loginLabel, "setup_login"}},
		[]btn{
			{t(lang, "btn_set_name"), "setup_name"},
			{t(lang, "btn_set_city"), "setup_city"},
		},
		[]btn{
			{"🎵 Last.fm (" + lastfm + ")", "setup_lastfm"},
			{"🔑 Last.fm API key", "setup_lastfm_key"},
		},
		[]btn{
			{t(lang, "btn_set_weather"), "setup_weather"},
			{"🎲 Random", "menu_random"},
		},
		[]btn{
			{t(lang, "btn_set_timezone"), "setup_timezone"},
			{t(lang, "btn_set_api_creds"), "setup_api_creds"},
		},
		[]btn{
			{t(lang, "btn_set_format"), "setup_format"},
			{t(lang, "btn_language"), "menu_language"},
		},
		[]btn{{fmt.Sprintf("%s (%s)", t(lang, "btn_autostart"), boot), "toggle_autostart"}},
		[]btn{{t(lang, "btn_check_updates"), "updatecheck"}},
		[]btn{{resetLabel, "reset_request"}},
		homeRow,
	)
}

func (h *helper) languageKeyboard(lang string) tg.ReplyMarkupClass {
	viCheck, enCheck := "", ""
	if lang == "vi" {
		viCheck = " ✔"
	} else {
		enCheck = " ✔"
	}
	return keyboard(
		[]btn{{"🇻🇳 Tiếng Việt" + viCheck, "set_lang_vi"}, {"🇬🇧 English" + enCheck, "set_lang_en"}},
		homeRow,
	)
}

func (h *helper) timezoneKeyboard() tg.ReplyMarkupClass {
	return keyboard(
		[]btn{{"🇻🇳 Việt Nam (Asia/Ho_Chi_Minh)", "tz_Asia/Ho_Chi_Minh"}},
		[]btn{{"🇹🇭 Thái Lan (Asia/Bangkok)", "tz_Asia/Bangkok"}},
		[]btn{{"🇯🇵 Nhật Bản (Asia/Tokyo)", "tz_Asia/Tokyo"}},
		[]btn{{"🌐 Tự nhập múi giờ khác", "tz_custom"}},
		[]btn{{"⬅️ Quay lại", "menu_settings"}},
	)
}

func (h *helper) setupKeyboard(lang string) tg.ReplyMarkupClass {
	step2 := "2️⃣ Đăng nhập Telegram"
	if lang == "en" {
		step2 = "2️⃣ Telegram login"
	}
	return keyboard(
		[]btn{{"1️⃣ API_ID / API_HASH", "setup_api_creds"}},
		[]btn{{step2, "setup_login"}},
		[]btn{
			{"3️⃣ Tên hiển thị", "setup_name"},
			{"🕒 Múi giờ", "setup_timezone"},
		},
		[]btn{{"🎨 Mẫu tên / Bio", "setup_format"}},
		[]btn{
			{"🌤 Thành phố", "setup_city"},
			{"🌐 Ngôn ngữ", "menu_language"},
		},
		[]btn{
			{"▶️ Chạy / Dừng", "toggle_engine"},
			{"⚙️ Cài đặt khác", "menu_settings"},
		},
		homeRow,
	)
}

// dashboard là màn hình chính: trạng thái, tài khoản, tên/bio hiện tại.
func (h *helper) dashboard(lang string) string {
	e := h.engine
	e.mu.Lock()
	running, paused := e.running, e.paused
	acc, accID := e.accountName, e.accountID
	name, bio := e.currentName, e.currentBio
	lastUpdate, lastError, count := e.lastUpdate, e.lastError, e.updateCount
	music := e.music.Formatted
	weather := e.weather.Full
	e.mu.Unlock()

	status := t(lang, "status_stopped")
	if running {
		status = t(lang, "status_running")
	}
	if paused {
		status = t(lang, "status_paused")
	}

	accountText := t(lang, "not_logged_in")
	if accID != 0 {
		accountText = fmt.Sprintf("%s (ID: <code>%d</code>)", esc(acc), accID)
	}
	hasSession := t(lang, "no_session")
	if strings.TrimSpace(cfg.Get("SESSION_STRING")) != "" {
		hasSession = t(lang, "has_session")
	}
	musicLine := ""
	if music != "" {
		musicLine = fmt.Sprintf("%s %s\n", t(lang, "field_music"), esc(music))
	}
	weatherDisplay := weather
	if weatherDisplay == "" {
		weatherDisplay = t(lang, "no_info")
	}
	langDisplay := "Tiếng Việt 🇻🇳"
	if lang == "en" {
		langDisplay = "English 🇬🇧"
	}
	lastUpdateText := lastUpdate
	if lastUpdateText == "" {
		lastUpdateText = t(lang, "not_updated")
	}

	var b strings.Builder
	b.WriteString(t(lang, "dashboard_title") + "\n")
	b.WriteString("━━━━━━━━━━━━━━━━━━━━━━━━━━━━\n")
	fmt.Fprintf(&b, "%s %s\n", t(lang, "field_status"), status)
	fmt.Fprintf(&b, "%s %s (%s)\n", t(lang, "field_account"), accountText, hasSession)
	fmt.Fprintf(&b, "%s <code>%s</code>\n", t(lang, "field_current_name"), esc(orDefault(name, t(lang, "not_updated"))))
	fmt.Fprintf(&b, "%s <code>%s</code>\n", t(lang, "field_current_bio"), esc(orDefault(bio, t(lang, "not_updated"))))
	b.WriteString(musicLine)
	fmt.Fprintf(&b, "%s %s\n", t(lang, "field_weather"), esc(weatherDisplay))
	fmt.Fprintf(&b, "%s <code>%s</code>\n", t(lang, "field_base_name"), esc(cfg.Get("BASE_NAME")))
	fmt.Fprintf(&b, "%s <code>%s</code>\n", t(lang, "field_city"), esc(cfg.Get("CITY")))
	fmt.Fprintf(&b, "%s <code>%s</code>\n", t(lang, "field_timezone"), esc(cfg.Get("TIMEZONE")))
	fmt.Fprintf(&b, "%s <code>%s</code> (/lang)\n", t(lang, "field_language"), esc(langDisplay))
	fmt.Fprintf(&b, "%s <code>%s</code> (%s: %d)\n", t(lang, "field_last_update"),
		esc(lastUpdateText), t(lang, "field_total_updates"), count)
	if lastError != "" {
		fmt.Fprintf(&b, "%s <code>%s</code>\n", t(lang, "field_last_error"), esc(lastError))
	}
	return b.String()
}

func (h *helper) settingsText(lang string) string {
	hasSession := "✘ Chưa có (Cần đăng nhập)"
	if strings.TrimSpace(cfg.Get("SESSION_STRING")) != "" {
		hasSession = "✔ Đã cấu hình"
	}
	weather := "✔ wttr.in (Tự động miễn phí)"
	if cfg.Get("WEATHER_API") != "" {
		weather = "✔ OpenWeatherMap API"
	}
	lastfm := orDefault(cfg.Get("LASTFM_USERNAME"), "Chưa cấu hình")

	if lang == "en" {
		return fmt.Sprintf(
			"⚙️ <b>SYSTEM CONFIGURATION & SETTINGS</b>\n"+
				"━━━━━━━━━━━━━━━━━━━━━━━━━━━━\n"+
				"• <b>Telegram Account:</b> %s\n"+
				"• <b>API_ID:</b> %s\n"+
				"• <b>API_HASH:</b> %s\n"+
				"• <b>Fixed Name (BASE_NAME):</b> <code>%s</code>\n"+
				"• <b>Last.fm Username:</b> <code>%s</code>\n"+
				"• <b>City:</b> <code>%s</code>\n"+
				"• <b>Weather Source:</b> %s\n"+
				"• <b>Timezone:</b> <code>%s</code>\n"+
				"• <b>Language:</b> <code>English 🇬🇧</code> (/lang)\n"+
				"• <b>NAME_FORMAT:</b> <code>%s</code>\n"+
				"• <b>BIO_FORMAT:</b> <code>%s</code>\n\n%s\n\n<i>Tap an option below to configure:</i>",
			secretStatus("SESSION_STRING"), secretStatus("API_ID"), secretStatus("API_HASH"),
			esc(cfg.Get("BASE_NAME")), esc(lastfm), esc(cfg.Get("CITY")), weather,
			esc(cfg.Get("TIMEZONE")), esc(cfg.Get("NAME_FORMAT")), esc(cfg.Get("BIO_FORMAT")),
			t(lang, "profile_name_hint"),
		)
	}
	return fmt.Sprintf(
		"⚙️ <b>CÀI ĐẶT & CẤU HÌNH HỆ THỐNG</b>\n"+
			"━━━━━━━━━━━━━━━━━━━━━━━━━━━━\n"+
			"• <b>Tài khoản Telegram:</b> %s\n"+
			"• <b>API_ID:</b> %s\n"+
			"• <b>API_HASH:</b> %s\n"+
			"• <b>Tên hiển thị cố định:</b> <code>%s</code>\n"+
			"• <b>Tài khoản Last.fm:</b> <code>%s</code>\n"+
			"• <b>Tỉnh / Thành phố:</b> <code>%s</code>\n"+
			"• <b>Nguồn Thời tiết:</b> %s\n"+
			"• <b>Múi giờ:</b> <code>%s</code>\n"+
			"• <b>Ngôn ngữ:</b> <code>Tiếng Việt 🇻🇳</code> (/lang)\n"+
			"• <b>Định dạng Tên:</b> <code>%s</code>\n"+
			"• <b>Định dạng Bio:</b> <code>%s</code>\n\n%s\n\n<i>Bấm vào một mục bên dưới để cấu hình:</i>",
		hasSession, secretStatus("API_ID"), secretStatus("API_HASH"),
		esc(cfg.Get("BASE_NAME")), esc(lastfm), esc(cfg.Get("CITY")), weather,
		esc(cfg.Get("TIMEZONE")), esc(cfg.Get("NAME_FORMAT")), esc(cfg.Get("BIO_FORMAT")),
		t(lang, "profile_name_hint"),
	)
}

// secretStatus chỉ cho biết đã cấu hình hay chưa, không lộ giá trị ra chat.
func secretStatus(key string) string {
	if strings.TrimSpace(cfg.Get(key)) != "" {
		return "✔ Đã cấu hình"
	}
	return "✘ Chưa có"
}

func (h *helper) setupGuide(lang string) string {
	apiOK := cfg.Get("API_ID") != "" && cfg.Get("API_HASH") != ""
	h.engine.mu.Lock()
	running := h.engine.running
	h.engine.mu.Unlock()
	loginOK := strings.TrimSpace(cfg.Get("SESSION_STRING")) != "" || running
	mark := func(ok bool) string {
		if ok {
			return "✅"
		}
		return "⬜"
	}
	name, zone := esc(cfg.Get("BASE_NAME")), esc(cfg.Get("TIMEZONE"))

	if lang == "en" {
		return fmt.Sprintf(
			"🛠 <b>SET UP YOUR USERBOT</b>\n\n"+
				"%s 1. Your Telegram API credentials\n"+
				"%s 2. Telegram account login\n"+
				"• Display name: <code>%s</code>\n• Timezone: <code>%s</code>\n\n"+
				"Choose <b>Telegram login</b>, then send your phone number, login code and 2FA password if required. "+
				"The session is saved automatically; ADMIN_ID stays the value from .env.\n"+
				"Next choose your name, timezone and format with the buttons.",
			mark(apiOK), mark(loginOK), name, zone,
		)
	}
	return fmt.Sprintf(
		"🛠 <b>CÀI ĐẶT USERBOT CỦA BẠN</b>\n\n"+
			"%s 1. API Telegram riêng\n"+
			"%s 2. Đăng nhập tài khoản Telegram\n"+
			"• Tên cố định: <code>%s</code>\n• Múi giờ: <code>%s</code>\n\n"+
			"Bấm <b>Đăng nhập Telegram</b>, nhập số điện thoại, mã xác nhận và mật khẩu 2FA nếu có. "+
			"Bot tự lưu session; ADMIN_ID vẫn giữ đúng giá trị trong .env.\n"+
			"Sau đó chọn tên, múi giờ và mẫu hiển thị bằng các nút bên dưới.",
		mark(apiOK), mark(loginOK), name, zone,
	)
}

// previewText hiển thị tên/bio sẽ áp dụng, kèm số đơn vị UTF-16 của Telegram.
func (h *helper) previewText(lang string) string {
	e := h.engine
	e.mu.Lock()
	name, bio, weather, music := e.currentName, e.currentBio, e.weather, e.music
	e.mu.Unlock()

	first, last, bioText := previewParts(name, bio, weather, music)
	en := lang == "en"
	title, firstLabel, lastLabel := "XEM TRƯỚC PROFILE", "Tên", "Họ · hậu tố"
	if en {
		title, firstLabel, lastLabel = "PROFILE PREVIEW", "First name", "Last name · suffix"
	}
	lastShown := last
	if lastShown == "" {
		lastShown = "—"
	}
	return fmt.Sprintf(
		"👁️ <b>%s</b>\n\n• <b>%s:</b> <code>%s</code> (%d/64)\n• <b>%s:</b> <code>%s</code> (%d/64)\n• <b>Bio:</b> <code>%s</code> (%d/70)\n\n%s",
		title, firstLabel, esc(first), textUnits(first), lastLabel, esc(lastShown), textUnits(last),
		esc(bioText), textUnits(bioText), t(lang, "profile_name_hint"),
	)
}

// previewParts render lại từ cấu hình hiện tại, không dùng giá trị đã lưu,
// để nút "Xem trước" phản ánh mẫu vừa sửa.
func previewParts(name, bio string, weather Weather, music Music) (first, last, bioText string) {
	renderName, renderBio := generatePreview()
	base := clipUnits(strings.TrimSpace(orDefault(cfg.Get("BASE_NAME"), "tên")), 64)
	rest := renderName
	if strings.HasPrefix(renderName, base) {
		rest = strings.TrimSpace(renderName[len(base):])
	}
	return base, rest, clipUnits(renderBio, 70)
}

func (h *helper) weatherCard(lang string) string {
	e := h.engine
	e.mu.Lock()
	w := e.weather
	e.mu.Unlock()
	city := cfg.Get("CITY")
	temp := orDefault(w.Temp, "Chưa có")
	feels := orDefault(w.FeelsLike, temp)
	desc := orDefault(w.Desc, "Bình thường")
	icon := orDefault(w.Icon, "🌤️")
	humidity := orDefault(w.Humidity, "N/A")
	wind := orDefault(w.Wind, "N/A")
	pressure := orDefault(w.Pressure, "1013hPa")
	sunrise := orDefault(w.Sunrise, "N/A")
	sunset := orDefault(w.Sunset, "N/A")
	source := "wttr.in (Tự động đa nguồn)"
	if cfg.Get("WEATHER_API") != "" {
		source = "OpenWeatherMap API"
	}
	short := orDefault(w.Short, icon+" "+temp)

	return fmt.Sprintf(
		"%s\n━━━━━━━━━━━━━━━━━━━━━━━━━━━━\n%s\n%s\n%s\n%s\n%s\n%s\n%s\n%s\n\n%s\n• <code>{weather}</code>\n• <code>{weather_short}</code> (e.g. <code>%s</code>)\n• <code>{temp}</code> (<code>%s</code>) | <code>{feels_like}</code> (<code>%s</code>)\n• <code>{humidity}</code> (<code>%s</code>) | <code>{wind}</code> (<code>%s</code>)\n• <code>{weather_desc}</code> (<code>%s</code>) | <code>{weather_icon}</code> (<code>%s</code>)",
		tf(lang, "weather_card_title", map[string]string{"city": esc(strings.ToUpper(city))}),
		tf(lang, "weather_condition", map[string]string{"icon": esc(icon), "desc": esc(desc)}),
		tf(lang, "weather_temp", map[string]string{"temp": esc(temp), "feels": esc(feels)}),
		tf(lang, "weather_humidity", map[string]string{"hum": esc(humidity)}),
		tf(lang, "weather_wind", map[string]string{"wind": esc(wind)}),
		tf(lang, "weather_pressure", map[string]string{"pressure": esc(pressure)}),
		tf(lang, "weather_sunrise", map[string]string{"sunrise": esc(sunrise)}),
		tf(lang, "weather_sunset", map[string]string{"sunset": esc(sunset)}),
		tf(lang, "weather_source", map[string]string{"source": esc(source)}),
		t(lang, "weather_tags_title"),
		esc(short), esc(temp), esc(feels), esc(humidity), esc(wind), esc(desc), esc(icon),
	)
}

// botUser là một update bot dùng chung cho tin nhắn và callback.
type botUser struct {
	ctx     context.Context
	api     *tg.Client
	peer    tg.InputPeerClass
	chatID  int64
	userID  int64
	msgID   int
	queryID int64
	data    string
	text    string
}

// answer trả lời callback. QueryID phải là ID thật: gửi 0 thì Telegram không
// đóng vòng chờ, nút bấm quay mãi ở phía người dùng.
func (u *botUser) answer(message string, alert bool) {
	if u.api == nil || u.queryID == 0 {
		return
	}
	req := &tg.MessagesSetBotCallbackAnswerRequest{QueryID: u.queryID, Alert: alert}
	if message != "" {
		req.Message = message
	}
	_, _ = u.api.MessagesSetBotCallbackAnswer(u.ctx, req)
}

func (u *botUser) edit(text string, kb tg.ReplyMarkupClass) {
	u.editID(u.msgID, text, kb)
}

func (u *botUser) editID(msgID int, text string, kb tg.ReplyMarkupClass) {
	if u.api == nil || msgID == 0 {
		return
	}
	plain, entities := parseHTML(text)
	req := &tg.MessagesEditMessageRequest{Peer: u.peer, ID: msgID, Message: plain, NoWebpage: true}
	if len(entities) > 0 {
		req.Entities = entities
	}
	if kb != nil {
		req.ReplyMarkup = kb
	}
	if _, err := u.api.MessagesEditMessage(u.ctx, req); err != nil {
		logf("[⚠️] Không sửa được tin nhắn: %v", err)
	}
}

// show sửa tin khi đến từ nút bấm; tin nhắn thường là của admin nên phải gửi mới.
func (u *botUser) show(text string, kb tg.ReplyMarkupClass) int {
	if u.queryID != 0 {
		u.edit(text, kb)
		return u.msgID
	}
	return u.reply(text, kb)
}

func (u *botUser) reply(text string, kb tg.ReplyMarkupClass) int {
	if u.api == nil {
		return 0
	}
	plain, entities := parseHTML(text)
	req := &tg.MessagesSendMessageRequest{Peer: u.peer, Message: plain, RandomID: randomID(), Silent: true, NoWebpage: true}
	if len(entities) > 0 {
		req.Entities = entities
	}
	if kb != nil {
		req.ReplyMarkup = kb
	}
	res, err := u.api.MessagesSendMessage(u.ctx, req)
	if err != nil {
		logf("[⚠️] Không gửi được tin nhắn: %v", err)
		return 0
	}
	return sentMessageID(res)
}

// helperRef trỏ tới Helper Bot đang chạy, để .loghere/.logconfig gửi bảng ✅/❌.
var helperRef *helper

// helper là trạng thái của Helper Bot.
type helper struct {
	engine *Engine
	admin  int64

	connMu sync.RWMutex
	api    *tg.Client
	self   *tg.User
	peers  *peers.Manager

	loginMu sync.Mutex
	login   loginState
	flow    *loginFlow

	dlg dialogState
}

func (h *helper) conn() (*tg.Client, *tg.User, *peers.Manager) {
	if h == nil {
		return nil, nil, nil
	}
	h.connMu.RLock()
	defer h.connMu.RUnlock()
	return h.api, h.self, h.peers
}

func newHelper(engine *Engine) *helper {
	id, _ := strconv.ParseInt(strings.TrimSpace(cfg.Get("ADMIN_ID")), 10, 64)
	return &helper{engine: engine, admin: id}
}

func (h *helper) isAdmin(id int64) bool { return h.admin != 0 && id == h.admin }

// isLogOwner cho phép cả chủ Userbot lẫn ADMIN_ID bấm bảng log trong nhóm/kênh.
func (h *helper) isLogOwner(id int64) bool {
	if id <= 0 {
		return false
	}
	if h.isAdmin(id) {
		return true
	}
	if h.engine != nil {
		h.engine.mu.Lock()
		owner := h.engine.accountID
		h.engine.mu.Unlock()
		return owner != 0 && id == owner
	}
	return false
}

// runHelper chạy bot cho tới khi huỷ. bot.Run chỉ dùng một lần nên người gọi
// phải dựng lại client khi lỗi, giống userbot.
func (h *helper) run(ctx context.Context) error {
	// Bot token sai là lỗi cố định, thử lại vô ích.
	if _, err := auth.ParseBotToken(strings.TrimSpace(cfg.Get("BOT_TOKEN"))); err != nil {
		return errSessionInvalid
	}
	dispatch := tg.NewUpdateDispatcher()
	dispatch.OnNewMessage(func(ctx context.Context, e tg.Entities, update *tg.UpdateNewMessage) error {
		msg, ok := update.Message.(*tg.Message)
		if !ok || msg.Out {
			return nil
		}
		u := h.userFrom(ctx, msg)
		if u == nil {
			return nil
		}
		h.handleMessage(u)
		return nil
	})
	dispatch.OnBotCallbackQuery(func(ctx context.Context, e tg.Entities, update *tg.UpdateBotCallbackQuery) error {
		h.handleCallback(ctx, e, update)
		return nil
	})
	dispatch.OnBotInlineQuery(func(ctx context.Context, e tg.Entities, update *tg.UpdateBotInlineQuery) error {
		h.handleInlineQuery(ctx, update)
		return nil
	})
	dispatch.OnInlineBotCallbackQuery(func(ctx context.Context, e tg.Entities, update *tg.UpdateInlineBotCallbackQuery) error {
		h.handleInlineCallback(ctx, update)
		return nil
	})
	handler := telegram.UpdateHandlerFunc(func(ctx context.Context, u tg.UpdatesClass) error {
		_, _, pm := h.conn()
		if pm != nil {
			return pm.UpdateHook(dispatch).Handle(ctx, u)
		}
		return dispatch.Handle(ctx, u)
	})

	client := telegram.NewClient(atoiOr(cfg.Get("API_ID"), 0), strings.TrimSpace(cfg.Get("API_HASH")),
		telegram.Options{UpdateHandler: handler})

	return client.Run(ctx, func(ctx context.Context) error {
		// Strip comments/blank lines so a hand-edited .env still parses.
		token := strings.TrimSpace(cfg.Get("BOT_TOKEN"))
		if _, err := client.Auth().Bot(ctx, token); err != nil {
			if auth.IsUnauthorized(err) {
				return errSessionInvalid
			}
			return fmt.Errorf("đăng nhập bot: %w", err)
		}
		me, err := client.Self(ctx)
		if err != nil {
			return fmt.Errorf("lấy tài khoản bot: %w", err)
		}
		pm := peers.Options{}.Build(client.API())
		if err := pm.Init(ctx); err != nil {
			return fmt.Errorf("nạp peers: %w", err)
		}
		h.connMu.Lock()
		h.api, h.self, h.peers = client.API(), me, pm
		h.connMu.Unlock()
		logf("[🤖] Helper Bot: @%s (ID: %d)", me.Username, me.ID)
		h.registerCommandHints(ctx, strings.TrimSpace(cfg.Get("SESSION_STRING")) == "")
		// Sau khi cập nhật tự động, tiến trình thoát và được dựng lại: đây là
		// lần duy nhất báo được "đã xong", nên gửi ngay khi kết nối.
		go h.deliverUpdateNotice(cfg.Lang())
		<-ctx.Done()
		return nil
	})
}

func (h *helper) userFrom(ctx context.Context, msg *tg.Message) *botUser {
	api, _, pm := h.conn()
	if api == nil || pm == nil {
		return nil
	}
	peerID := peerIDOf(msg.PeerID)
	if !h.isAdmin(peerID) {
		return nil
	}
	peer, err := pm.ResolveUserID(ctx, peerID)
	if err != nil {
		return nil
	}
	return &botUser{
		ctx: ctx, api: api, peer: peer.InputPeer(),
		chatID: peerID, userID: peerID, msgID: msg.ID,
		text: strings.TrimSpace(msg.Message),
	}
}

func (h *helper) handleCallback(ctx context.Context, e tg.Entities, update *tg.UpdateBotCallbackQuery) {
	api, _, pm := h.conn()
	if api == nil || pm == nil {
		return
	}
	data := string(update.Data)
	// Bảng log có thể nằm trong nhóm/kênh đã chọn bằng .loghere; mọi nút khác
	// chỉ chấp nhận trong chat riêng của ADMIN_ID.
	if strings.HasPrefix(data, "logcfg:") {
		if !h.isLogOwner(update.UserID) {
			_, _ = api.MessagesSetBotCallbackAnswer(ctx, &tg.MessagesSetBotCallbackAnswerRequest{
				QueryID: update.QueryID, Message: t(h.lang(), "log_denied"), Alert: true,
			})
			return
		}
		inputPeer := inputPeerFromEntities(update.Peer, e)
		if inputPeer == nil {
			peer, err := pm.ResolvePeer(ctx, update.Peer)
			if err != nil {
				return
			}
			inputPeer = peer.InputPeer()
		}
		u := &botUser{
			ctx: ctx, api: api, peer: inputPeer,
			chatID: peerIDOf(update.Peer), userID: update.UserID, msgID: update.MsgID,
			queryID: update.QueryID, data: data,
		}
		h.handleAction(u)
		return
	}
	peerID := peerIDOf(update.Peer)
	if !h.isAdmin(update.UserID) || !h.isAdmin(peerID) {
		return
	}
	peer, err := pm.ResolveUserID(ctx, peerID)
	if err != nil {
		return
	}
	u := &botUser{
		ctx: ctx, api: api, peer: peer.InputPeer(),
		chatID: peerID, userID: update.UserID, msgID: update.MsgID,
		queryID: update.QueryID, data: data,
	}
	h.handleAction(u)
}

// handleAction xử lý callback data. Mọi nhánh đều phải trả lời callback,
// nếu không Telegram quay vòng chờ ở phía người dùng.
func (h *helper) handleAction(u *botUser) {
	lang := h.lang()
	// data có tham số dạng "prefix:value" xử lý trước switch.
	if strings.HasPrefix(u.data, "menu_random:") {
		page := 0
		if n, err := strconv.Atoi(strings.TrimPrefix(u.data, "menu_random:")); err == nil {
			page = n
		}
		text, kb := h.randomPanel(page, lang)
		u.edit(text, kb)
		u.answer("", false)
		return
	}
	if strings.HasPrefix(u.data, "reset_confirm:") {
		h.confirmReset(u, lang, strings.TrimPrefix(u.data, "reset_confirm:"))
		return
	}
	if strings.HasPrefix(u.data, "reset_cancel:") {
		consumeResetToken(strings.TrimPrefix(u.data, "reset_cancel:"))
		u.edit(h.settingsText(lang), h.settingsKeyboard(lang))
		u.answer(chooseLang(lang, "Đã hủy reset; cấu hình được giữ nguyên.", "Cancelled."), false)
		return
	}
	if strings.HasPrefix(u.data, "random_remove:") {
		id := strings.TrimPrefix(u.data, "random_remove:")
		entries := h.engine.names.Entries()
		var target *RandomEntry
		for i := range entries {
			if entries[i].UID == id {
				target = &entries[i]
				break
			}
		}
		if target == nil {
			u.answer(chooseLang(lang, "Không tìm thấy mục này.", "Entry not found."), true)
			return
		}
		u.edit("🗑 "+chooseLang(lang, "Xóa ", "Delete ")+"<code>"+esc(clipUnits(target.Text, 160))+"</code>?",
			keyboard([]btn{
				{"✅ " + chooseLang(lang, "Xóa", "Delete"), "random_confirm_remove:" + id},
				{"❌ " + chooseLang(lang, "Hủy", "Cancel"), "menu_random"},
			}))
		u.answer("", false)
		return
	}
	if strings.HasPrefix(u.data, "updateconfirm:") {
		plan := consumeUpdateToken(strings.TrimPrefix(u.data, "updateconfirm:"))
		if plan == nil {
			u.edit(t(lang, "self_update_expired"), nil)
			u.answer("", false)
			return
		}
		u.answer("", false)
		go func() {
			snapshot, err := updateApply(plan, func(key string) { u.edit(t(lang, key), nil) })
			if err != nil {
				u.edit(updateErrorText(err, lang), nil)
				return
			}
			u.edit(tf(lang, "self_update_restarting", map[string]string{
				"old": plan.Current[:7], "new": plan.Latest[:7], "snapshot": esc(snapshot),
			}), nil)
			// Ghi lại cặp commit để lần khởi động sau báo được "đã xong".
			if err := writePendingUpdate(plan, snapshot); err != nil {
				logf("[⚠️] Không ghi được thông báo cập nhật: %v", err)
			}
			// Thoát mã exitRestart để supervisor chạy binary mới ngay.
			time.Sleep(1500 * time.Millisecond)
			os.Exit(exitRestart)
		}()
		return
	}
	if strings.HasPrefix(u.data, "updatecancel:") {
		consumeUpdateToken(strings.TrimPrefix(u.data, "updatecancel:"))
		u.edit(t(lang, "self_update_cancelled"), nil)
		u.answer("", false)
		return
	}
	if strings.HasPrefix(u.data, "logcfg:") {
		parts := strings.SplitN(strings.TrimPrefix(u.data, "logcfg:"), ":", 2)
		if len(parts) != 2 {
			u.answer(t(lang, "log_expired"), true)
			return
		}
		nonce, action := parts[0], parts[1]
		target := chatLog.CardTarget(nonce)
		if target == 0 {
			u.answer(t(lang, "log_expired"), true)
			return
		}
		if problem := chatLog.logToggle(action, target, lang); problem != "" {
			u.answer(problem, true)
			return
		}
		text, kb := chatLog.Panel(nonce, target, lang)
		if err := editHTMLMarkup(u.ctx, u.api, u.peer, u.msgID, text, kb); err != nil {
			chatLog.DropCard(nonce)
			u.answer(t(lang, "log_panel_refresh"), true)
			return
		}
		u.answer("", false)
		return
	}
	if strings.HasPrefix(u.data, "random_confirm_remove:") {
		id := strings.TrimPrefix(u.data, "random_confirm_remove:")
		removed, err := h.engine.names.Remove(id)
		if err == nil && removed != nil {
			h.engine.Trigger()
		}
		text, kb := h.randomPanel(0, lang)
		u.edit(text, kb)
		switch {
		case err != nil:
			u.answer("❌ "+esc(err.Error()), true)
		case removed == nil:
			u.answer(chooseLang(lang, "Mục này không còn tồn tại.", "Entry no longer exists."), false)
		default:
			u.answer(chooseLang(lang, "Đã xóa.", "Deleted."), false)
		}
		return
	}
	if strings.HasPrefix(u.data, "tz_") {
		tz := strings.TrimPrefix(u.data, "tz_")
		if tz == "custom" {
			h.startDialog(u, dlgTimezone, lang)
			return
		}
		if _, err := time.LoadLocation(tz); err != nil {
			u.answer("⚠️ Múi giờ không hợp lệ.", true)
			return
		}
		if err := cfg.Set(map[string]string{"TIMEZONE": tz}); err != nil {
			u.answer(esc(err.Error()), true)
			return
		}
		h.engine.Trigger()
		u.edit(h.settingsText(lang), h.settingsKeyboard(lang))
		u.answer(chooseLang(lang, "✅ Đã đổi múi giờ: "+tz, "✅ Timezone set: "+tz), true)
		return
	}
	if preset, ok := formatPresets[u.data]; ok {
		if err := cfg.Set(map[string]string{preset[1]: preset[0]}); err != nil {
			u.answer(esc(err.Error()), true)
			return
		}
		h.engine.Trigger()
		u.edit(h.formatText(lang), h.formatKeyboard(lang))
		u.answer(chooseLang(lang, "✅ Đã áp dụng mẫu.", "✅ Preset applied."), false)
		return
	}
	switch u.data {
	case "main_menu":
		u.edit(h.dashboard(lang), h.mainKeyboard(lang))
		u.answer("", false)
	case "menu_settings":
		u.edit(h.settingsText(lang), h.settingsKeyboard(lang))
		u.answer("", false)
	case "menu_language":
		u.edit(t(lang, "choose_language"), h.languageKeyboard(lang))
		u.answer("", false)
	case "menu_setup":
		u.edit(h.setupGuide(lang), h.setupKeyboard(lang))
		u.answer("", false)
	case "setup_login":
		h.startLoginWizard(u, lang)
	case "cancel_login":
		h.cancelLogin()
		u.edit(h.settingsText(lang), h.settingsKeyboard(lang))
		u.answer(chooseLang(lang, "❌ Đã huỷ đăng nhập", "❌ Login cancelled"), false)
	case "status":
		u.edit(h.dashboard(lang), h.mainKeyboard(lang))
		u.answer(map[bool]string{true: "Updated!", false: "Đã làm mới thông tin!"}[lang == "en"], false)
	case "preview":
		u.edit(h.previewText(lang), h.mainKeyboard(lang))
		u.answer("", false)
	case "update_now":
		h.engine.mu.Lock()
		running := h.engine.running
		h.engine.mu.Unlock()
		if !running {
			u.answer(map[bool]string{true: "⚠️ Updater is stopped. Please click 'Start' first!",
				false: "⚠️ Updater đang dừng. Vui lòng bấm '▶️ Chạy Updater' trước!"}[lang == "en"], true)
			return
		}
		h.engine.Trigger()
		u.answer(map[bool]string{true: "Updating now...", false: "🔄 Đã kích hoạt cập nhật ngay..."}[lang == "en"], false)
	case "updatecheck":
		u.answer("", false)
		go func() {
			text, kb := updateCheckText(lang, false)
			u.edit(text, kb)
		}()
	case "toggle_engine":
		h.toggleEngine(u, lang)
	case "toggle_pause":
		h.engine.mu.Lock()
		h.engine.paused = !h.engine.paused
		paused := h.engine.paused
		h.engine.mu.Unlock()
		if !paused {
			h.engine.Trigger()
		}
		u.edit(h.dashboard(lang), h.mainKeyboard(lang))
		u.answer(map[bool]string{true: "⏸️ Paused!", false: "⏸️ Đã tạm dừng!"}[paused], false)
	case "set_lang_vi":
		h.setLang(u, "vi")
	case "set_lang_en":
		h.setLang(u, "en")
	case "toggle_autostart":
		h.toggleAutostart(u, lang)
	case "help":
		u.edit(helpTextFor(lang, true), h.mainKeyboard(lang))
		u.answer("", false)
	case "tool_ping":
		u.edit(pingTextFor(lang, ""), h.mainKeyboard(lang))
		u.answer("", false)
	case "weather_card":
		u.edit(h.weatherCard(lang), h.mainKeyboard(lang))
		u.answer("", false)
	case "menu_random":
		// data "menu_random" hoặc "menu_random:<page>"
		text, kb := h.randomPanel(0, lang)
		u.edit(text, kb)
		u.answer("", false)
	case "reset_request":
		token := newResetToken()
		if token == "" {
			u.answer("❌ Không tạo được token reset.", true)
			return
		}
		u.edit(resetNotice(lang), resetKeyboard(token, lang))
		u.answer("", false)
	case "cancel_action":
		h.dlg.reset()
		u.edit(h.dashboard(lang), h.mainKeyboard(lang))
		u.answer(chooseLang(lang, "Đã hủy thao tác.", "Cancelled."), false)
	case "setup_name":
		h.startDialog(u, dlgName, lang)
	case "setup_city":
		h.startDialog(u, dlgCity, lang)
	case "setup_weather":
		h.startDialog(u, dlgWeather, lang)
	case "setup_lastfm":
		h.startDialog(u, dlgLastfmUser, lang)
	case "setup_lastfm_key":
		h.startDialog(u, dlgLastfmKey, lang)
	case "setup_api_creds":
		h.startDialog(u, dlgAPIID, lang)
	case "setup_timezone":
		u.edit(chooseLang(lang, "🕒 <b>CHỌN MÚI GIỜ (TIMEZONE)</b>\n\nVui lòng chọn múi giờ phổ biến bên dưới hoặc tự nhập:",
			"🕒 <b>SELECT TIMEZONE</b>\nPlease select a common timezone below or enter manually:"),
			h.timezoneKeyboard())
		u.answer("", false)
	case "setup_format":
		u.edit(h.formatText(lang), h.formatKeyboard(lang))
		u.answer("", false)
	case "setup_random_add":
		h.startDialog(u, dlgRandomAdd, lang)
	case "fmt_name":
		h.startDialog(u, dlgFmtName, lang)
	case "fmt_bio":
		h.startDialog(u, dlgFmtBio, lang)
	case "fmt_reset":
		if err := cfg.Set(map[string]string{
			"NAME_FORMAT": defaults["NAME_FORMAT"], "BIO_FORMAT": defaults["BIO_FORMAT"],
		}); err != nil {
			u.answer(esc(err.Error()), true)
			return
		}
		h.engine.Trigger()
		u.edit(h.formatText(lang), h.formatKeyboard(lang))
		u.answer(chooseLang(lang, "✅ Đã khôi phục mẫu mặc định.", "✅ Default formats restored."), false)
	case "preview_bio":
		u.edit(h.bioPreviewText(lang), h.formatKeyboard(lang))
		u.answer("", false)
	default:
		// Nút chưa port sang Go (login, sửa định dạng, self-update...):
		// trả lời để Telegram không treo, không im lặng.
		u.answer(map[bool]string{true: "This action is not available in the Go build yet.",
			false: "Chức năng này chưa có trong bản Go."}[lang == "en"], true)
	}
}

func (h *helper) setLang(u *botUser, lang string) {
	if err := cfg.Set(map[string]string{"LANGUAGE": lang}); err != nil {
		u.answer(esc(err), true)
		return
	}
	h.engine.Trigger()
	u.answer(t(lang, "lang_switched"), true)
	u.edit(h.dashboard(lang), h.mainKeyboard(lang))
	// Menu gợi ý có mô tả theo ngôn ngữ, nên phải đặt lại sau khi đổi.
	h.registerCommandHints(u.ctx, strings.TrimSpace(cfg.Get("SESSION_STRING")) == "")
}

func (h *helper) toggleEngine(u *botUser, lang string) {
	h.engine.mu.Lock()
	running := h.engine.running
	if running {
		h.engine.paused = !h.engine.paused
	}
	paused := h.engine.paused
	h.engine.mu.Unlock()
	if !running {
		u.answer(chooseLang(lang, "⚠️ Chưa đăng nhập tài khoản Telegram!", "⚠️ Not logged in yet!"), true)
		return
	}
	if !paused {
		h.engine.Trigger()
	}
	u.edit(h.dashboard(lang), h.mainKeyboard(lang))
	u.answer(map[bool]string{true: "▶️ Started!", false: "⏸️ Stopped!"}[!paused], false)
}

func (h *helper) toggleAutostart(u *botUser, lang string) {
	enabled, backendName, message := autostartToggle()
	u.edit(h.settingsText(lang), h.settingsKeyboard(lang))
	switch {
	case enabled:
		note := t(lang, "autostart_note_"+backendName)
		u.answer(tf(lang, "autostart_on", map[string]string{"backend": backendName, "note": note}), true)
	case message == "":
		u.answer(t(lang, "autostart_off"), true)
	default:
		u.answer(tf(lang, "autostart_failed", map[string]string{"error": message}), true)
	}
}

func (h *helper) handleMessage(u *botUser) {
	lang := h.lang()
	field, arg := splitCommand(u.text)
	if field == "cancel" {
		h.cancelLogin()
		h.dlg.reset()
		cancelled := cancelTransfer()
		cancelled = cancelSpeedtest() || cancelled
		key := "tasks_not_running"
		if cancelled {
			key = "tasks_cancelled"
		}
		u.reply(t(lang, key), h.mainKeyboard(lang))
		return
	}
	// Wizard đăng nhập đang chờ: SĐT/OTP/2FA là văn bản tự do, không phải lệnh.
	if field == "" && h.handleLoginInput(u, lang) {
		return
	}
	// Hội thoại nhập liệu (đổi tên, thành phố, API key...) cũng là văn bản tự do.
	if h.handleDialogInput(u, lang) {
		return
	}
	switch field {
	case "start", "home":
		h.registerCommandHints(u.ctx, strings.TrimSpace(cfg.Get("SESSION_STRING")) == "")
		if strings.TrimSpace(cfg.Get("SESSION_STRING")) == "" {
			u.reply(h.setupGuide(lang), h.setupKeyboard(lang))
		} else {
			u.reply(h.dashboard(lang), h.mainKeyboard(lang))
		}
	case "setup":
		u.reply(h.setupGuide(lang), h.setupKeyboard(lang))
	case "settings":
		u.reply(h.settingsText(lang), h.settingsKeyboard(lang))
	case "login":
		h.startLoginWizard(u, lang)
	case "help":
		u.reply(helpTextFor(lang, true), h.mainKeyboard(lang))
	case "status":
		u.reply(h.dashboard(lang), h.mainKeyboard(lang))
	case "update":
		h.engine.Trigger()
		u.reply(map[bool]string{true: "🔄 <b>Profile update requested!</b>",
			false: "🔄 <b>Đã gửi lệnh cập nhật profile!</b>"}[lang == "en"], h.mainKeyboard(lang))
	case "updatecheck":
		msgID := u.reply(t(lang, "self_update_checking"), nil)
		go func() {
			text, kb := updateCheckText(lang, false)
			if msgID != 0 {
				u.editID(msgID, text, kb)
			} else {
				u.reply(text, kb)
			}
		}()
	case "pause":
		h.engine.SetPaused(true)
		u.reply(chooseLang(lang, "⏸️ <b>Đã tạm dừng tự động cập nhật profile!</b>",
			"⏸️ <b>Paused automatic profile updates!</b>"), h.mainKeyboard(lang))
	case "resume":
		h.engine.SetPaused(false)
		h.engine.Trigger()
		u.reply(chooseLang(lang, "▶️ <b>Đã tiếp tục tự động cập nhật profile!</b>",
			"▶️ <b>Resumed automatic profile updates!</b>"), h.mainKeyboard(lang))
	case "preview":
		u.reply(h.previewText(lang), h.mainKeyboard(lang))
	case "previewbio":
		u.reply(h.bioPreviewText(lang), h.mainKeyboard(lang))
	case "weather":
		u.reply(h.weatherCard(lang), h.mainKeyboard(lang))
	case "lang", "language":
		h.messageLang(u, lang, arg)
	case "afk":
		h.messageAfk(u, lang, arg)
	case "on":
		h.engine.presence.Disable()
		u.reply(t(lang, "afk_disabled"), nil)
	case "ping":
		u.reply(pingTextFor(lang, arg), h.mainKeyboard(lang))
	case "speedtest", "speetest", "speed", "sp":
		u.reply(t(lang, "speed_running"), h.mainKeyboard(lang))
		go func() {
			u.reply(speedtestText(lang), h.mainKeyboard(lang))
		}()
	case "shell":
		if strings.TrimSpace(arg) == "" {
			u.reply(t(lang, "shell_usage"), h.mainKeyboard(lang))
			return
		}
		u.reply(t(lang, "shell_running"), h.mainKeyboard(lang))
		// Chạy ngoài handler update: lệnh dài không được chặn các tin khác.
		go func(text string) {
			result, err := runShell(text)
			msg := ""
			if err != nil {
				msg = t(lang, err.Error())
			} else {
				msg = formatShellResult(result, lang)
			}
			u.reply(msg, h.mainKeyboard(lang))
		}(arg)
	case "whois":
		if strings.TrimSpace(arg) == "" {
			u.reply(t(lang, "lookup_whois_usage"), h.mainKeyboard(lang))
			return
		}
		go func(text string) {
			u.reply(whoisText(text, lang), h.mainKeyboard(lang))
		}(arg)
	case "l", "link":
		if strings.TrimSpace(arg) == "" {
			u.reply(t(lang, "transfer_usage"), h.mainKeyboard(lang))
			return
		}
		var statusID int
		status := func(text string) {
			if statusID == 0 {
				statusID = u.reply(text, nil)
				return
			}
			u.editID(statusID, text, nil)
		}
		go func(url string) {
			text := transferText(context.Background(), u.api, u.peer, 0, url, lang, status)
			u.reply(text, h.mainKeyboard(lang))
		}(arg)
	case "name", "setname", "basename":
		if strings.TrimSpace(arg) == "" {
			h.startDialog(u, dlgName, lang)
			return
		}
		h.saveName(u, lang, arg)
	case "setcity", "city":
		if strings.TrimSpace(arg) == "" {
			h.startDialog(u, dlgCity, lang)
			return
		}
		h.setConfigField(u, lang, "CITY", arg, "⚠️ <i>Ví dụ:</i> <code>/setcity Ha Noi</code>")
	case "lastfm", "setlastfm":
		if strings.TrimSpace(arg) == "" {
			h.startDialog(u, dlgLastfmUser, lang)
			return
		}
		// "0"/"none"/"tắt" phải tắt được liên kết, không lưu chuỗi đó làm username.
		value := arg
		if zeroWords[strings.ToLower(strings.TrimSpace(arg))] {
			value = ""
		}
		if err := cfg.Set(map[string]string{"LASTFM_USERNAME": value}); err != nil {
			u.reply(envWriteError(err), h.mainKeyboard(lang))
			return
		}
		h.engine.Trigger()
		if value == "" {
			u.reply(chooseLang(lang, "✅ Đã tắt liên kết Last.fm.", "✅ Last.fm unlinked."), h.mainKeyboard(lang))
			return
		}
		u.reply(chooseLang(lang, "✅ Đã kết nối Last.fm: ", "✅ Connected Last.fm: ")+
			"<code>"+esc(value)+"</code>", h.mainKeyboard(lang))
	case "nameformat", "setnameformat":
		if strings.TrimSpace(arg) == "" {
			h.startDialog(u, dlgFmtName, lang)
			return
		}
		h.saveFormat(u, lang, "NAME_FORMAT", arg)
	case "bio":
		// Không tham số: xem thẻ phân tích bio (giống bản Python).
		if strings.TrimSpace(arg) == "" {
			u.reply(h.bioPreviewText(lang), h.mainKeyboard(lang))
			return
		}
		h.saveFormat(u, lang, "BIO_FORMAT", arg)
	case "bioformat", "setbio", "setbioformat":
		if strings.TrimSpace(arg) == "" {
			h.startDialog(u, dlgFmtBio, lang)
			return
		}
		h.saveFormat(u, lang, "BIO_FORMAT", arg)
	case "music", "nowplaying":
		u.reply(musicTextFor(lang), h.mainKeyboard(lang))
	case "updaterandom", "lsrandom", "rmrandom":
		for _, page := range randomCommand(h.engine.names, field, arg, lang) {
			u.reply(page, h.mainKeyboard(lang))
		}
	case "reset":
		token := newResetToken()
		if token == "" {
			u.reply("❌ Không tạo được token reset.", h.settingsKeyboard(lang))
			return
		}
		u.reply(resetNotice(lang), resetKeyboard(token, lang))
	default:
		u.reply(t(lang, "settings_prompt"), h.mainKeyboard(lang))
	}
}

func (h *helper) messageLang(u *botUser, lang, arg string) {
	switch strings.ToLower(strings.TrimSpace(arg)) {
	case "en", "english", "anh":
		h.setLang(u, "en")
	case "vi", "vietnamese", "viet", "tiengviet":
		h.setLang(u, "vi")
	default:
		u.reply(t(lang, "choose_language"), h.languageKeyboard(lang))
	}
}

func (h *helper) messageAfk(u *botUser, lang, arg string) {
	h.engine.mu.Lock()
	running := h.engine.running
	h.engine.mu.Unlock()
	if !running {
		u.reply(t(lang, "afk_login_required"), h.mainKeyboard(lang))
		return
	}
	secs, reason, err := parseAfkArgs(arg)
	if err != nil {
		u.reply(t(lang, "afk_usage"), h.mainKeyboard(lang))
		return
	}
	h.engine.presence.Enable(reason, secs)
	u.reply(h.engine.presence.Notice(lang, cfg.Get("BASE_NAME")), h.mainKeyboard(lang))
}

func (h *helper) setConfigField(u *botUser, lang, key, value, usage string) {
	value = strings.TrimSpace(value)
	if value == "" {
		u.reply(usage, h.mainKeyboard(lang))
		return
	}
	if err := cfg.Set(map[string]string{key: value}); err != nil {
		u.reply("❌ <i>Không ghi được .env:</i> <code>"+esc(err)+"</code>", h.mainKeyboard(lang))
		return
	}
	h.engine.Trigger()
	u.reply("✅ <i>Đã lưu "+esc(key)+":</i> <b>"+esc(value)+"</b>", h.mainKeyboard(lang))
}

// splitCommand tách "/lenh@BotName đối số" thành ("lenh", "đối số").
func splitCommand(text string) (string, string) {
	text = strings.TrimSpace(text)
	if !strings.HasPrefix(text, "/") {
		return "", ""
	}
	body := strings.TrimPrefix(text, "/")
	field, rest, _ := strings.Cut(body, " ")
	if at := strings.Index(field, "@"); at >= 0 {
		field = field[:at]
	}
	return strings.ToLower(field), strings.TrimSpace(rest)
}

// sendToAdmin gửi tin cho admin ngoài ngữ cảnh một update (ví dụ thông báo
// hoàn tất cập nhật ngay sau khi khởi động lại).
func (h *helper) sendToAdmin(text string) {
	api, _, pm := h.conn()
	if api == nil || pm == nil || h.admin == 0 {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	peer, err := pm.ResolveUserID(ctx, h.admin)
	if err != nil {
		logf("[⚠️] Không tìm được admin %d: %v", h.admin, err)
		return
	}
	if _, err := sendHTML(ctx, api, peer.InputPeer(), text, 0); err != nil {
		logf("[⚠️] Không gửi được thông báo cho admin: %v", err)
	}
}

// deleteSelf xoá tin nhắn vừa nhận (tin chứa OTP, API key). Không xoá được thì
// bỏ qua: quyền xoá tin cũ có thể không có trong chat riêng với bot.
func (u *botUser) deleteSelf() {
	u.deleteMessage(u.msgID)
}

func (u *botUser) deleteMessage(id int) {
	if u.api == nil || id == 0 {
		return
	}
	_, _ = u.api.MessagesDeleteMessages(u.ctx, &tg.MessagesDeleteMessagesRequest{
		Revoke: true, ID: []int{id},
	})
}

// saveName lưu BASE_NAME rồi báo kèm bản xem trước, giống ô nhập trong dialog.
func (h *helper) saveName(u *botUser, lang, value string) {
	value = strings.TrimSpace(value)
	if value == "" {
		u.reply(t(lang, "profile_name_hint"), h.mainKeyboard(lang))
		return
	}
	if err := cfg.Set(map[string]string{"BASE_NAME": value}); err != nil {
		u.reply(envWriteError(err), h.mainKeyboard(lang))
		return
	}
	h.engine.Trigger()
	name, _ := generatePreview()
	u.reply(tf(lang, "name_saved", map[string]string{
		"name": esc(value), "preview": esc(name), "units": fmt.Sprint(textUnits(name)),
	}), h.mainKeyboard(lang))
}

// saveFormat lưu NAME_FORMAT/BIO_FORMAT rồi báo kèm bản xem trước.
func (h *helper) saveFormat(u *botUser, lang, key, value string) {
	value = strings.TrimSpace(value)
	if err := cfg.Set(map[string]string{key: value}); err != nil {
		u.reply(envWriteError(err), h.mainKeyboard(lang))
		return
	}
	h.engine.Trigger()
	name, bio := generatePreview()
	if key == "NAME_FORMAT" {
		u.reply(tf(lang, "format_name_saved", map[string]string{
			"format": esc(value), "name": esc(name), "units": fmt.Sprint(textUnits(name)),
		}), h.mainKeyboard(lang))
		return
	}
	u.reply(tf(lang, "format_bio_saved", map[string]string{
		"format": esc(value), "bio": esc(bio), "units": fmt.Sprint(textUnits(bio)),
	}), h.mainKeyboard(lang))
}

// musicTextFor là nội dung /music: bài đang nghe, hoặc trạng thái chưa kết nối.
func musicTextFor(lang string) string {
	user := cfg.Get("LASTFM_USERNAME")
	if user == "" {
		return chooseLang(lang,
			"⚠️ <i>Chưa cấu hình Last.fm! Dùng</i> <code>/lastfm &lt;username&gt;</code> <i>để kết nối.</i>",
			"⚠️ <i>No Last.fm account yet! Use</i> <code>/lastfm &lt;username&gt;</code> <i>to connect.</i>")
	}
	engineRef.mu.Lock()
	music := engineRef.music
	engineRef.mu.Unlock()
	if music.Formatted == "" {
		return chooseLang(lang,
			"🎵 <i>Tài khoản Last.fm:</i> <code>"+esc(user)+"</code>\n<i>Chưa có bài nào đang phát.</i>",
			"🎵 <i>Last.fm account:</i> <code>"+esc(user)+"</code>\n<i>Nothing playing right now.</i>")
	}
	status := chooseLang(lang, "Bài gần nhất 🎵", "Last played 🎵")
	if music.IsPlaying {
		status = chooseLang(lang, "Đang phát 🎧", "Now playing 🎧")
	}
	return "🎵 <b>" + chooseLang(lang, "THÔNG TIN ÂM NHẠC (LAST.FM)", "MUSIC (LAST.FM)") + "</b>\n" +
		"━━━━━━━━━━━━━━━━━━━━━━━━━━━━\n" +
		"• <b>" + chooseLang(lang, "Trạng thái", "Status") + ":</b> " + status + "\n" +
		"• <b>" + chooseLang(lang, "Bài hát", "Track") + ":</b> <code>" + esc(music.Track) + "</code>\n" +
		"• <b>" + chooseLang(lang, "Nghệ sĩ", "Artist") + ":</b> <code>" + esc(music.Artist) + "</code>\n" +
		"• <b>" + chooseLang(lang, "Tài khoản", "Account") + ":</b> <code>" + esc(user) + "</code>\n" +
		"• <b>Scrobbles:</b> <code>" + esc(music.Scrobbles) + "</code>"
}
