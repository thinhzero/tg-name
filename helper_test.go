package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gotd/td/tg"
)

func TestSplitCommandHandlesBotSuffixAndArgs(t *testing.T) {
	// Người dùng thường bấm nút gợi ý lệnh: Telegram gửi kèm "@BotName".
	cases := []struct{ in, field, arg string }{
		{"/start", "start", ""},
		{"/start@MyBot", "start", ""},
		{"/setname@MyBot Hzz Monet", "setname", "Hzz Monet"},
		{"/afk 30s đi ngủ", "afk", "30s đi ngủ"},
		{"hello", "", ""},
		{"/", "", ""},
	}
	for _, c := range cases {
		field, arg := splitCommand(c.in)
		if field != c.field || arg != c.arg {
			t.Errorf("splitCommand(%q) = (%q, %q), want (%q, %q)", c.in, field, arg, c.field, c.arg)
		}
	}
}

func TestKeyboardRowsSkipEmptyAndCarryCallbackData(t *testing.T) {
	kb := keyboard(
		[]btn{{"A", "a"}},
		nil,
		[]btn{{"B", "b"}, {"C", "c"}},
	)
	markup, ok := kb.(*tg.ReplyInlineMarkup)
	if !ok {
		t.Fatalf("keyboard trả %T, want *tg.ReplyInlineMarkup", kb)
	}
	if len(markup.Rows) != 2 {
		t.Fatalf("rows = %d, want 2 (hàng rỗng phải bị bỏ)", len(markup.Rows))
	}
	callback, ok := markup.Rows[0].Buttons[0].Type.(*tg.InlineButtonTypeCallback)
	if !ok {
		t.Fatalf("nút = %T", markup.Rows[0].Buttons[0].Type)
	}
	if string(callback.Data) != "a" {
		t.Errorf("callback data = %q, want a", callback.Data)
	}
}

func TestAutostartShellQuoteSurvivesSpacesAndQuotes(t *testing.T) {
	// Đường dẫn có dấu cách hoặc nháy sẽ làm hỏng unit/crontab nếu không bọc.
	if got := shellQuote("/home/my dir/tgname"); got != "'/home/my dir/tgname'" {
		t.Errorf("shellQuote = %q", got)
	}
	if got := shellQuote("a'b"); got != `'a'\''b'` {
		t.Errorf("shellQuote(nháy) = %q", got)
	}
	if got := shellQuote(""); got != "''" {
		t.Errorf("shellQuote(rỗng) = %q", got)
	}
}

func TestAutostartStatusIgnoresBackendsNotEnabled(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("PREFIX", "")
	// Không có file unit, không có script Termux, crontab không tồn tại trong
	// môi trường test: trạng thái phải là "chưa bật", không phải đoán bừa.
	if got := autostartStatus(); got != "" {
		t.Errorf("autostartStatus() = %q, want rỗng", got)
	}
}

