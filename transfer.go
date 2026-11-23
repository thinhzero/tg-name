package main

// /l: tải link trực tiếp rồi gửi file vào chat. Bản Python dùng aiohttp +
// Telethon send_file; bản Go dùng net/http (cùng kiểm tra SSRF) + gotd uploader.

import (
	"context"
	"errors"
	"fmt"
	"io"
	"mime"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/gotd/td/telegram/uploader"
	"github.com/gotd/td/tg"
)

const (
	transferMaxSize   = 100 * 1024 * 1024
	transferTimeout   = 300 * time.Second
	transferChunkSize = 65536
	transferNameLimit = 180
)

var (
	reBadFilename = regexp.MustCompile(`[<>:"|?*]`)
	transferMu    sync.Mutex
	transferJob   *transferState
)

// transferState cho phép /cancel dừng tác vụ đang chạy.
type transferState struct {
	cancel context.CancelFunc
}

// readableSize đổi byte sang đơn vị người đọc được.
func readableSize(size int64) string {
	value := float64(size)
	if value < 0 {
		value = 0
	}
	for _, unit := range []string{"B", "KiB", "MiB", "GiB", "TiB"} {
		if value < 1024 || unit == "TiB" {
			return fmt.Sprintf("%.1f %s", value, unit)
		}
		value /= 1024
	}
	return "0.0 B"
}

func readableTime(seconds float64) string {
	if seconds < 0 {
		return "?"
	}
	total := int(seconds)
	return fmt.Sprintf("%02d:%02d:%02d", total/3600, total%3600/60, total%60)
}

// safeFilename bỏ đường dẫn, ký tự điều khiển và ký tự cấm để tên file không
// thoát khỏi thư mục tạm.
func safeFilename(value string) string {
	value = strings.ReplaceAll(value, "\\", "/")
	if idx := strings.LastIndex(value, "/"); idx >= 0 {
		value = value[idx+1:]
	}
	var b strings.Builder
	for _, r := range value {
		if unicode.IsControl(r) {
			continue
		}
		b.WriteRune(r)
	}
	value = strings.Trim(reBadFilename.ReplaceAllString(b.String(), "_"), " .")
	if len(value) > transferNameLimit {
		value = strings.ToValidUTF8(value[:transferNameLimit], "")
	}
	if value == "" {
		return "download.bin"
	}
	return value
}

// guessFilename ưu tiên Content-Disposition, sau đó tên trong URL.
func guessFilename(rawURL string, header http.Header) string {
	if disposition := header.Get("Content-Disposition"); disposition != "" && len(disposition) <= 4096 {
		if _, params, err := mime.ParseMediaType(disposition); err == nil {
			if name := params["filename"]; name != "" {
				return safeFilename(name)
			}
		}
	}
	if parsed, err := urlPath(rawURL); err == nil {
		return safeFilename(parsed)
	}
	return "download.bin"
}

func urlPath(rawURL string) (string, error) {
	req, err := http.NewRequest(http.MethodGet, rawURL, nil)
	if err != nil {
		return "", err
	}
	path := req.URL.Path
	if idx := strings.LastIndex(path, "/"); idx >= 0 {
		path = path[idx+1:]
	}
	return path, nil
}

