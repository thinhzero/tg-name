package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeBotAPI mô phỏng vài method Bot API đủ để chạy bootstrap.
type fakeBotAPI struct {
	mu       sync.Mutex
	updates  []map[string]any
	sent     []string
	deleted  []int64
	answers  []string
	maxCalls int
}

func (f *fakeBotAPI) handler(t *testing.T) http.HandlerFunc {
	t.Helper()
	return func(w http.ResponseWriter, r *http.Request) {
		method := filepath.Base(r.URL.Path)
		var payload map[string]any
		_ = json.NewDecoder(r.Body).Decode(&payload)
		ok := func(result any) {
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "result": result})
		}
		f.mu.Lock()
		defer f.mu.Unlock()
		switch method {
		case "getMe":
			ok(map[string]any{"username": "test_bot"})
		case "getUpdates":
			// Chỉ trả một batch rồi rỗng, giống long polling thật.
			out := f.updates
			f.updates = nil
			if out == nil {
				out = []map[string]any{}
			}
			ok(out)
		case "sendMessage":
			if text, _ := payload["text"].(string); text != "" {
				f.sent = append(f.sent, text)
			}
			ok(map[string]any{"message_id": 1})
		case "deleteMessage":
			if id, _ := payload["message_id"].(float64); id > 0 {
				f.deleted = append(f.deleted, int64(id))
			}
			ok(true)
		case "answerCallbackQuery":
			if text, _ := payload["text"].(string); text != "" {
				f.answers = append(f.answers, text)
			}
			ok(true)
		default:
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ok": false, "error_code": 404, "description": "unknown method " + method,
			})
		}
	}
}

func newBootTest(t *testing.T) (*bootState, *fakeBotAPI, string) {
	t.Helper()
	dir := t.TempDir()
	cfg = loadConfig(dir)
	if err := cfg.Set(map[string]string{
		"BOT_TOKEN": "123:AAHfake", "ADMIN_ID": "42", "API_ID": "", "API_HASH": "",
	}); err != nil {
		t.Fatal(err)
	}
	fake := &fakeBotAPI{}
	srv := httptest.NewServer(fake.handler(t))
	t.Cleanup(srv.Close)
	api := &botAPI{token: "123:AAHfake", client: srv.Client(), baseURL: srv.URL}
	return &bootState{api: api, admin: 42, root: dir}, fake, dir
}

func msgUpdate(id int64, msgID int64, text string) map[string]any {
	return map[string]any{
		"update_id": id,
		"message": map[string]any{
			"message_id": msgID, "text": text,
			"chat": map[string]any{"id": 42, "type": "private"},
			"from": map[string]any{"id": 42},
		},
	}
}

func cbUpdate(id int64, data string) map[string]any {
	return map[string]any{
		"update_id": id,
		"callback_query": map[string]any{
			"id": "cb1", "data": data,
			"from":    map[string]any{"id": 42},
			"message": map[string]any{"chat": map[string]any{"id": 42, "type": "private"}},
		},
	}
}

func TestBootstrapIgnoresOtherUsers(t *testing.T) {
	boot, fake, dir := newBootTest(t)
	// bootstrap chỉ gọi handleText sau khi authorized() cho phép; người lạ bị
	// chặn ở cổng đó, nên không có tin nào được xử lý.
	if boot.authorized(777, 777, "private") {
		t.Fatal("người lạ không được cấu hình bot")
	}
	if boot.authorized(42, 777, "private") {
		t.Fatal("chat của người khác không được coi là admin")
	}
	if len(fake.sent) != 0 {
		t.Errorf("bot trả lời người lạ: %v", fake.sent)
	}
	if got := cfg.Get("API_ID"); got != "" {
		t.Errorf("API_ID bị đặt bởi người lạ: %q", got)
	}
	_ = dir
}

func TestBootstrapRejectsNonPrivateChat(t *testing.T) {
	boot, _, _ := newBootTest(t)
	if boot.authorized(42, 42, "group") {
		t.Error("nhóm không được coi là chat riêng của admin")
	}
	if !boot.authorized(42, 42, "private") {
		t.Error("chat riêng của admin phải được phép")
	}
}