func TestAutostartStatusReadsSystemdSymlink(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	unit := filepath.Join(home, ".config", "systemd", "user", unitName)
	wants := filepath.Join(home, ".config", "systemd", "user", "default.target.wants", unitName)
	if err := os.MkdirAll(filepath.Dir(wants), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(unit, []byte("[Unit]\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(unit, wants); err != nil {
		t.Fatal(err)
	}
	if got := autostartStatus(); got != "systemd" {
		t.Errorf("autostartStatus() = %q, want systemd", got)
	}
}

func TestUnitTextRunsTheBinaryNotPython(t *testing.T) {
	// Bản Python ghi ExecStart=python name.py; bản Go phải chạy chính binary,
	// nếu không autostart sẽ khởi động lại runtime đã bị xoá.
	text := unitText()
	if strings.Contains(text, "name.py") || strings.Contains(text, "python") {
		t.Fatalf("unit nhắc tới Python:\n%s", text)
	}
	if !strings.Contains(text, "Restart=always") {
		t.Errorf("unit thiếu Restart=always:\n%s", text)
	}
	if !strings.Contains(text, "WorkingDirectory=") {
		t.Errorf("unit thiếu WorkingDirectory:\n%s", text)
	}
}

func TestPreviewPartsKeepsBaseNameWhole(t *testing.T) {
	cfg = loadConfig(t.TempDir())
	cfg.Set(map[string]string{
		"BASE_NAME":   "HzzMonet",
		"NAME_FORMAT": "{base_name} | HH:mm",
	})
	engineRef = NewEngine()
	engineRef.names = &RandomNames{path: filepath.Join(t.TempDir(), "name.txt")}

	first, last, bio := previewParts("", "", Weather{}, Music{})
	if first != "HzzMonet" {
		t.Errorf("first = %q, want HzzMonet", first)
	}
	if strings.HasPrefix(last, "HzzMonet") {
		t.Errorf("last lặp lại tên: %q", last)
	}
	if bio == "" {
		t.Error("bio rỗng")
	}
}

func TestPeerIDOfRoundTripsWithLogPeer(t *testing.T) {
	// .loghere lưu peerIDOf(msg.PeerID), còn chatLog giải mã bằng logPeer: hai
	// chiều phải khớp cho cả user, nhóm thường và supergroup/channel.
	peers := []tg.PeerClass{
		&tg.PeerUser{UserID: 42},
		&tg.PeerChat{ChatID: 42},
		&tg.PeerChannel{ChannelID: 1234567890},
	}
	for _, want := range peers {
		id := peerIDOf(want)
		got := logPeer(id)
		if fmt.Sprintf("%#v", got) != fmt.Sprintf("%#v", want) {
			t.Errorf("peer %#v -> id %d -> %#v", want, id, got)
		}
	}
	// Nhóm có ChatID trùng ADMIN_ID phải mang dấu âm để isAdmin không nhận nhầm.
	h := &helper{admin: 42}
	if h.isAdmin(peerIDOf(&tg.PeerChat{ChatID: 42})) {
		t.Fatal("nhóm có ChatID == ADMIN_ID không được qua cổng isAdmin")
	}
}

func TestSentMessageIDExtractsAllUpdateShapes(t *testing.T) {
	if got := sentMessageID(&tg.UpdateShortSentMessage{ID: 77}); got != 77 {
		t.Errorf("UpdateShortSentMessage = %d, want 77", got)
	}
	ch := &tg.Updates{Updates: []tg.UpdateClass{
		&tg.UpdateNewChannelMessage{Message: &tg.Message{ID: 88}},
	}}
	if got := sentMessageID(ch); got != 88 {
		t.Errorf("UpdateNewChannelMessage = %d, want 88", got)
	}
	mid := &tg.Updates{Updates: []tg.UpdateClass{&tg.UpdateMessageID{ID: 99}}}
	if got := sentMessageID(mid); got != 99 {
		t.Errorf("UpdateMessageID = %d, want 99", got)
	}
}

func TestHelperPauseResumeToggleAndCancel(t *testing.T) {
	cfg = loadConfig(t.TempDir())
	e := NewEngine()
	e.running = true
	h := &helper{engine: e, admin: 42}

	h.handleMessage(&botUser{text: "/pause"})
	if !e.paused {
		t.Fatal("/pause phải đặt paused=true")
	}
	h.handleMessage(&botUser{text: "/resume"})
	if e.paused {
		t.Fatal("/resume phải đặt paused=false")
	}
	// toggleEngine phải đảo qua lại được, không kẹt ở paused=true.
	h.toggleEngine(&botUser{queryID: 1}, "vi")
	if !e.paused {
		t.Fatal("toggleEngine lần 1 phải tạm dừng")
	}
	h.toggleEngine(&botUser{queryID: 1}, "vi")
	if e.paused {
		t.Fatal("toggleEngine lần 2 phải chạy lại")
	}
	// /cancel phải hủy cả dialog đang mở lẫn login wizard.
	h.handleMessage(&botUser{text: "/setname"})
	if h.dlg.current() != dlgName {
		t.Fatal("/setname không tham số phải mở dlgName")
	}
	h.handleMessage(&botUser{text: "/cancel"})
	if h.dlg.current() != dlgNone {
		t.Fatal("/cancel phải xóa trạng thái dialog")
	}
	h.handleMessage(&botUser{text: "/login"})
	if h.login.current() != loginPhone {
		t.Fatal("/login phải mở bước nhập SĐT")
	}
	h.handleMessage(&botUser{text: "/cancel"})
	if h.login.current() != loginIdle {
		t.Fatal("/cancel phải hủy bước đăng nhập")
	}
}

func TestIsLogOwnerAllowsAdminAndUserbotOnly(t *testing.T) {
	e := NewEngine()
	e.accountID = 100
	h := &helper{engine: e, admin: 42}
	if !h.isLogOwner(42) || !h.isLogOwner(100) {
		t.Fatal("admin và chủ userbot phải bấm được bảng log")
	}
	if h.isLogOwner(999) || h.isLogOwner(-42) || h.isLogOwner(0) {
		t.Fatal("người lạ không được bấm bảng log")
	}
}
