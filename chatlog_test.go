package main

import (
	"strings"
	"testing"

	"github.com/gotd/td/tg"
)

func TestLogSelectionsAlwaysIncludesAFK(t *testing.T) {
	cfg = loadConfig(t.TempDir())
	cfg.Set(map[string]string{"LOG_TYPES": "error"})
	kinds, _ := logSelections()
	if !kinds["afk"] {
		t.Error("AFK phải luôn bật: link tin gốc không thể tắt")
	}
	if !kinds["error"] {
		t.Error("error bị mất")
	}
	if kinds["update"] {
		t.Error("update không nằm trong LOG_TYPES")
	}
}

func TestLogSelectionsRejectsJunkTypes(t *testing.T) {
	cfg = loadConfig(t.TempDir())
	// Gõ bừa vào .env không được làm vỡ vòng lặp log.
	cfg.Set(map[string]string{"LOG_TYPES": "error,,  ,nonsense  update"})
	kinds, _ := logSelections()
	if kinds["nonsense"] {
		t.Error("loại lạ phải bị bỏ")
	}
	if !kinds["error"] || !kinds["update"] {
		t.Errorf("kinds = %v", kinds)
	}
}

func TestLogAFKFieldsDefaultToAllAndCanBeEmpty(t *testing.T) {
	cfg = loadConfig(t.TempDir())
	_, fields := logSelections()
	if len(fields) != len(afkFields) {
		t.Errorf("mặc định phải đủ %d trường, có %d", len(afkFields), len(fields))
	}

	cfg.Set(map[string]string{"LOG_AFK_FIELDS": "chat"})
	_, fields = logSelections()
	if len(fields) != 1 || !fields["chat"] {
		t.Errorf("fields = %v", fields)
	}

	// "-" là "không trường nào"; chuỗi rỗng lại quay về mặc định nên phải phân biệt.
	cfg.Set(map[string]string{"LOG_AFK_FIELDS": "-"})
	_, fields = logSelections()
	if len(fields) != 0 {
		t.Errorf("fields = %v, want rỗng", fields)
	}
}

func TestLogTargetParsesTelethonAndPlainIDs(t *testing.T) {
	cfg = loadConfig(t.TempDir())
	cases := map[string]int64{
		"":               0,
		"abc":            0,
		"-1001234567890": -1001234567890,
		"-987654321":     -987654321,
		"123456789":      123456789,
	}
	for raw, want := range cases {
		cfg.Set(map[string]string{"LOG_CHAT_ID": raw})
		if got := logTarget(); got != want {
			t.Errorf("logTarget(%q) = %d, want %d", raw, got, want)
		}
	}
}

func TestLogPeerDecodesIDForms(t *testing.T) {
	if peer, ok := logPeer(-1001234567890).(*tg.PeerChannel); !ok || peer.ChannelID != 1234567890 {
		t.Error("kênh -100... phải đổi về channel id")
	}
	if peer, ok := logPeer(-123456).(*tg.PeerChat); !ok || peer.ChatID != 123456 {
		t.Error("nhóm âm phải đổi về chat id dương")
	}
	if peer, ok := logPeer(42).(*tg.PeerUser); !ok || peer.UserID != 42 {
		t.Error("số dương là user")
	}
	if logPeer(0) != nil {
		t.Error("0 là không có đích")
	}
}

func TestMessageLinkNeedsMessageID(t *testing.T) {
	if got := messageLink(&tg.PeerChannel{ChannelID: 5}, 0); got != "" {
		t.Errorf("msgID 0 phải không có link: %q", got)
	}
	got := messageLink(&tg.PeerChannel{ChannelID: 5}, 10)
	if got != "https://t.me/c/5/10" {
		t.Errorf("link kênh = %q", got)
	}
	got = messageLink(&tg.PeerUser{UserID: 7}, 3)
	if !strings.HasPrefix(got, "tg://openmessage?user_id=7") {
		t.Errorf("link user = %q", got)
	}
}

func TestEmitDropsWhenNoTarget(t *testing.T) {
	cfg = loadConfig(t.TempDir())
	l := NewChatLog()
	if l.Emit("error", map[string]string{"action": "x"}, "") {
		t.Error("không có LOG_CHAT_ID thì phải bỏ")
	}
}

func TestEmitRequiresLinkForAFK(t *testing.T) {
	dir := t.TempDir()
	cfg = loadConfig(dir)
	cfg.Set(map[string]string{"LOG_CHAT_ID": "42"})
	l := NewChatLog()
	// AFK không có link thì vô nghĩa: không biết ai đã nhắn gì.
	if l.Emit("afk", map[string]string{"chat": "1"}, "") {
		t.Error("AFK thiếu link phải bị bỏ")
	}
	if !l.Emit("afk", map[string]string{"chat": "1"}, "https://t.me/c/1/2") {
		t.Error("AFK có link phải được xếp hàng")
	}
	l.DiscardPending()
}

func TestEmitRespectsDisabledTypes(t *testing.T) {
	cfg = loadConfig(t.TempDir())
	cfg.Set(map[string]string{"LOG_CHAT_ID": "42", "LOG_TYPES": "afk"})
	l := NewChatLog()
	if l.Emit("profile", map[string]string{"name": "x"}, "") {
		t.Error("profile bị tắt phải không gửi")
	}
}

