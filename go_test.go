package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gotd/td/tg"
)

func TestTextUnitsCountsEmojiAsTwo(t *testing.T) {
	// Telegram đếm UTF-16: emoji 2 đơn vị. Đếm theo rune sẽ gửi tên quá dài và bị API từ chối.
	if got := textUnits("🌤"); got != 2 {
		t.Fatalf("textUnits(emoji) = %d, want 2", got)
	}
	if got := textUnits("abc"); got != 3 {
		t.Fatalf("textUnits(abc) = %d, want 3", got)
	}
}

func TestClipUnitsNeverSplitsSurrogatePair(t *testing.T) {
	out := clipUnits(strings.Repeat("🌤", 40), 64)
	if got := textUnits(out); got > 64 {
		t.Fatalf("clipUnits returned %d units, want <= 64", got)
	}
	if out != strings.Repeat("🌤", 32) {
		t.Fatalf("clipUnits kept %q", out)
	}
}

func TestRenderKeepsBaseNameLiteral(t *testing.T) {
	in := renderInput{
		Template: "{base_name} | {gmt} | {random}",
		BaseName: "HH {random}",
		Random:   "rest",
		City:     "Hanoi",
		Lang:     "vi",
		Now:      time.Date(2026, 11, 22, 12, 0, 0, 0, time.UTC),
	}
	first, last := renderProfileName(in)
	if first != "HH {random}" {
		t.Fatalf("first = %q, want literal base name", first)
	}
	if last != "| GMT +0 | rest" {
		t.Fatalf("last = %q", last)
	}
}

func TestParseAfkArgs(t *testing.T) {
	cases := []struct {
		arg    string
		secs   int
		reason string
		fails  bool
	}{
		{"", 10, "", false},
		{"30s đi ngủ", 30, "đi ngủ", false},
		{"2m busy", 120, "busy", false},
		{"1h", 3600, "", false},
		{"45", 45, "", false},
		{"đi ngủ", 10, "đi ngủ", false},
		{"0s", 0, "", true},
		{"25h", 0, "", true},
		{"-5", 0, "", true},
		{"1.5m", 0, "", true},
	}
	for _, c := range cases {
		secs, reason, err := parseAfkArgs(c.arg)
		if c.fails {
			if err == nil {
				t.Errorf("parseAfkArgs(%q) expected error", c.arg)
			}
			continue
		}
		if err != nil {
			t.Errorf("parseAfkArgs(%q) error: %v", c.arg, err)
			continue
		}
		if secs != c.secs || reason != c.reason {
			t.Errorf("parseAfkArgs(%q) = (%d, %q), want (%d, %q)", c.arg, secs, reason, c.secs, c.reason)
		}
	}
}

func TestConfigSetKeepsCommentsAndIsAtomic(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, ".env")
	if err := os.WriteFile(path, []byte("API_ID=\"123\"  # giữ chú thích\nCITY=\"a # b\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	c := loadConfig(dir)
	if err := c.Set(map[string]string{"API_ID": "999", "CITY": "Hanoi"}); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), "# giữ chú thích") {
		t.Fatalf("trailing comment lost: %q", raw)
	}
	if c.Get("CITY") != "Hanoi" {
		t.Fatalf("CITY = %q, want Hanoi", c.Get("CITY"))
	}
	// Không để lại file tạm.
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".env-") {
			t.Fatalf("temp file left behind: %s", e.Name())
		}
	}
}

func TestWeatherIconPicksStorm(t *testing.T) {
	if got := weatherIcon("dông và sấm sét"); got != "⛈️" {
		t.Fatalf("weatherIcon(storm) = %q", got)
	}
	if got := weatherIcon("mưa nhỏ"); got != "🌦️" {
		t.Fatalf("weatherIcon(rain) = %q", got)
	}
}

