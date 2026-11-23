package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func TestSafeFilenameStripsPathsAndControlChars(t *testing.T) {
	// Tên từ server là dữ liệu không tin được: "..%2F..%2Fetc%2Fpasswd" không
	// được ghi ra ngoài thư mục tạm.
	cases := map[string]string{
		"../../etc/passwd":          "passwd",
		`C:\Windows\system32\a.exe`: "a.exe",
		"a\x00b.txt":                "ab.txt",
		"  ..hidden..  ":            "hidden",
		"bad<>name|?.bin":           "bad__name__.bin",
		"":                          "download.bin",
		"....":                      "download.bin",
	}
	for in, want := range cases {
		if got := safeFilename(in); got != want {
			t.Errorf("safeFilename(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestSafeFilenameTruncatesLongUnicodeSafely(t *testing.T) {
	// Cắt giữa một rune sẽ tạo tên file hỏng.
	name := strings.Repeat("ế", 400)
	got := safeFilename(name)
	if len(got) > transferNameLimit+4 {
		t.Errorf("quá dài: %d byte", len(got))
	}
	if !strings.HasPrefix(got, "ế") {
		t.Errorf("mất nội dung: %q", got)
	}
}

func TestReadableSizeAndTime(t *testing.T) {
	cases := map[int64]string{0: "0.0 B", 999: "999.0 B", 1024: "1.0 KiB", 1536: "1.5 KiB", 1048576: "1.0 MiB"}
	for in, want := range cases {
		if got := readableSize(in); got != want {
			t.Errorf("readableSize(%d) = %q, want %q", in, got, want)
		}
	}
	if got := readableTime(3661); got != "01:01:01" {
		t.Errorf("readableTime(3661) = %q", got)
	}
	if got := readableTime(-1); got != "?" {
		t.Errorf("readableTime(-1) = %q, want ?", got)
	}
}

func TestCheckTransferURLRejectsInternalAndBadSchemes(t *testing.T) {
	// SSRF: bot chạy trên VPS, link nội bộ dẫn tới metadata service.
	for _, in := range []string{
		"file:///etc/passwd", "ftp://example.com/a", "http://127.0.0.1/a",
		"http://localhost/a", "http://10.0.0.1:8080/", "http://169.254.169.254/latest/meta-data/",
		"http://user:pass@example.com/", "http://[::1]/", "not-a-url", "",
	} {
		if got, err := checkTransferURL(in); err == nil {
			t.Errorf("checkTransferURL(%q) = %q, phải bị từ chối", in, got)
		}
	}
	if _, err := checkTransferURL("https://example.com/file.zip"); err != nil {
		t.Errorf("URL công khai bị từ chối: %v", err)
	}
}

func TestDownloadToWritesFileAndReportsProgress(t *testing.T) {
	if !isLinuxOrAndroid() {
		t.Skip("cần linux")
	}
	body := strings.Repeat("x", 150000)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Disposition", `attachment; filename="data.bin"`)
		w.Header().Set("Content-Length", "150000")
		_, _ = w.Write([]byte(body))
	}))
	defer server.Close()

	dir := t.TempDir()
	var lastDone int64
	progress := newTransferProgress(func(string) { lastDone = 1 }, "vi")
	// httptest nghe trên 127.0.0.1: safeDial sẽ chặn, nên bỏ dialer để test
	// phần ghi file. Kiểm tra chặn SSRF nằm ở TestCheckTransferURL.
	name, size, err := downloadToWithClient(context.Background(), server.URL, dir, progress, server.Client())
	if err != nil {
		t.Fatalf("downloadTo: %v", err)
	}
	if name != "data.bin" {
		t.Errorf("name = %q, want data.bin", name)
	}
	if size != int64(len(body)) {
		t.Errorf("size = %d, want %d", size, len(body))
	}
	if lastDone != 1 {
		t.Error("không có báo tiến độ")
	}
	data, err := os.ReadFile(filepath.Join(dir, name))
	if err != nil {
		t.Fatal(err)
	}
	if len(data) != len(body) {
		t.Errorf("file dài %d, want %d", len(data), len(body))
	}
}

func TestDownloadToRejectsOversizedBody(t *testing.T) {
	if !isLinuxOrAndroid() {
		t.Skip("cần linux")
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		// Khai báo Content-Length vượt giới hạn: phải bị chặn trước khi tải.
		w.Header().Set("Content-Length", strconv.Itoa(transferMaxSize+1))
		_, _ = w.Write(make([]byte, 1024))
	}))
	defer server.Close()

	dir := t.TempDir()
	progress := newTransferProgress(func(string) {}, "vi")
	// Content-Length khai báo lớn hơn giới hạn phải bị chặn trước khi tải.
	_, _, err := downloadToWithClient(context.Background(), server.URL, dir, progress, server.Client())
	if err == nil {
		t.Error("phải chặn khi vượt giới hạn")
	}
}

func TestTransferErrorTextMapsReasons(t *testing.T) {
	cfg = loadConfig(t.TempDir())
	if got := transferErrorText(errUnsafeURL, "vi"); got != tr("vi", "transfer_unsafe") {
		t.Errorf("unsafe = %q", got)
	}
	if got := transferErrorText(context.Canceled, "en"); got != tr("en", "transfer_cancelled") {
		t.Errorf("cancelled = %q", got)
	}
	if got := transferErrorText(context.DeadlineExceeded, "vi"); got != tr("vi", "transfer_timeout") {
		t.Errorf("timeout = %q", got)
	}
	if got := transferErrorText(errString("too_large"), "vi"); !strings.Contains(got, "100.0 MiB") {
		t.Errorf("too_large = %q, want nhắc giới hạn", got)
	}
	if got := transferErrorText(errString("empty_file"), "vi"); got != tr("vi", "transfer_empty") {
		t.Errorf("empty = %q", got)
	}
}

type errString string

func (e errString) Error() string { return string(e) }

func TestTransferProgressFormatsAndThrottles(t *testing.T) {
	cfg = loadConfig(t.TempDir())
	var messages []string
	p := newTransferProgress(func(text string) { messages = append(messages, text) }, "vi")
	p.filename = "a.bin"
	p.update(500, 1000)
	p.update(600, 1000) // trong 2 giây: phải bị bỏ
	if len(messages) != 1 {
		t.Fatalf("messages = %d, want 1 (lần hai bị throttle)", len(messages))
	}
	if !strings.Contains(messages[0], "50.0%") {
		t.Errorf("thiếu phần trăm: %s", messages[0])
	}
	if !strings.Contains(messages[0], "a.bin") {
		t.Errorf("thiếu tên file: %s", messages[0])
	}
	// Chuyển sang upload phải gửi ngay, không chờ hết 2 giây.
	p.setPhase("upload")
	p.update(0, 1000)
	if len(messages) != 2 {
		t.Errorf("messages = %d, want 2", len(messages))
	}
}
