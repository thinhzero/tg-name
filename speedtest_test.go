package main

import (
	"strings"
	"testing"
)

func TestHiddenIPsReplacesV4AndV6(t *testing.T) {
	// Kết quả speedtest chứa IP server/ISP; lộ ra chat là lộ hạ tầng.
	in := "server 203.0.113.9 edge 2001:db8::1 client 10.0.0.5"
	out := hiddenIPs(in)
	for _, leak := range []string{"203.0.113.9", "2001:db8::1", "10.0.0.5"} {
		if strings.Contains(out, leak) {
			t.Errorf("còn lộ %q trong %q", leak, out)
		}
	}
	if strings.Count(out, "[hidden]") != 3 {
		t.Errorf("out = %q, want 3 lần [hidden]", out)
	}
}

func TestHiddenIPsKeepsNonIPText(t *testing.T) {
	// Tên server dạng "VNPT: Hanoi" không phải IPv6, không được bị che.
	in := "VNPT: Hanoi"
	if got := hiddenIPs(in); got != in {
		t.Errorf("hiddenIPs(%q) = %q", in, got)
	}
}

func TestSpeedResultRendersMiBPerSecond(t *testing.T) {
	cfg = loadConfig(t.TempDir())
	out := `{"download": 94500000.5, "upload": 31200000, "ping": 12.345,` +
		` "server": {"name": "FPT 203.0.113.7", "country": "Vietnam"},` +
		` "client": {"isp": "FPT Telecom"}}`
	got, err := speedResult(out, "vi")
	if err != nil {
		t.Fatalf("speedResult: %v", err)
	}
	for _, want := range []string{"94.50", "31.20", "12.35", "Vietnam", "FPT Telecom"} {
		if !strings.Contains(got, want) {
			t.Errorf("thiếu %q trong:\n%s", want, got)
		}
	}
	if strings.Contains(got, "203.0.113.7") {
		t.Errorf("IP chưa bị ẩn:\n%s", got)
	}
}

func TestSpeedResultRejectsBadNumbers(t *testing.T) {
	cfg = loadConfig(t.TempDir())
	for _, out := range []string{
		`{"download": -1, "upload": 1, "ping": 1}`,
		`{"download": 1e300, "upload": 1, "ping": 1}`,
		`{"upload": 1, "ping": 1}`,
		`not json`,
		`{"download": "fast", "upload": 1, "ping": 1}`,
	} {
		if _, err := speedResult(out, "vi"); err == nil {
			t.Errorf("speedResult(%q) phải lỗi", out)
		}
	}
}

func TestSpeedFailureClassifiesWithoutEchoing(t *testing.T) {
	cfg = loadConfig(t.TempDir())
	cases := map[string]string{
		"HTTP Error 403: Forbidden":               "forbidden",
		"SSL: CERTIFICATE_VERIFY_FAILED":          "tls",
		"Unable to connect to servers":            "servers",
		"cannot retrieve speedtest configuration": "config",
		"Network is unreachable":                  "network",
		"something completely different":          "unknown",
	}
	for input, want := range cases {
		got, message := speedFailure(input, "vi")
		if got != want {
			t.Errorf("speedFailure(%q) loại = %q, want %q", input, got, want)
		}
		if message == "" {
			t.Errorf("speedFailure(%q) không có thông báo", input)
		}
	}
}

func TestSpeedFailureMarkersAreCaseInsensitive(t *testing.T) {
	cfg = loadConfig(t.TempDir())
	if got, _ := speedFailure("NETWORK IS UNREACHABLE", "vi"); got != "network" {
		t.Errorf("loại = %q, want network", got)
	}
}

func TestSpeedTestAvailableIsBoolean(t *testing.T) {
	// Không khẳng định có/không: chỉ cần không panic trên máy bất kỳ.
	_ = speedTestAvailable()
}
