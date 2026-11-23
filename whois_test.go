package main

import (
	"net"
	"strings"
	"testing"
)

func TestParseDomainAcceptsPlainDomain(t *testing.T) {
	cases := map[string]string{
		"example.com":       "example.com",
		" Example.COM. ":    "example.com",
		"sub.example.co.uk": "sub.example.co.uk",
	}
	for in, want := range cases {
		got, err := parseDomain(in)
		if err != nil {
			t.Errorf("parseDomain(%q): %v", in, err)
			continue
		}
		if got != want {
			t.Errorf("parseDomain(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestParseDomainRejectsURLPortAndPath(t *testing.T) {
	// Nhận URL sẽ khiến bot gọi RDAP với chuỗi rác, và có thể bị lợi dụng để
	// dò đường dẫn nội bộ.
	for _, in := range []string{
		"https://example.com", "example.com:443", "example.com/path",
		"user@example.com", "example", "", "example..com",
		"-bad.com", "bad-.com", "example.local", "example.internal",
		"exa mple.com", "example.com?x=1", "example.com#frag",
	} {
		if got, err := parseDomain(in); err == nil {
			t.Errorf("parseDomain(%q) = %q, phải bị từ chối", in, got)
		}
	}
}

func TestParseDomainConvertsIDNToPunycode(t *testing.T) {
	// RDAP chỉ nhận ASCII; tên miền tiếng Việt phải được chuyển.
	got, err := parseDomain("việtnam.vn")
	if err != nil {
		t.Fatalf("parseDomain IDN: %v", err)
	}
	if got == "việtnam.vn" {
		t.Error("chưa chuyển sang punycode")
	}
	if !strings.HasPrefix(got, "xn--") {
		t.Errorf("punycode = %q, want bắt đầu bằng xn--", got)
	}
}

func TestPublicAddressRejectsInternalRanges(t *testing.T) {
	for _, ip := range []string{
		"127.0.0.1", "10.1.2.3", "192.168.1.1", "172.16.0.1", "169.254.1.1",
		"0.0.0.0", "100.64.0.1", "198.18.0.1", "224.0.0.1",
		"::1", "fc00::1", "fe80::1", "2002::1", "2001:0::1",
	} {
		if publicAddress(net.ParseIP(ip)) {
			t.Errorf("%s phải bị coi là không công khai", ip)
		}
	}
	for _, ip := range []string{"1.1.1.1", "8.8.8.8", "2001:4860:4860::8888"} {
		if !publicAddress(net.ParseIP(ip)) {
			t.Errorf("%s phải là IP công khai", ip)
		}
	}
}

func TestFormatDomainExtractsFields(t *testing.T) {
	cfg = loadConfig(t.TempDir())
	data := map[string]any{
		"objectClassName": "domain",
		"events": []any{
			map[string]any{"eventAction": "registration", "eventDate": "2020-01-02T00:00:00Z"},
			map[string]any{"eventAction": "expiration", "eventDate": "2030-01-02T00:00:00Z"},
		},
		"entities": []any{
			map[string]any{
				"roles": []any{"registrar"},
				"vcardArray": []any{"vcard", []any{
					[]any{"fn", map[string]any{}, "text", "Example Registrar"},
				}},
			},
		},
		"nameservers": []any{
			map[string]any{"ldhName": "ns1.example.com"},
			map[string]any{"ldhName": "ns2.example.com"},
		},
		"status": []any{"client transfer prohibited"},
	}
	got, err := formatDomain(data, "example.com", "vi")
	if err != nil {
		t.Fatalf("formatDomain: %v", err)
	}
	for _, want := range []string{"example.com", "Example Registrar", "2020-01-02", "2030-01-02", "ns1.example.com", "client transfer prohibited"} {
		if !strings.Contains(got, want) {
			t.Errorf("thiếu %q trong:\n%s", want, got)
		}
	}
}

func TestFormatDomainRejectsNonDomainObject(t *testing.T) {
	cfg = loadConfig(t.TempDir())
	if _, err := formatDomain(map[string]any{"objectClassName": "entity"}, "x.com", "vi"); err == nil {
		t.Error("object không phải domain phải bị từ chối")
	}
}

func TestFormatDomainToleratesGarbageFields(t *testing.T) {
	// RDAP từ nhiều registry: kiểu dữ liệu không đồng nhất, không được panic.
	cfg = loadConfig(t.TempDir())
	data := map[string]any{
		"objectClassName": "domain",
		"events":          "not-a-list",
		"entities":        []any{"junk", 42, nil},
		"nameservers":     []any{map[string]any{"ldhName": 7}},
		"status":          []any{true, nil},
	}
	got, err := formatDomain(data, "example.com", "vi")
	if err != nil {
		t.Fatalf("formatDomain: %v", err)
	}
	if !strings.Contains(got, "example.com") {
		t.Errorf("mất tên miền: %s", got)
	}
	if !strings.Contains(got, "—") {
		t.Errorf("trường thiếu phải hiện —: %s", got)
	}
}

func TestWhoisTextBadInputSkipsNetwork(t *testing.T) {
	cfg = loadConfig(t.TempDir())
	// Không gọi mạng: đầu vào sai phải trả hướng dẫn ngay.
	got := whoisText("https://example.com/x", "vi")
	if got != tr("vi", "lookup_whois_usage") {
		t.Errorf("got %q, want hướng dẫn sử dụng", got)
	}
}
