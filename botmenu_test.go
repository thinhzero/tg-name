package main

import (
	"os"
	"regexp"
	"strings"
	"testing"
)

// Telegram từ chối cả danh sách nếu một lệnh sai: chữ thường, 1-32 ký tự,
// chỉ a-z0-9_. Kiểm ở đây để không phải phát hiện qua log lúc chạy.
var reBotCommand = regexp.MustCompile(`^[a-z0-9_]{1,32}$`)

func TestCommandHintsAreValidTelegramCommands(t *testing.T) {
	seen := map[string]bool{}
	for _, hint := range commandHints {
		if !reBotCommand.MatchString(hint.command) {
			t.Errorf("lệnh %q không hợp lệ", hint.command)
		}
		if seen[hint.command] {
			t.Errorf("lệnh %q bị trùng", hint.command)
		}
		seen[hint.command] = true
		// Mô tả rỗng cũng làm Telegram từ chối.
		if hint.vi == "" || hint.en == "" {
			t.Errorf("lệnh %q thiếu mô tả", hint.command)
		}
		if len(hint.vi) > 256 || len(hint.en) > 256 {
			t.Errorf("mô tả %q quá dài", hint.command)
		}
	}
}

func TestSetupCommandsExistInHints(t *testing.T) {
	seen := map[string]bool{}
	for _, hint := range commandHints {
		seen[hint.command] = true
	}
	for command := range setupCommands {
		if !seen[command] {
			t.Errorf("setupCommands có %q nhưng không có trong commandHints", command)
		}
	}
}

func TestEveryCommandHintIsHandledInHelper(t *testing.T) {
	raw, err := os.ReadFile("helper.go")
	if err != nil {
		t.Fatal(err)
	}
	src := string(raw)
	start := strings.Index(src, "func (h *helper) handleMessage")
	end := strings.Index(src, "func (h *helper) messageLang")
	if start < 0 || end <= start {
		t.Fatal("không tách được thân handleMessage trong helper.go")
	}
	body := src[start:end]
	for _, hint := range commandHints {
		if !strings.Contains(body, `"`+hint.command+`"`) {
			t.Errorf("commandHints quảng cáo /%s nhưng handleMessage chưa xử lý", hint.command)
		}
	}
}