func TestEmitRedactsSecretsInDetails(t *testing.T) {
	cfg = loadConfig(t.TempDir())
	cfg.Set(map[string]string{
		"LOG_CHAT_ID": "42", "API_HASH": "deadbeefdeadbeefdeadbeefdeadbeef",
	})
	engineRef = NewEngine()
	l := NewChatLog()
	if !l.Emit("error", map[string]string{"action": "x", "error": "hash deadbeefdeadbeefdeadbeefdeadbeef"}, "") {
		t.Fatal("phải xếp hàng")
	}
	l.mu.Lock()
	if len(l.queue) != 1 {
		l.mu.Unlock()
		t.Fatal("hàng đợi sai")
	}
	text := l.queue[0].text
	l.mu.Unlock()
	if strings.Contains(text, "deadbeefdeadbeefdeadbeefdeadbeef") {
		t.Errorf("lộ API_HASH trong log:\n%s", text)
	}
	if !strings.Contains(text, "[REDACTED]") {
		t.Errorf("thiếu [REDACTED]:\n%s", text)
	}
	l.DiscardPending()
}

func TestLogToggleCannotDisableAFKCategory(t *testing.T) {
	cfg = loadConfig(t.TempDir())
	cfg.Set(map[string]string{"LOG_CHAT_ID": "42"})
	l := NewChatLog()
	if got := l.logToggle("cat_afk", 42, "vi"); got != tr("vi", "log_afk_required") {
		t.Errorf("phải từ chối tắt AFK, got %q", got)
	}
}

func TestLogToggleEnabledSwitchesDestination(t *testing.T) {
	cfg = loadConfig(t.TempDir())
	cfg.Set(map[string]string{"LOG_CHAT_ID": "42"})
	l := NewChatLog()

	if problem := l.logToggle("enabled", 42, "vi"); problem != "" {
		t.Fatalf("tắt log: %s", problem)
	}
	if logTarget() != 0 {
		t.Errorf("LOG_CHAT_ID = %d, want 0", logTarget())
	}
	if problem := l.logToggle("enabled", 99, "vi"); problem != "" {
		t.Fatalf("bật log: %s", problem)
	}
	if logTarget() != 99 {
		t.Errorf("LOG_CHAT_ID = %d, want 99", logTarget())
	}
}

func TestLogToggleUnknownActionExpires(t *testing.T) {
	cfg = loadConfig(t.TempDir())
	l := NewChatLog()
	if got := l.logToggle("nonsense", 42, "vi"); got != tr("vi", "log_expired") {
		t.Errorf("action lạ phải hết hạn, got %q", got)
	}
}

func TestLogCommandLogHerePersistsChat(t *testing.T) {
	cfg = loadConfig(t.TempDir())
	l := NewChatLog()
	got := l.Command("loghere", "", "vi", -1001234567890)
	if !strings.Contains(got, "-1001234567890") {
		t.Errorf("thiếu đích: %s", got)
	}
	if logTarget() != -1001234567890 {
		t.Errorf("LOG_CHAT_ID = %d", logTarget())
	}
	// .unloghere ở chat khác không được tắt log.
	if got := l.Command("unloghere", "", "vi", -100999); got != tr("vi", "log_not_here") {
		t.Errorf("unloghere sai chat must be refused, got %q", got)
	}
	if logTarget() != -1001234567890 {
		t.Error("log bị tắt nhầm")
	}
	if got := l.Command("unloghere", "", "vi", -1001234567890); logTarget() != 0 {
		t.Errorf("unloghere đúng chat phải tắt: %s", got)
	}
}

func TestLogCommandRejectsBadTypes(t *testing.T) {
	cfg = loadConfig(t.TempDir())
	l := NewChatLog()
	if got := l.Command("logconfig", "nonsense", "vi", 42); got != tr("vi", "log_usage") {
		t.Errorf("loại lạ phải bị từ chối, got %q", got)
	}
	if logTarget() != 0 {
		t.Error("không được ghi cấu hình khi tham số sai")
	}
	if got := l.Command("logconfig", "error,update", "vi", 42); !strings.Contains(got, "afk") {
		t.Errorf("AFK phải luôn có trong danh sách: %s", got)
	}
}

func TestLogPanelShowsCurrentState(t *testing.T) {
	cfg = loadConfig(t.TempDir())
	cfg.Set(map[string]string{"LOG_CHAT_ID": "42", "LOG_TYPES": "error"})
	l := NewChatLog()
	text, _ := l.Panel("abc123", 42, "vi")
	for _, want := range []string{"42", "ON", "AFK", "Lỗi"} {
		if !strings.Contains(text, want) {
			t.Errorf("thiếu %q trong:\n%s", want, text)
		}
	}
	if strings.Contains(text, "Update") || strings.Contains(text, "Cập nhật code") {
		t.Errorf("update đang tắt nhưng vẫn hiện ✅:\n%s", text)
	}
}

func TestLogPanelCardsExpire(t *testing.T) {
	cfg = loadConfig(t.TempDir())
	l := NewChatLog()
	for i := 0; i < 40; i++ {
		l.Panel(randomNonce(), int64(i), "vi")
	}
	l.mu.Lock()
	count := len(l.cards)
	l.mu.Unlock()
	if count > 32 {
		t.Errorf("giữ %d bảng, tối đa 32", count)
	}
	if l.CardTarget("khong-ton-tai") != 0 {
		t.Error("nonce lạ phải trả 0")
	}
}
