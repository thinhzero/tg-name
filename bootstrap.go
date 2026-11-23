package main

// Cài đặt lần đầu qua Bot API HTTP.
//
// gotd cần API_ID/API_HASH để nói chuyện MTProto, nên một máy mới chỉ có
// BOT_TOKEN + ADMIN_ID trong .env không khởi động được bot. Ở bước này dùng
// HTTP Bot API (long polling) để hỏi đúng hai giá trị đó, lưu vào .env rồi
// thoát; vòng lặp supervisor dựng lại tiến trình với credential vừa có.
//
// Không dùng Bot API cho việc khác: sau bước này mọi thứ chạy qua gotd.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gotd/td/telegram"
	"github.com/gotd/td/telegram/auth"
)

const bootstrapMenu = "🛠 <b>CÀI ĐẶT QUA TELEGRAM</b>\n\n" +
	"Bot đã đọc ADMIN_ID từ .env; chỉ tài khoản này cấu hình được.\n" +
	"Bước 1: bấm nút bên dưới để nhập <b>API_ID</b> và <b>API_HASH riêng</b> từ my.telegram.org/apps.\n" +
	"Sau đó bot mở bàn điều khiển đầy đủ: đăng nhập Telegram, tên, múi giờ, định dạng.\n\n" +
	"Không gửi BOT_TOKEN, OTP hay mật khẩu vào bước nhập API."

const bootstrapMenuEN = "🛠 <b>TELEGRAM SETUP</b>\n\n" +
	"ADMIN_ID was read from .env; only this account can configure the bot.\n" +
	"Step 1: use the button below to enter your own <b>API_ID</b> and <b>API_HASH</b> from my.telegram.org/apps.\n" +
	"The full dashboard opens right after: Telegram login, name, timezone, formats.\n\n" +
	"Do not send BOT_TOKEN, OTP or passwords in the API step."

type tgButton struct {
	Text string `json:"text"`
	Data string `json:"callback_data,omitempty"`
	URL  string `json:"url,omitempty"`
}

type botAPI struct {
	token   string
	client  *http.Client
	baseURL string // test ghi đè; rỗng là api.telegram.org
}

func (b *botAPI) endpoint(method string) string {
	base := b.baseURL
	if base == "" {
		base = "https://api.telegram.org"
	}
	return base + "/bot" + b.token + "/" + method
}

type botAPIError struct {
	Code        int
	Description string
}

func (e *botAPIError) Error() string { return fmt.Sprintf("Bot API %d: %s", e.Code, e.Description) }

// call gửi một request Bot API. Lỗi mạng trả về để người gọi thử lại.
func (b *botAPI) call(ctx context.Context, method string, payload map[string]any, out any) error {
	body, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, b.endpoint(method), bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := b.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return err
	}
	var envelope struct {
		OK          bool            `json:"ok"`
		Result      json.RawMessage `json:"result"`
		Description string          `json:"description"`
		ErrorCode   int             `json:"error_code"`
	}
	if err := json.Unmarshal(raw, &envelope); err != nil {
		return fmt.Errorf("Bot API trả về dữ liệu lạ: %w", err)
	}
	if !envelope.OK {
		return &botAPIError{Code: envelope.ErrorCode, Description: envelope.Description}
	}
	if out != nil {
		return json.Unmarshal(envelope.Result, out)
	}
	return nil
}