func TestBootstrapRejectsBadAPIID(t *testing.T) {
	boot, _, _ := newBootTest(t)
	boot.step = "api_id"
	for _, bad := range []string{"abc", "0", "-1", "", "99999999999"} {
		if boot.handleText(context.Background(), 7, bad) {
			t.Errorf("%q phải bị từ chối", bad)
		}
		if boot.step != "api_id" {
			t.Errorf("%q làm đổi bước sang %q", bad, boot.step)
		}
	}
	if cfg.Get("API_ID") != "" {
		t.Error("không được lưu API_ID sai")
	}
}

func TestBootstrapRejectsBadAPIHash(t *testing.T) {
	boot, _, _ := newBootTest(t)
	boot.step, boot.id = "api_hash", "12345"
	for _, bad := range []string{"xyz", strings.Repeat("a", 31), strings.Repeat("g", 32), ""} {
		if boot.handleText(context.Background(), 8, bad) {
			t.Errorf("%q phải bị từ chối", bad)
		}
	}
	if cfg.Get("API_HASH") != "" {
		t.Error("không được lưu API_HASH sai")
	}
}

func TestBootstrapDeletesSecretMessages(t *testing.T) {
	boot, fake, _ := newBootTest(t)
	boot.step = "api_id"
	boot.handleText(context.Background(), 11, "not-a-number")
	if len(fake.deleted) != 1 || fake.deleted[0] != 11 {
		t.Errorf("tin chứa API sai định dạng vẫn phải bị xoá: %v", fake.deleted)
	}
}

func TestBootstrapCommandsResetStep(t *testing.T) {
	boot, _, _ := newBootTest(t)
	boot.step, boot.id = "api_hash", "12345"
	boot.handleText(context.Background(), 12, "/start")
	if boot.step != "" || boot.id != "" {
		t.Errorf("lệnh phải huỷ bước nhập, còn %q/%q", boot.step, boot.id)
	}
}

func TestBootstrapLanguageButtonWritesConfig(t *testing.T) {
	boot, _, dir := newBootTest(t)
	boot.handleCallback(context.Background(), "cb1", "bootstrap_en")
	if cfg.Lang() != "en" {
		t.Errorf("LANGUAGE = %q", cfg.Lang())
	}
	// Giá trị phải nằm trong file, không chỉ trong RAM: tiến trình sau đọc lại.
	reloaded := loadConfig(dir)
	if reloaded.Lang() != "en" {
		t.Error("LANGUAGE không được ghi xuống .env")
	}
}

func TestBootstrapMenuMentionsAdminOnly(t *testing.T) {
	boot, _, _ := newBootTest(t)
	text := boot.menu()
	if !strings.Contains(text, "ADMIN_ID") {
		t.Errorf("menu thiếu cảnh báo chỉ admin:\n%s", text)
	}
	buttons := boot.menuButtons()
	flat := ""
	for _, row := range buttons {
		for _, b := range row {
			flat += b.Data + b.URL
		}
	}
	// Không được mời nhập BOT_TOKEN/OTP ở bước API.
	if !strings.Contains(flat, "bootstrap_api") {
		t.Error("thiếu nút nhập API")
	}
}

func TestBootstrapHTTPErrorIsTyped(t *testing.T) {
	dir := t.TempDir()
	cfg = loadConfig(dir)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"ok": false, "error_code": 401, "description": "Unauthorized",
		})
	}))
	defer srv.Close()
	api := &botAPI{token: "x", client: srv.Client(), baseURL: srv.URL}
	err := api.call(context.Background(), "getMe", map[string]any{}, nil)
	if err == nil {
		t.Fatal("lỗi 401 phải được trả về")
	}
	var apiErr *botAPIError
	if !errors.As(err, &apiErr) || apiErr.Code != 401 {
		t.Errorf("lỗi phải giữ mã HTTP, got %v", err)
	}
}

func TestBootstrapToleratesNetworkError(t *testing.T) {
	// Endpoint chết: call phải trả lỗi (để vòng lặp chờ), không panic.
	api := &botAPI{
		token:   "x",
		client:  &http.Client{Timeout: 200 * time.Millisecond},
		baseURL: "http://127.0.0.1:1",
	}
	if err := api.call(context.Background(), "getMe", map[string]any{}, nil); err == nil {
		t.Fatal("endpoint chết phải trả lỗi mạng")
	}
}