// transferClient giống rdapClient: chặn IP nội bộ ở tầng dial.
func transferClient() *http.Client {
	return &http.Client{
		Transport: &http.Transport{
			DialContext:         safeDial,
			TLSHandshakeTimeout: 10 * time.Second,
			DisableKeepAlives:   true,
		},
		Timeout: transferTimeout,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}

// checkTransferURL chỉ nhận http/https tuyệt đối, không userinfo, không IP nội bộ.
func checkTransferURL(raw string) (string, error) {
	req, err := http.NewRequest(http.MethodGet, raw, nil)
	if err != nil {
		return "", errUnsafeURL
	}
	if req.URL.Scheme != "http" && req.URL.Scheme != "https" {
		return "", errUnsafeURL
	}
	if req.URL.User != nil || req.URL.Host == "" {
		return "", errUnsafeURL
	}
	host := strings.TrimSuffix(strings.ToLower(req.URL.Hostname()), ".")
	if host == "localhost" || strings.HasSuffix(host, ".localhost") ||
		strings.HasSuffix(host, ".local") || strings.HasSuffix(host, ".internal") {
		return "", errUnsafeURL
	}
	if ip := net.ParseIP(host); ip != nil && !publicAddress(ip) {
		return "", errUnsafeURL
	}
	return req.URL.String(), nil
}

// downloadTo tải file vào thư mục tạm, cập nhật tiến độ, trả tên file và số byte.
func downloadTo(ctx context.Context, rawURL, dir string, progress *transferProgress) (string, int64, error) {
	return downloadToWithClient(ctx, rawURL, dir, progress, transferClient())
}

// downloadToWithClient tách client ra để test được với httptest (127.0.0.1).
func downloadToWithClient(ctx context.Context, rawURL, dir string, progress *transferProgress, client *http.Client) (string, int64, error) {
	url := rawURL
	var resp *http.Response
	for hop := 0; hop < rdapMaxHops; hop++ {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
		if err != nil {
			return "", 0, errUnsafeURL
		}
		resp, err = client.Do(req)
		if err != nil {
			if errors.Is(err, errUnsafeURL) {
				return "", 0, errUnsafeURL
			}
			return "", 0, err
		}
		if resp.StatusCode >= 300 && resp.StatusCode < 400 {
			next := resp.Header.Get("Location")
			resp.Body.Close()
			if next == "" {
				return "", 0, fmt.Errorf("redirect không có Location")
			}
			checked, err := checkTransferURL(next)
			if err != nil {
				return "", 0, errUnsafeURL
			}
			url = checked
			continue
		}
		break
	}
	if resp == nil {
		return "", 0, fmt.Errorf("quá nhiều redirect")
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", 0, fmt.Errorf("HTTP %d", resp.StatusCode)
	}

	total := resp.ContentLength
	if total > transferMaxSize {
		return "", 0, fmt.Errorf("too_large")
	}
	name := guessFilename(url, resp.Header)
	progress.filename = name
	path := filepath.Join(dir, name)

	file, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return "", 0, err
	}
	defer file.Close()

	var written int64
	buf := make([]byte, transferChunkSize)
	for {
		n, readErr := resp.Body.Read(buf)
		if n > 0 {
			written += int64(n)
			if written > transferMaxSize {
				return "", 0, fmt.Errorf("too_large")
			}
			if _, err := file.Write(buf[:n]); err != nil {
				return "", 0, err
			}
			progress.update(written, total)
		}
		if readErr == io.EOF {
			break
		}
		if readErr != nil {
			return "", 0, readErr
		}
	}
	if written == 0 {
		return "", 0, fmt.Errorf("empty_file")
	}
	return name, written, nil
}

// uploadProgress chuyển tiến độ upload của gotd sang callback chung.
type uploadProgress struct{ report func(done, total int64) }

func (p uploadProgress) Chunk(_ context.Context, state uploader.ProgressState) error {
	p.report(state.Uploaded, state.Total)
	return nil
}

// transferText tải URL rồi gửi file. Trả thông báo cuối cho người dùng.
func transferText(ctx context.Context, api *tg.Client, peer tg.InputPeerClass, replyTo int, rawURL, lang string,
	status func(string)) string {
	if strings.TrimSpace(rawURL) == "" {
		return t(lang, "transfer_usage")
	}
	url, err := checkTransferURL(rawURL)
	if err != nil {
		return t(lang, "transfer_unsafe")
	}

	transferMu.Lock()
	if transferJob != nil {
		transferMu.Unlock()
		return t(lang, "transfer_busy")
	}
	runCtx, cancel := context.WithTimeout(ctx, transferTimeout)
	transferJob = &transferState{cancel: cancel}
	transferMu.Unlock()
	defer func() {
		transferMu.Lock()
		transferJob = nil
		transferMu.Unlock()
		cancel()
	}()

	status(t(lang, "transfer_starting"))
	dir, err := os.MkdirTemp("", "tg-name-transfer-")
	if err != nil {
		return t(lang, "transfer_failed")
	}
	defer os.RemoveAll(dir)

	progress := newTransferProgress(status, lang)
	name, size, err := downloadTo(runCtx, url, dir, progress)
	if err != nil {
		return transferErrorText(err, lang)
	}

	progress.setPhase("upload")
	progress.report(0, size)
	up := uploader.NewUploader(api).WithProgress(uploadProgress{report: progress.update})
	file, err := up.FromPath(runCtx, filepath.Join(dir, name))
	if err != nil {
		return transferErrorText(err, lang)
	}
	if _, err := api.MessagesSendMedia(runCtx, &tg.MessagesSendMediaRequest{
		Peer:     peer,
		Media:    &tg.InputMediaUploadedDocument{File: file, MimeType: "application/octet-stream", ForceFile: true},
		Message:  name,
		RandomID: randomID(),
		Silent:   true,
		ReplyTo:  replyToParam(replyTo),
	}); err != nil {
		return transferErrorText(err, lang)
	}
	return tf(lang, "transfer_done", map[string]string{"filename": clipTo(name, 240)})
}