// bootstrap chạy vòng long-polling cho tới khi lưu xong API credentials.
func bootstrap(ctx context.Context, root string) error {
	token := strings.TrimSpace(cfg.Get("BOT_TOKEN"))
	admin, err := strconv.ParseInt(strings.TrimSpace(cfg.Get("ADMIN_ID")), 10, 64)
	if err != nil || admin <= 0 {
		return fmt.Errorf("ADMIN_ID phải là số dương")
	}
	// Token sai là lỗi cố định: thử lại chỉ tạo vòng lặp vô ích.
	if _, err := auth.ParseBotToken(token); err != nil {
		return fmt.Errorf("BOT_TOKEN không hợp lệ: %w", err)
	}
	api := &botAPI{token: token, client: &http.Client{Timeout: 60 * time.Second}}

	var me struct {
		Username string `json:"username"`
	}
	if err := api.call(ctx, "getMe", map[string]any{}, &me); err != nil {
		return fmt.Errorf("getMe: %w", err)
	}
	fmt.Printf("[🛠] Mở https://t.me/%s và bấm /start bằng tài khoản ADMIN_ID=%d.\n", me.Username, admin)
	boot := &bootState{api: api, admin: admin, root: root}
	_ = boot.send(ctx, boot.menu(), boot.menuButtons())

	offset := 0
	for ctx.Err() == nil {
		var updates []struct {
			UpdateID int64 `json:"update_id"`
			Message  *struct {
				MessageID int64 `json:"message_id"`
				Text      string
				Chat      struct {
					ID   int64  `json:"id"`
					Type string `json:"type"`
				} `json:"chat"`
				From struct {
					ID int64 `json:"id"`
				} `json:"from"`
			} `json:"message"`
			Callback *struct {
				ID   string `json:"id"`
				Data string `json:"data"`
				From struct {
					ID int64 `json:"id"`
				} `json:"from"`
				Message *struct {
					Chat struct {
						ID   int64  `json:"id"`
						Type string `json:"type"`
					} `json:"chat"`
				} `json:"message"`
			} `json:"callback_query"`
		}
		err := api.call(ctx, "getUpdates", map[string]any{
			"offset": offset, "timeout": 25,
			"allowed_updates": []string{"message", "callback_query"},
		}, &updates)
		if err != nil {
			var apiErr *botAPIError
			if errors.As(err, &apiErr) {
				switch apiErr.Code {
				case 401, 403, 404, 409:
					return err
				}
			}
			// Mất mạng tạm thời: chờ rồi hỏi tiếp, không thoát.
			fmt.Printf("[⚠️] Bot API gián đoạn (%v); thử lại sau 2s.\n", err)
			select {
			case <-ctx.Done():
			case <-time.After(2 * time.Second):
			}
			continue
		}
		for _, update := range updates {
			offset = int(update.UpdateID) + 1
			done := false
			switch {
			case update.Callback != nil && boot.authorized(update.Callback.From.ID, update.Callback.Message.Chat.ID, update.Callback.Message.Chat.Type):
				done = boot.handleCallback(ctx, update.Callback.ID, update.Callback.Data)
			case update.Message != nil && boot.authorized(update.Message.From.ID, update.Message.Chat.ID, update.Message.Chat.Type):
				done = boot.handleText(ctx, update.Message.MessageID, update.Message.Text)
			}
			if done {
				// Xác nhận đã đọc hết batch trước khi đổi transport.
				_ = api.call(ctx, "getUpdates", map[string]any{"offset": offset, "timeout": 0}, nil)
				return nil
			}
		}
	}
	return ctx.Err()
}

// bootState là máy trạng thái hai bước: API_ID rồi API_HASH.
type bootState struct {
	api   *botAPI
	admin int64
	root  string
	step  string // "" | "api_id" | "api_hash"
	id    string
}

func (b *bootState) authorized(from, chat int64, kind string) bool {
	return kind == "private" && from == b.admin && chat == b.admin
}

func (b *bootState) menu() string {
	if cfg.Lang() == "en" {
		return bootstrapMenuEN
	}
	return bootstrapMenu
}

func (b *bootState) menuButtons() [][]tgButton {
	enter := "1️⃣ Nhập API_ID / API_HASH"
	if cfg.Lang() == "en" {
		enter = "1️⃣ Enter API_ID / API_HASH"
	}
	return [][]tgButton{
		{{Text: enter, Data: "bootstrap_api"}},
		{{Text: "🌐 my.telegram.org/apps", URL: "https://my.telegram.org/apps"}},
		{
			{Text: "🇻🇳 Tiếng Việt", Data: "bootstrap_vi"},
			{Text: "🇬🇧 English", Data: "bootstrap_en"},
		},
	}
}

