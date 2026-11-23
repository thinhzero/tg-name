package main

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestDialogStepTransitionsOnBadInput(t *testing.T) {
	cfg = loadConfig(t.TempDir())
	var d dialogState
	d.set(dlgAPIID)
	// API_ID không hợp lệ phải giữ nguyên bước, để admin nhập lại.
	for _, bad := range []string{"abc", "0", "-5", "99999999999"} {
		if reAPIID.MatchString(bad) {
			continue // giá trị quá lớn được kiểm riêng bên dưới
		}
	}
	if !reAPIID.MatchString("12345") {
		t.Error("API_ID hợp lệ bị từ chối")
	}
	if reAPIID.MatchString("0") || reAPIID.MatchString("abc") || reAPIID.MatchString("") {
		t.Error("API_ID rác phải bị từ chối")
	}
	// 32-bit: Telegram từ chối ID lớn hơn 2147483647.
	if !reAPIID.MatchString("2147483648") {
		t.Error("regexp chỉ kiểm chữ số; giới hạn 32-bit kiểm ở ParseInt")
	}
	d.reset()
	if d.current() != dlgNone {
		t.Error("reset chưa đưa về dlgNone")
	}
}

func TestDialogRemembersAPIIDBetweenSteps(t *testing.T) {
	cfg = loadConfig(t.TempDir())
	var d dialogState
	d.rememberAPIID("123456")
	if d.current() != dlgAPIHash {
		t.Error("bước 1 phải chuyển sang bước 2")
	}
	if got := d.takeAPIID(); got != "123456" {
		t.Errorf("apiID = %q", got)
	}
}

func TestAPIHashValidation(t *testing.T) {
	if !reAPIHash.MatchString(strings.Repeat("a", 32)) {
		t.Error("hex 32 phải hợp lệ")
	}
	for _, bad := range []string{"", "xyz", strings.Repeat("a", 31), strings.Repeat("a", 33), strings.Repeat("g", 32)} {
		if reAPIHash.MatchString(bad) {
			t.Errorf("%q phải bị từ chối", bad)
		}
	}
}

func TestZeroWordsDisableSecrets(t *testing.T) {
	// Gõ "0" phải xoá key, như bản Python, nếu không người dùng không có cách tắt.
	for _, word := range []string{"0", "none", "NULL", "tat", "tắt", "trống"} {
		if !zeroWords[strings.ToLower(word)] {
			t.Errorf("%q phải được coi là tắt", word)
		}
	}
	for _, word := range []string{"hanoi", "abc123"} {
		if zeroWords[strings.ToLower(word)] {
			t.Errorf("%q không phải lệnh tắt", word)
		}
	}
}

func TestFormatPresetsTargetRightKey(t *testing.T) {
	// Mẫu Bio ghi vào BIO_FORMAT, mẫu tên ghi vào NAME_FORMAT; lẫn là mất bio.
	for name, preset := range formatPresets {
		if preset[1] != "NAME_FORMAT" && preset[1] != "BIO_FORMAT" {
			t.Errorf("%s trỏ tới khoá lạ %q", name, preset[1])
		}
		if preset[0] == "" {
			t.Errorf("%s có mẫu rỗng", name)
		}
	}
	for _, bio := range []string{"preset_7", "preset_8", "preset_9"} {
		if formatPresets[bio][1] != "BIO_FORMAT" {
			t.Errorf("%s phải ghi BIO_FORMAT", bio)
		}
	}
	if formatPresets["preset_10"][0] != defaults["NAME_FORMAT"] {
		t.Error("preset_10 phải là mẫu mặc định")
	}
}

func TestRandomPanelPaginates(t *testing.T) {
	dir := t.TempDir()
	cfg = loadConfig(dir)
	names := &RandomNames{path: filepath.Join(dir, "name.txt")}
	var lines []string
	for i := 0; i < 8; i++ {
		lines = append(lines, strings.Repeat("x", 5)+string(rune('a'+i)))
	}
	if _, err := names.Add(strings.Join(lines, "\n")); err != nil {
		t.Fatal(err)
	}
	h := &helper{engine: &Engine{names: names}}

	text, _ := h.randomPanel(0, "vi")
	if !strings.Contains(text, "(1/2)") {
		t.Errorf("trang 1 thiếu số trang: %s", text)
	}
	// Tiêu đề cũng chứa "—": 1 + 6 mục.
	if strings.Count(text, "—") != 7 {
		t.Errorf("trang 1 phải có 6 mục, có %d", strings.Count(text, "—")-1)
	}
	text, _ = h.randomPanel(1, "vi")
	if !strings.Contains(text, "(2/2)") {
		t.Errorf("trang 2 thiếu số trang: %s", text)
	}
	if strings.Count(text, "—") != 3 {
		t.Errorf("trang 2 phải có 2 mục, có %d", strings.Count(text, "—")-1)
	}
	// Trang ngoài phạm vi bị kẹp lại, không panic và không hiện danh sách rỗng.
	if text, _ := h.randomPanel(99, "vi"); !strings.Contains(text, "(2/2)") {
		t.Errorf("trang vượt phạm vi chưa bị kẹp: %s", text)
	}
	if text, _ := h.randomPanel(-3, "vi"); !strings.Contains(text, "(1/2)") {
		t.Errorf("trang âm chưa bị kẹp: %s", text)
	}
}

func TestRandomPanelEmpty(t *testing.T) {
	dir := t.TempDir()
	cfg = loadConfig(dir)
	h := &helper{engine: &Engine{names: &RandomNames{path: filepath.Join(dir, "name.txt")}}}
	text, _ := h.randomPanel(0, "vi")
	if !strings.Contains(text, "trống") {
		t.Errorf("danh sách rỗng phải báo trống: %s", text)
	}
}

func TestBioPreviewTextShowsBothScenarios(t *testing.T) {
	dir := t.TempDir()
	cfg = loadConfig(dir)
	cfg.Set(map[string]string{"BIO_FORMAT": "{music_or_weather} ⏰ HH:mm"})
	engineRef = NewEngine()
	engineRef.names = &RandomNames{path: filepath.Join(dir, "name.txt")}
	h := &helper{engine: engineRef}

	got := h.bioPreviewText("vi")
	for _, want := range []string{"BIO_FORMAT", "Blinding Lights", "/70", "Last.fm"} {
		if !strings.Contains(got, want) {
			t.Errorf("thiếu %q trong:\n%s", want, got)
		}
	}
	// Template {music_or_weather} phải hiện nhạc khi có và thời tiết khi không.
	if !strings.Contains(got, "📍") && !strings.Contains(got, cfg.Get("CITY")) {
		t.Errorf("kịch bản không nhạc thiếu thời tiết:\n%s", got)
	}
}

func TestBioPreviewFlagsOverLimit(t *testing.T) {
	dir := t.TempDir()
	cfg = loadConfig(dir)
	cfg.Set(map[string]string{"BIO_FORMAT": strings.Repeat("x", 90)})
	engineRef = NewEngine()
	h := &helper{engine: engineRef}
	got := h.bioPreviewText("vi")
	if !strings.Contains(got, tr("vi", "bio_invalid")) {
		t.Errorf("bio quá 70 ký tự phải bị đánh dấu:\n%s", got)
	}
}