func TestTo24h(t *testing.T) {
	for in, want := range map[string]string{
		"06:00 PM": "18:00",
		"12:00 AM": "00:00",
		"bad":      "bad",
	} {
		if got := to24h(in); got != want {
			t.Errorf("to24h(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestStripComment(t *testing.T) {
	cases := map[string]string{
		`"value" # note`: `"value" `,
		`a#b`:            `a#b`,
		`"a # b"`:        `"a # b"`,
	}
	for in, want := range cases {
		if got := stripComment(in); got != want {
			t.Errorf("stripComment(%q) = %q, want %q", in, got, want)
		}
	}
}

// Mọi lệnh trong regex phải có nhánh xử lý, nếu không gõ lệnh sẽ không phản hồi gì.
func TestI18nEveryKeyHasBothLanguages(t *testing.T) {
	// i18n.json dùng chung với bản Python: một key thiếu bản dịch sẽ hiện tiếng Việt
	// giữa giao diện tiếng Anh, hoặc ngược lại, mà không ai thấy lỗi.
	if len(data.Texts) == 0 {
		t.Fatal("i18n.json không nạp được")
	}
	for key, byLang := range data.Texts {
		for _, lang := range []string{"vi", "en"} {
			if strings.TrimSpace(byLang[lang]) == "" {
				t.Errorf("key %q thiếu bản dịch %q", key, lang)
			}
		}
		if len(byLang) != 2 {
			t.Errorf("key %q có ngôn ngữ lạ: %v", key, byLang)
		}
	}
}

func TestI18nWeekdayAndMonthMatchPythonOrder(t *testing.T) {
	// Python: 0 = Thứ Hai. Go time.Weekday: 0 = Chủ Nhật; render.go tự đổi.
	if got := weekday(0, "vi", false); got != "Thứ Hai" {
		t.Errorf("weekday(0, vi) = %q, want Thứ Hai", got)
	}
	if got := weekday(6, "en", true); got != "Sun" {
		t.Errorf("weekday(6, en, short) = %q, want Sun", got)
	}
	if got := monthName(1, "vi"); got != "Tháng 1" {
		t.Errorf("monthName(1, vi) = %q", got)
	}
	if got := monthName(12, "en"); got != "December" {
		t.Errorf("monthName(12, en) = %q", got)
	}
}

func TestEveryCommandHasHandler(t *testing.T) {
	src := readSelf(t, "commands.go")
	names := reCommand.FindStringSubmatch("." + strings.Join(extractCases(src), "|"))
	_ = names
	body := src[strings.Index(src, "func (cc *commandContext) runCommand"):]
	body = body[:strings.Index(body, "\nfunc ")]
	for _, cmd := range extractCases(src) {
		if !strings.Contains(body, `"`+cmd+`"`) {
			t.Errorf("command %q in regex but no handler case", cmd)
		}
	}
}

func extractCases(src string) []string {
	// Lấy danh sách lệnh từ chính regex đã compile: reCommand.String().
	re := reCommand.String()
	start := strings.Index(re, "(help|")
	if start < 0 {
		return nil
	}
	start += 1
	end := strings.Index(re[start:], ")")
	if end < 0 {
		return nil
	}
	return strings.Split(re[start:start+end], "|")
}

func readSelf(t *testing.T, name string) string {
	t.Helper()
	data, err := os.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestRunForeverRetriesNetworkErrors(t *testing.T) {
	// Rớt mạng phải thử lại, không được bỏ cuộc như session chết.
	oldMin := minBackoff
	minBackoff = time.Millisecond
	defer func() { minBackoff = oldMin }()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	attempts := 0
	err := runForever(ctx, func(ctx context.Context) error {
		attempts++
		if attempts == 3 {
			cancel()
			return nil
		}
		return errors.New("connection reset by peer")
	})
	if err != nil {
		t.Fatalf("runForever returned %v, want nil after cancel", err)
	}
	if attempts < 3 {
		t.Fatalf("runForever attempted %d times, want at least 3", attempts)
	}
}

func TestRunForeverStopsOnDeadSession(t *testing.T) {
	// Session chết không tự khỏi: thử lại chỉ tốn request, phải trả lỗi ngay.
	attempts := 0
	err := runForever(context.Background(), func(ctx context.Context) error {
		attempts++
		return errSessionInvalid
	})
	if !errors.Is(err, errSessionInvalid) {
		t.Fatalf("runForever returned %v, want errSessionInvalid", err)
	}
	if attempts != 1 {
		t.Fatalf("runForever attempted %d times, want 1", attempts)
	}
}

func TestNextBackoffCapsAtMax(t *testing.T) {
	if got := nextBackoff(minBackoff); got != 2*minBackoff {
		t.Fatalf("nextBackoff(%s) = %s", minBackoff, got)
	}
	if got := nextBackoff(maxBackoff); got != maxBackoff {
		t.Fatalf("nextBackoff(max) = %s, want %s", got, maxBackoff)
	}
	if got := nextBackoff(20 * time.Second); got != maxBackoff {
		t.Fatalf("nextBackoff(20s) = %s, want %s", got, maxBackoff)
	}
}

func TestParseHTMLTurnsTagsIntoEntities(t *testing.T) {
	// Telegram không hiểu HTML trong text: không parse thì người dùng đọc thấy "<b>".
	plain, entities := parseHTML("<b>Đã cập nhật</b> <code>tên</code>")
	if plain != "Đã cập nhật tên" {
		t.Fatalf("text = %q", plain)
	}
	if len(entities) != 2 {
		t.Fatalf("entities = %d, want 2", len(entities))
	}
	if _, ok := entities[0].(*tg.MessageEntityBold); !ok {
		t.Errorf("entity 0 = %T, want bold", entities[0])
	}
	if _, ok := entities[1].(*tg.MessageEntityCode); !ok {
		t.Errorf("entity 1 = %T, want code", entities[1])
	}
}

func TestParseHTMLOnBrokenMarkupStillSendsText(t *testing.T) {
	plain, _ := parseHTML("<b>chưa đóng")
	if plain == "" {
		t.Fatal("HTML hỏng làm mất toàn bộ nội dung")
	}
}