func (b *bootState) send(ctx context.Context, text string, buttons [][]tgButton) error {
	payload := map[string]any{
		"chat_id": b.admin, "text": text, "parse_mode": "HTML",
		"disable_notification": true, "disable_web_page_preview": true,
	}
	if buttons != nil {
		payload["reply_markup"] = map[string]any{"inline_keyboard": buttons}
	}
	return b.api.call(ctx, "sendMessage", payload, nil)
}

func (b *bootState) handleCallback(ctx context.Context, queryID, data string) bool {
	_, _ = callAnswer(ctx, b.api, queryID, "")
	switch data {
	case "bootstrap_api":
		b.step, b.id = "api_id", ""
		b.text(ctx, "🆔 <b>Bước 1/2:</b> Gửi <b>API_ID</b> (số dương từ my.telegram.org/apps):",
			"🆔 <b>Step 1/2:</b> Send your <b>API_ID</b> (a positive number from my.telegram.org/apps):")
	case "bootstrap_vi", "bootstrap_en":
		lang := map[string]string{"bootstrap_vi": "vi", "bootstrap_en": "en"}[data]
		if err := cfg.Set(map[string]string{"LANGUAGE": lang}); err != nil {
			b.text(ctx, "❌ Không ghi được .env: <code>"+esc(err.Error())+"</code>", "")
			return false
		}
		_ = b.send(ctx, b.menu(), b.menuButtons())
	default:
		_ = b.send(ctx, b.menu(), b.menuButtons())
	}
	return false
}

func callAnswer(ctx context.Context, api *botAPI, queryID, text string) (bool, error) {
	payload := map[string]any{"callback_query_id": queryID}
	if text != "" {
		payload["text"] = text
	}
	return false, api.call(ctx, "answerCallbackQuery", payload, nil)
}

// text gửi tin theo ngôn ngữ hiện tại; rỗng là bỏ qua.
func (b *bootState) text(ctx context.Context, vi, en string) {
	msg := vi
	if cfg.Lang() == "en" && en != "" {
		msg = en
	}
	_ = b.send(ctx, msg, nil)
}

