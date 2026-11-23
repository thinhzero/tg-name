package main

import (
	"path/filepath"
	"strings"
	"testing"
)

// tr là alias của t(): tham số *testing.T che mất hàm t trong test.
var tr = t

func TestRedactHidesSecretsAndCommonPatterns(t *testing.T) {
	// Output shell thường chứa `.env` hoặc token dán vào lệnh; lộ ra chat là
	// lộ quyền điều khiển bot.
	text := strings.Join([]string{
		"API_HASH=abc123secret",
		"url https://x.test/hook?token=deadbeefcafe",
		"ghp_" + strings.Repeat("A", 24),
		"bot 123456789:" + strings.Repeat("B", 35),
	}, "\n")

	got := redact(text, []string{"abc123secret"})
	for _, leak := range []string{"abc123secret", "deadbeefcafe", "ghp_AAAA", "123456789:" + "BBBB"} {
		if strings.Contains(got, leak) {
			t.Errorf("còn lộ %q trong:\n%s", leak, got)
		}
	}
	if !strings.Contains(got, "[REDACTED]") {
		t.Errorf("không có dấu che:\n%s", got)
	}
}

func TestRedactLongestValueFirst(t *testing.T) {
	// Che giá trị ngắn trước sẽ để lại phần đuôi của giá trị dài.
	got := redact("prefix-verylongsecret-suffix", []string{"verylongsecret", "longsecret"})
	if strings.Contains(got, "secret") {
		t.Errorf("còn sót phần secret: %q", got)
	}
}

func TestNormalizeShellRejectsEmptyAndNul(t *testing.T) {
	if _, err := normalizeShell("   "); err == nil {
		t.Error("lệnh rỗng phải bị từ chối")
	}
	if _, err := normalizeShell("ls\x00rm"); err == nil {
		t.Error("NUL phải bị từ chối")
	}
	if _, err := normalizeShell(strings.Repeat("a", shellMaxCmd+1)); err == nil {
		t.Error("lệnh quá dài phải bị từ chối")
	}
	got, err := normalizeShell("  { uptime }  ")
	if err != nil || got != "uptime" {
		t.Errorf("normalize = (%q, %v), want (uptime, nil)", got, err)
	}
}

func TestStripControlKeepsNewlinesAndDropsEscapes(t *testing.T) {
	in := "\x1b[31mred\x1b[0m\n\tok\x1b]0;title\x07!"
	got := stripControl(in)
	if strings.Contains(got, "\x1b") {
		t.Errorf("còn escape: %q", got)
	}
	if !strings.Contains(got, "\n\tok") {
		t.Errorf("mất newline/tab: %q", got)
	}
	if !strings.HasSuffix(got, "!") {
		t.Errorf("cắt nhầm nội dung: %q", got)
	}
}

func TestShellEnvDropsSensitiveVariables(t *testing.T) {
	t.Setenv("BOT_TOKEN", "supersecret")
	t.Setenv("MY_API_KEY", "alsosecret")
	t.Setenv("SAFE_VALUE", "keepme")
	env := shellEnv()
	joined := strings.Join(env, "\n")
	if strings.Contains(joined, "supersecret") || strings.Contains(joined, "alsosecret") {
		t.Errorf("biến nhạy cảm vẫn còn trong môi trường con")
	}
	if !strings.Contains(joined, "SAFE_VALUE=keepme") {
		t.Error("biến bình thường bị xoá oan")
	}
}

func TestClippedHTMLCountsUTF16Units(t *testing.T) {
	// Emoji chiếm 2 đơn vị UTF-16; cắt theo byte sẽ vượt giới hạn Telegram.
	out, clipped := clippedHTML(strings.Repeat("😀", 10), 6)
	if !clipped {
		t.Error("phải báo bị cắt")
	}
	if textUnits(out) > 7 {
		t.Errorf("vượt ngân sách UTF-16: %q = %d đơn vị", out, textUnits(out))
	}
	if !strings.HasSuffix(out, "…") {
		t.Errorf("thiếu dấu cắt: %q", out)
	}
}

func TestRunShellRunsAndRedacts(t *testing.T) {
	if !isLinuxOrAndroid() {
		t.Skip("chỉ chạy trên linux")
	}
	cfg = loadConfig(t.TempDir())
	result, err := runShell("echo hello")
	if err != nil {
		t.Fatalf("runShell: %v", err)
	}
	if result.returncode != 0 {
		t.Errorf("exit = %d, want 0", result.returncode)
	}
	if !strings.Contains(result.output, "hello") {
		t.Errorf("output = %q", result.output)
	}
}

func TestRunShellBusyRejectsSecondCall(t *testing.T) {
	shellMu.Lock()
	_, err := runShell("echo hi")
	shellMu.Unlock()
	if err == nil || err.Error() != "shell_busy" {
		t.Errorf("err = %v, want shell_busy", err)
	}
}

func TestFormatShellResultTruncatesLongOutput(t *testing.T) {
	cfg = loadConfig(t.TempDir())
	truncated := tr("vi", "shell_truncated")
	result := shellResult{command: "x", output: strings.Repeat("a", 5000), returncode: 0}
	got := formatShellResult(result, "vi")
	if textUnits(got) > 4000 {
		t.Errorf("tin nhắn quá dài: %d đơn vị", textUnits(got))
	}
	if !strings.Contains(got, truncated) {
		t.Error("thiếu cảnh báo bị cắt")
	}
	if !strings.HasPrefix(got, "<pre>") && !strings.Contains(got, "<pre>") {
		t.Error("output phải nằm trong <pre>")
	}
}

func TestProjectRootExists(t *testing.T) {
	// runShell đặt cwd là projectRoot; nếu rỗng lệnh sẽ chạy ở thư mục lạ.
	if !filepath.IsAbs(projectRoot()) {
		t.Errorf("projectRoot = %q, want đường dẫn tuyệt đối", projectRoot())
	}
}