func replyToParam(id int) *tg.InputReplyToMessage {
	if id <= 0 {
		return nil
	}
	return &tg.InputReplyToMessage{ReplyToMsgID: id}
}

func transferErrorText(err error, lang string) string {
	switch {
	case errors.Is(err, errUnsafeURL):
		return t(lang, "transfer_unsafe")
	case errors.Is(err, context.DeadlineExceeded):
		return t(lang, "transfer_timeout")
	case errors.Is(err, context.Canceled):
		return t(lang, "transfer_cancelled")
	}
	switch err.Error() {
	case "too_large":
		return tf(lang, "transfer_too_large", map[string]string{"limit": readableSize(transferMaxSize)})
	case "empty_file":
		return t(lang, "transfer_empty")
	}
	return t(lang, "transfer_failed")
}

// cancelTransfer dừng tác vụ đang chạy; trả true nếu có tác vụ bị huỷ.
func cancelTransfer() bool {
	transferMu.Lock()
	defer transferMu.Unlock()
	if transferJob == nil {
		return false
	}
	transferJob.cancel()
	return true
}

// transferProgress dựng tin nhắn tiến độ, giới hạn 1 lần mỗi 2 giây.
type transferProgress struct {
	status    func(string)
	lang      string
	filename  string
	phase     string
	started   time.Time
	lastEdit  time.Time
	available bool
}

func newTransferProgress(status func(string), lang string) *transferProgress {
	return &transferProgress{status: status, lang: lang, phase: "download", available: true}
}

func (p *transferProgress) report(done, total int64) { p.update(done, total) }

// setPhase đổi giai đoạn và buộc lần cập nhật kế tiếp gửi ngay, thay vì đợi
// hết 2 giây throttle.
func (p *transferProgress) setPhase(phase string) {
	p.phase = phase
	p.started = time.Now()
	p.lastEdit = time.Time{}
}

func (p *transferProgress) update(done, total int64) {
	if !p.available {
		return
	}
	now := time.Now()
	if p.started.IsZero() {
		p.started = now
	}
	// lastEdit zero = lần đầu: now.Sub(zero) tràn Duration nên phải kiểm riêng.
	if !p.lastEdit.IsZero() && now.Sub(p.lastEdit) < 2*time.Second {
		return
	}
	p.lastEdit = now
	if done < 0 {
		done = 0
	}
	if total < 0 {
		total = 0
	}

	percent := "?"
	count := 0
	if total > 0 {
		ratio := float64(done) * 100 / float64(total)
		if ratio > 100 {
			ratio = 100
		}
		percent = fmt.Sprintf("%.1f%%", ratio)
		count = int(ratio / 10)
		if count > 10 {
			count = 10
		}
	}
	bar := strings.Repeat("█", count) + strings.Repeat("─", 10-count)
	elapsed := now.Sub(p.started).Seconds()
	speed := float64(done)
	if elapsed > 1 {
		speed = float64(done) / elapsed
	}
	eta := "?"
	if total > done && speed > 0 {
		eta = readableTime(float64(total-done) / speed)
	}
	totalText := "?"
	if total > 0 {
		totalText = readableSize(total)
	}
	phaseKey := "transfer_" + p.phase
	p.status(tf(p.lang, "transfer_progress", map[string]string{
		"phase":    t(p.lang, phaseKey),
		"filename": clipTo(p.filename, 240),
		"bar":      bar,
		"percent":  percent,
		"current":  readableSize(done),
		"total":    totalText,
		"speed":    readableSize(int64(speed)),
		"elapsed":  readableTime(elapsed),
		"eta":      eta,
	}))
}

// clipTo cắt theo đơn vị UTF-16, escape HTML.
func clipTo(text string, limit int) string {
	out, _ := clippedHTML(text, limit)
	return out
}