// handleText xử lý tin nhắn admin gửi: lệnh, hoặc dữ liệu của bước đang chờ.
func (b *bootState) handleText(ctx context.Context, msgID int64, raw string) bool {
	text := strings.TrimSpace(raw)
	if strings.HasPrefix(text, "/") {
		// Lệnh luôn mở lại menu và huỷ bước nhập, như bản Python.
		b.step, b.id = "", ""
		if strings.HasPrefix(text, "/start") || strings.HasPrefix(text, "/home") ||
			strings.HasPrefix(text, "/setup") || strings.HasPrefix(text, "/cancel") {
			_ = b.send(ctx, b.menu(), b.menuButtons())
			return false
		}
		_ = b.send(ctx, b.menu(), b.menuButtons())
		return false
	}
	if b.step == "" {
		_ = b.send(ctx, b.menu(), b.menuButtons())
		return false
	}
	// Tin chứa API key/OTP: xoá ngay, kể cả khi sai định dạng.
	_, _ = callDelete(ctx, b.api, b.admin, msgID)

	switch b.step {
	case "api_id":
		if !reAPIID.MatchString(text) {
			b.text(ctx, "⚠️ API_ID phải là số dương. Nhập lại (hoặc /cancel):",
				"⚠️ API_ID must be a positive number. Retry (or /cancel):")
			return false
		}
		if id, err := strconv.ParseInt(text, 10, 64); err != nil || id > 2147483647 {
			b.text(ctx, "⚠️ API_ID vượt giới hạn 32-bit. Kiểm tra lại trên my.telegram.org/apps:",
				"⚠️ API_ID exceeds the 32-bit range. Check my.telegram.org/apps:")
			return false
		}
		b.id, b.step = text, "api_hash"
		b.text(ctx, "🔑 <b>Bước 2/2:</b> Gửi <b>API_HASH</b> riêng (32 ký tự hex):",
			"🔑 <b>Step 2/2:</b> Send your own <b>API_HASH</b> (32 hex characters):")
	case "api_hash":
		if !reAPIHash.MatchString(text) {
			b.text(ctx, "⚠️ API_HASH cần đúng 32 ký tự hex. Nhập lại hoặc /cancel:",
				"⚠️ API_HASH must be exactly 32 hex characters. Retry or /cancel:")
			return false
		}
		// Kiểm tra trước khi lưu: lưu key sai thì lần khởi động sau bot chết
		// ngay và không còn đường nào sửa qua Telegram.
		b.text(ctx, "⏳ Đang kiểm tra API Telegram...", "⏳ Checking Telegram API credentials...")
		if err := validateAPICreds(ctx, b.id, text); err != nil {
			b.step, b.id = "", ""
			b.text(ctx, "❌ Chưa xác thực được API ("+esc(errKind(err))+"). Chưa lưu key. Kiểm tra API/mạng rồi nhập lại.",
				"❌ API validation failed ("+esc(errKind(err))+"). Keys were not saved. Check API/network and retry.")
			_ = b.send(ctx, b.menu(), b.menuButtons())
			return false
		}
		if err := cfg.Set(map[string]string{"API_ID": b.id, "API_HASH": text}); err != nil {
			b.text(ctx, "❌ Không ghi được .env. Kiểm tra quyền thư mục rồi gửi lại API_HASH.",
				"❌ Could not write .env. Check directory permissions and resend API_HASH.")
			return false
		}
		b.text(ctx, "✅ Đã lưu API vào .env. Bot chuyển sang bàn điều khiển đầy đủ sau vài giây; không cần chạy lại trên máy.",
			"✅ API credentials saved. The full dashboard appears in a few seconds; no terminal restart needed.")
		return true
	}
	return false
}

func callDelete(ctx context.Context, api *botAPI, chatID, msgID int64) (bool, error) {
	return false, api.call(ctx, "deleteMessage", map[string]any{"chat_id": chatID, "message_id": msgID}, nil)
}

// errKind chỉ nêu loại lỗi, không echo nội dung có thể chứa token/hash.
func errKind(err error) string {
	text := err.Error()
	if len(text) > 120 {
		text = text[:120]
	}
	return text
}

// validateAPICreds kiểm tra cặp API bằng một phiên bot trong RAM: không tạo
// file session, không đăng nhập tài khoản người dùng.
func validateAPICreds(ctx context.Context, apiID, apiHash string) error {
	callCtx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	client := telegram.NewClient(atoiOr(apiID, 0), apiHash, telegram.Options{
		SessionStorage: &telethonStorage{value: ""},
	})
	return client.Run(callCtx, func(ctx context.Context) error {
		if _, err := client.Auth().Bot(ctx, strings.TrimSpace(cfg.Get("BOT_TOKEN"))); err != nil {
			return err
		}
		return nil
	})
}

// runBootstrap lặp tới khi xong: mất mạng giữa bước cài đặt không được thoát.
func runBootstrap(ctx context.Context, root string) bool {
	for ctx.Err() == nil {
		err := bootstrap(ctx, root)
		if err == nil {
			// Đọc lại .env để tiến trình đang chạy thấy API vừa lưu.
			*cfg = *loadConfig(root)
			fmt.Println("[✅] Đã có API credentials, chuyển sang Helper Bot.")
			return true
		}
		if ctx.Err() != nil {
			return false
		}
		fmt.Printf("[⚠️] Bước cài đặt chưa xong (%v); thử lại sau 5s.\n", err)
		select {
		case <-ctx.Done():
			return false
		case <-time.After(5 * time.Second):
		}
	}
	return false
}
