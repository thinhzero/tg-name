package main

// /speedtest: gọi speedtest-cli qua HTTP, giữ nguyên các alias ẩn IP
// (.sp, .speed, .speetest) như bản Python. Không share kết quả, không gửi JSON thô.

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net"
	"regexp"
	"strings"
	"sync"
	"time"
)

var (
	speedMu       sync.Mutex
	speedCancelMu sync.Mutex
	speedCancel   context.CancelFunc
	reIPv4Any     = regexp.MustCompile(`(?:\d{1,3}\.){3}\d{1,3}`)
	reIPv6Any     = regexp.MustCompile(`[0-9a-fA-F:.]*:[0-9a-fA-F:.]+(?:%[A-Za-z0-9_-]+)?`)
	reSpeed403    = regexp.MustCompile(`(?i)\b(?:http(?: error)?[ :]+403|403 forbidden)\b`)
)

// hiddenIPs thay IP bằng [hidden] để tin nhắn không lộ hạ tầng người dùng.
func hiddenIPs(text string) string {
	text = reIPv4Any.ReplaceAllStringFunc(text, func(candidate string) string {
		if net.ParseIP(candidate) != nil {
			return "[hidden]"
		}
		return candidate
	})
	return reIPv6Any.ReplaceAllStringFunc(text, func(candidate string) string {
		if net.ParseIP(strings.SplitN(candidate, "%", 2)[0]) != nil {
			return "[hidden]"
		}
		return candidate
	})
}

// speedFailure phân loại lỗi theo thông báo đã biết; không trả nguyên văn output
// của CLI vì nó có thể chứa IP, URL hoặc token.
func speedFailure(output, lang string) (string, string) {
	text := strings.ToLower(output)
	switch {
	case reSpeed403.MatchString(text):
		return "forbidden", t(lang, "speed_failed_forbidden")
	}
	for _, marker := range []string{"certificate verify failed", "certificate_verify_failed", "sslerror", "ssl:", "tls", "certificate has expired"} {
		if strings.Contains(text, marker) {
			return "tls", t(lang, "speed_failed_tls")
		}
	}
	for _, marker := range []string{"unable to connect to servers", "no matched servers", "no servers found",
		"failed to retrieve list of speedtest servers", "cannot retrieve speedtest server list"} {
		if strings.Contains(text, marker) {
			return "servers", t(lang, "speed_failed_servers")
		}
	}
	for _, marker := range []string{"cannot retrieve speedtest configuration", "failed to retrieve speedtest configuration",
		"could not retrieve speedtest configuration"} {
		if strings.Contains(text, marker) {
			return "config", t(lang, "speed_failed_config")
		}
	}
	for _, marker := range []string{"network is unreachable", "name or service not known", "temporary failure in name resolution",
		"connection refused", "connection reset", "timed out", "getaddrinfo failed", "no route to host",
		"remote end closed connection"} {
		if strings.Contains(text, marker) {
			return "network", t(lang, "speed_failed_network")
		}
	}
	return "unknown", t(lang, "speed_failed")
}

// speedResult đọc JSON speedtest-cli, kiểm tra số liệu rồi render.
func speedResult(output, lang string) (string, error) {
	var data struct {
		Download *float64 `json:"download"`
		Upload   *float64 `json:"upload"`
		Ping     *float64 `json:"ping"`
		Server   struct {
			Name    any `json:"name"`
			Country any `json:"country"`
		} `json:"server"`
		Client struct {
			ISP any `json:"isp"`
		} `json:"client"`
	}
	// speedtest-cli in JSON một dòng; NewDecoder không cần buffer toàn bộ.
	if err := json.Unmarshal([]byte(strings.TrimSpace(output)), &data); err != nil {
		return "", fmt.Errorf("invalid speed result")
	}
	values := []*float64{data.Download, data.Upload, data.Ping}
	for _, value := range values {
		if value == nil || math.IsNaN(*value) || math.IsInf(*value, 0) || *value < 0 || *value > 1e15 {
			return "", fmt.Errorf("invalid speed result")
		}
	}
	field := func(value any) string {
		text, ok := value.(string)
		if !ok {
			text = "—"
		}
		out, _ := clippedHTML(hiddenIPs(text), 150)
		return out
	}
	return tf(lang, "speed_result", map[string]string{
		"download": fmt.Sprintf("%.2f", *data.Download/1e6),
		"upload":   fmt.Sprintf("%.2f", *data.Upload/1e6),
		"ping":     fmt.Sprintf("%.2f", *data.Ping),
		"server":   field(data.Server.Name),
		"country":  field(data.Server.Country),
		"isp":      field(data.Client.ISP),
	}), nil
}

// speedTestCommand chọn cách gọi speedtest-cli đã cài: binary riêng, hoặc
// module Python khi chỉ có `pip install speedtest-cli`.
func speedTestCommand() string {
	for _, candidate := range []string{"speedtest", "speedtest-cli"} {
		if lookPath(candidate) != "" {
			return candidate + " --json --secure --no-pre-allocate"
		}
	}
	if lookPath("python3") != "" {
		return "python3 -W ignore::DeprecationWarning -m speedtest --json --secure --no-pre-allocate"
	}
	return ""
}

// speedTestAvailable kiểm tra speedtest-cli đã cài chưa.
func speedTestAvailable() bool {
	return speedTestCommand() != ""
}

// cancelSpeedtest dừng phép đo đang chạy (nếu có).
func cancelSpeedtest() bool {
	speedCancelMu.Lock()
	cancel := speedCancel
	speedCancel = nil
	speedCancelMu.Unlock()
	if cancel == nil {
		return false
	}
	cancel()
	return true
}

// speedtestText chạy đo mạng và trả tin nhắn kết quả đã dịch.
func speedtestText(lang string) string {
	if !speedTestAvailable() {
		return t(lang, "speed_missing")
	}
	if !speedMu.TryLock() {
		return t(lang, "speed_busy")
	}
	defer speedMu.Unlock()

	ctx, cancel := context.WithCancel(context.Background())
	speedCancelMu.Lock()
	speedCancel = cancel
	speedCancelMu.Unlock()
	defer func() {
		speedCancelMu.Lock()
		speedCancel = nil
		speedCancelMu.Unlock()
		cancel()
	}()

	// --no-pre-allocate: tránh cấp phát dung lượng lớn trên VPS ít RAM.
	result, err := runShellCtx(ctx, speedTestCommand(), 120*time.Second)
	if err != nil {
		return t(lang, "speed_failed")
	}
	if result.cancelled {
		return t(lang, "speed_cancelled")
	}
	if result.timedOut {
		return t(lang, "speed_timeout")
	}
	if result.returncode != 0 || result.truncated {
		// Phân loại lỗi đã biết, không trả nguyên văn output của CLI.
		_, text := speedFailure(result.output, lang)
		return text
	}
	text, err := speedResult(result.output, lang)
	if err != nil {
		return t(lang, "speed_failed")
	}
	return text
}
