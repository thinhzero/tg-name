package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestResetTokenIsSingleUseAndExpires(t *testing.T) {
	token := newResetToken()
	if token == "" {
		t.Fatal("không tạo được token")
	}
	// Token chỉ dùng một lần: lần hai phải hỏng, nếu không người dùng bấm lại
	// nút cũ vẫn xoá được cấu hình.
	if !consumeResetToken(token) {
		t.Fatal("lần đầu phải thành công")
	}
	if consumeResetToken(token) {
		t.Error("lần hai phải bị từ chối")
	}
	if consumeResetToken("không-phải-token") {
		t.Error("token lạ phải bị từ chối")
	}
}

func TestResetTokenExpires(t *testing.T) {
	token := newResetToken()
	resetMu.Lock()
	resetExp = time.Now().Add(-time.Second)
	resetMu.Unlock()
	if consumeResetToken(token) {
		t.Error("token hết hạn phải bị từ chối")
	}
}

func TestApplyConfigResetKeepsOnlyCredentials(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, ".env")
	body := "API_ID=\"123\"\nAPI_HASH=\"secret\"\nBOT_TOKEN=\"tok\"\nADMIN_ID=\"42\"\n" +
		"CITY=\"Hanoi\"\nSESSION_STRING=\"abc\"\n"
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg = loadConfig(dir)
	if err := applyConfigReset(); err != nil {
		t.Fatalf("applyConfigReset: %v", err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	got := string(raw)
	if !strings.Contains(got, `BOT_TOKEN="tok"`) || !strings.Contains(got, `ADMIN_ID="42"`) {
		t.Errorf("mất credential bắt buộc:\n%s", got)
	}
	for _, gone := range []string{"API_ID", "API_HASH", "CITY", "SESSION_STRING"} {
		if strings.Contains(got, gone) {
			t.Errorf("%s chưa bị xoá:\n%s", gone, got)
		}
	}
	// Cấu hình trong bộ nhớ cũng phải về mặc định, nếu không bot chạy tiếp với
	// giá trị cũ cho tới lần khởi động sau.
	if cfg.Get("CITY") == "Hanoi" {
		t.Error("cfg trong bộ nhớ chưa được reset")
	}
}

func TestApplyConfigResetRefusesWithoutCredentials(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, ".env")
	if err := os.WriteFile(path, []byte("BOT_TOKEN=\"tok\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg = loadConfig(dir)
	// Thiếu ADMIN_ID thì reset sẽ khoá bot ra ngoài; phải từ chối và giữ file.
	if err := applyConfigReset(); err == nil {
		t.Fatal("phải từ chối khi thiếu ADMIN_ID")
	}
	raw, _ := os.ReadFile(path)
	if !strings.Contains(string(raw), "BOT_TOKEN") {
		t.Error("file .env bị ghi hỏng")
	}
}

func TestCleanupSessionFilesStaysInsideProject(t *testing.T) {
	dir := t.TempDir()
	cfg = loadConfig(dir)
	for _, name := range []string{"bot.session", "bot.session-journal", "helper_bot_session.session"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	outside := filepath.Join(t.TempDir(), "bot.session")
	if err := os.WriteFile(outside, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	cleanupSessionFiles()
	for _, name := range []string{"bot.session", "bot.session-journal", "helper_bot_session.session"} {
		if _, err := os.Stat(filepath.Join(dir, name)); err == nil {
			t.Errorf("%s chưa bị xoá", name)
		}
	}
	// File ngoài thư mục dự án không được đụng tới.
	if _, err := os.Stat(outside); err != nil {
		t.Error("xoá nhầm file ngoài thư mục dự án")
	}
}

func TestCleanupSessionFilesSkipsSymlinks(t *testing.T) {
	dir := t.TempDir()
	cfg = loadConfig(dir)
	target := filepath.Join(t.TempDir(), "real.session")
	if err := os.WriteFile(target, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "bot.session")
	if err := os.Symlink(target, link); err != nil {
		t.Skip("không tạo được symlink")
	}
	cleanupSessionFiles()
	if _, err := os.Stat(target); err != nil {
		t.Error("xoá theo symlink, mất file người dùng")
	}
}

func TestRandomCommandAddListRemove(t *testing.T) {
	dir := t.TempDir()
	cfg = loadConfig(dir)
	names := &RandomNames{path: filepath.Join(dir, "name.txt")}

	pages := randomCommand(names, "lsrandom", "", "vi")
	if len(pages) != 1 || !strings.Contains(pages[0], "trống") {
		t.Errorf("danh sách rỗng = %v", pages)
	}

	pages = randomCommand(names, "updaterandom", "một\nhai\nhai", "vi")
	if len(pages) != 1 || !strings.Contains(pages[0], "2") {
		t.Errorf("thêm trùng phải còn 2 mục: %v", pages)
	}

	pages = randomCommand(names, "updaterandom", "một", "vi")
	if !strings.Contains(pages[0], "đã có") && !strings.Contains(pages[0], "không thêm trùng") {
		t.Errorf("thêm trùng phải báo trùng: %v", pages)
	}

	entries := names.Entries()
	pages = randomCommand(names, "lsrandom", "", "vi")
	if !strings.Contains(pages[0], entries[0].UID) {
		t.Errorf("lsrandom thiếu UID: %v", pages)
	}

	pages = randomCommand(names, "rmrandom", entries[0].UID, "vi")
	if !strings.Contains(pages[0], "Đã xóa") {
		t.Errorf("xoá = %v", pages)
	}
	if len(names.Entries()) != 1 {
		t.Errorf("còn %d mục, want 1", len(names.Entries()))
	}

	pages = randomCommand(names, "rmrandom", "deadbeef", "vi")
	if !strings.Contains(pages[0], "Không tìm thấy") {
		t.Errorf("xoá UID lạ = %v", pages)
	}
}

func TestRandomCommandUsageWithoutArg(t *testing.T) {
	dir := t.TempDir()
	cfg = loadConfig(dir)
	names := &RandomNames{path: filepath.Join(dir, "name.txt")}
	for field, want := range map[string]string{
		"updaterandom": "updaterandom",
		"rmrandom":     "rmrandom",
	} {
		pages := randomCommand(names, field, "   ", "vi")
		if len(pages) != 1 || !strings.Contains(pages[0], want) {
			t.Errorf("%s không có arg = %v", field, pages)
		}
	}
}

func TestFormatRandomPagesSplitsLongLists(t *testing.T) {
	var entries []RandomEntry
	for i := 0; i < 200; i++ {
		entries = append(entries, RandomEntry{UID: "u", Text: strings.Repeat("x", 150)})
	}
	pages := formatRandomPages("title", entries)
	if len(pages) < 2 {
		t.Fatalf("không chia trang: %d", len(pages))
	}
	for _, page := range pages {
		if textUnits(page) > 3500 {
			t.Errorf("trang dài %d unit", textUnits(page))
		}
	}
}
