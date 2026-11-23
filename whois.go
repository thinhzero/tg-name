package main

// /whois: tra tên miền qua RDAP (rdap.org). Bản Python dùng aiohttp + resolver
// riêng để chặn IP nội bộ; bản Go chặn ở DialContext, cùng mục đích.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"time"

	"golang.org/x/net/idna"
)

const (
	rdapTimeout   = 15 * time.Second
	rdapMaxBody   = 256 * 1024
	rdapMaxHops   = 6
	lookupFieldLn = 180
)

var errUnsafeURL = errors.New("unsafe_url")

// lookupError mang khoá i18n + HTTP status để chọn thông báo.
type lookupError struct {
	key    string
	status int
}

func (e lookupError) Error() string { return e.key }

// publicAddress chặn mọi địa chỉ không phải IP công khai (loopback, private,
// link-local, CGNAT...). Dùng net.IP thuần, không cần thư viện ngoài.
func publicAddress(ip net.IP) bool {
	if ip == nil {
		return false
	}
	if v4 := ip.To4(); v4 != nil {
		ip = v4
	}
	if ip.IsLoopback() || ip.IsPrivate() || ip.IsUnspecified() ||
		ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() ||
		ip.IsInterfaceLocalMulticast() || ip.IsMulticast() {
		return false
	}
	// 100.64.0.0/10 (CGNAT) và 0.0.0.0/8 không được coi là public.
	if v4 := ip.To4(); v4 != nil {
		switch {
		case v4[0] == 0, v4[0] == 100 && v4[1] >= 64 && v4[1] <= 127,
			v4[0] == 192 && v4[1] == 0 && v4[2] == 0,
			v4[0] == 198 && (v4[1] == 18 || v4[1] == 19):
			return false
		}
		return true
	}
	// IPv6: chặn dải chuyển tiếp IPv4 và NAT64 để không lách qua kiểm tra IPv4.
	switch {
	case ip[0] == 0x20 && ip[1] == 0x02, // 2002::/16 6to4
		ip[0] == 0x20 && ip[1] == 0x01 && ip[2] == 0x00 && ip[3] == 0x00: // 2001::/32 Teredo
		return false
	}
	return true
}

// safeDial từ chối kết nối tới IP nội bộ, kể cả khi DNS trả về IP đó.
func safeDial(ctx context.Context, network, address string) (net.Conn, error) {
	host, port, err := net.SplitHostPort(address)
	if err != nil {
		return nil, errUnsafeURL
	}
	ips, err := net.DefaultResolver.LookupIPAddr(ctx, host)
	if err != nil {
		return nil, err
	}
	dialer := &net.Dialer{Timeout: 10 * time.Second}
	var lastErr error
	for _, addr := range ips {
		if !publicAddress(addr.IP) {
			lastErr = errUnsafeURL
			continue
		}
		conn, err := dialer.DialContext(ctx, network, net.JoinHostPort(addr.IP.String(), port))
		if err == nil {
			return conn, nil
		}
		lastErr = err
	}
	if lastErr == nil {
		lastErr = errUnsafeURL
	}
	return nil, lastErr
}

// rdapClient chỉ cho https, không theo redirect tự động (mỗi bước tự kiểm tra),
// và gắn dialer chặn IP nội bộ.
func rdapClient() *http.Client {
	transport := &http.Transport{
		DialContext:         safeDial,
		TLSHandshakeTimeout: 10 * time.Second,
		DisableKeepAlives:   true,
	}
	return &http.Client{
		Transport: transport,
		Timeout:   rdapTimeout,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}

func fetchRDAP(url string) (map[string]any, error) {
	client := rdapClient()
	for hop := 0; hop < rdapMaxHops; hop++ {
		req, err := http.NewRequest(http.MethodGet, url, nil)
		if err != nil {
			return nil, lookupError{key: "lookup_failed"}
		}
		req.Header.Set("Accept", "application/rdap+json")
		req.Header.Set("User-Agent", "tg-name")

		resp, err := client.Do(req)
		if err != nil {
			if errors.Is(err, errUnsafeURL) {
				return nil, lookupError{key: "lookup_failed"}
			}
			return nil, lookupError{key: "lookup_failed"}
		}
		body, readErr := io.ReadAll(io.LimitReader(resp.Body, rdapMaxBody+1))
		resp.Body.Close()
		if readErr != nil {
			return nil, lookupError{key: "lookup_failed"}
		}

		switch resp.StatusCode {
		case 301, 302, 303, 307, 308:
			next := resp.Header.Get("Location")
			if next == "" {
				return nil, lookupError{key: "lookup_failed"}
			}
			// Chỉ theo redirect tới https cùng kiểu URL đã kiểm tra.
			if !strings.HasPrefix(next, "https://") {
				return nil, lookupError{key: "lookup_failed"}
			}
			url = next
			continue
		case 429:
			return nil, lookupError{key: "lookup_rate_limited", status: 429}
		case 404:
			return nil, lookupError{key: "lookup_missing", status: 404}
		}
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			return nil, lookupError{key: "lookup_failed", status: resp.StatusCode}
		}
		if len(body) > rdapMaxBody {
			return nil, lookupError{key: "lookup_failed"}
		}
		var data map[string]any
		if err := json.Unmarshal(body, &data); err != nil {
			return nil, lookupError{key: "lookup_failed"}
		}
		return data, nil
	}
	return nil, lookupError{key: "lookup_failed"}
}

// parseDomain chuẩn hoá IDN về punycode và từ chối URL/port/đường dẫn.
func parseDomain(argument string) (string, error) {
	domain := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(argument), "."))
	if domain == "" || len(domain) > 253 {
		return "", errors.New("bad domain")
	}
	if strings.ContainsAny(domain, "/:@ \t\r\n?#") {
		return "", errors.New("bad domain")
	}
	labels := strings.Split(domain, ".")
	if len(labels) < 2 {
		return "", errors.New("bad domain")
	}
	for _, label := range labels {
		if label == "" || len(label) > 63 {
			return "", errors.New("bad domain")
		}
		for i, r := range label {
			ok := r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '-'
			if !ok {
				// Cho phép Unicode: chuyển sang punycode bằng ToASCII của net.
				return toASCIIDomain(domain)
			}
			if r == '-' && (i == 0 || i == len(label)-1) {
				return "", errors.New("bad domain")
			}
		}
	}
	if !strings.ContainsAny(labels[len(labels)-1], "abcdefghijklmnopqrstuvwxyz") {
		return "", errors.New("bad domain")
	}
	for _, suffix := range []string{".local", ".localhost", ".internal"} {
		if strings.HasSuffix(domain, suffix) {
			return "", errors.New("bad domain")
		}
	}
	return domain, nil
}

// toASCIIDomain chuyển tên miền Unicode sang punycode (RDAP chỉ nhận ASCII).
func toASCIIDomain(domain string) (string, error) {
	ascii, err := idna.Lookup.ToASCII(domain)
	if err != nil {
		return "", errors.New("bad domain")
	}
	ascii = strings.ToLower(ascii)
	if len(ascii) > 253 || !strings.Contains(ascii, ".") {
		return "", errors.New("bad domain")
	}
	return ascii, nil
}

func lookupField(value any, limit int) string {
	var text string
	switch v := value.(type) {
	case string:
		text = v
	case float64:
		text = strings.TrimSuffix(strings.TrimSuffix(fmt.Sprintf("%.0f", v), ".0"), ".")
	case json.Number:
		text = v.String()
	case int:
		text = fmt.Sprint(v)
	case int64:
		text = fmt.Sprint(v)
	default:
		return "—"
	}
	text = strings.Join(strings.Fields(text), " ")
	if text == "" {
		return "—"
	}
	out, _ := clippedHTML(text, limit)
	return out
}

// formatDomain đọc các trường RDAP cần hiển thị; mọi thứ khác bị bỏ để không
// lộ thông tin liên hệ cá nhân.
func formatDomain(data map[string]any, target, lang string) (string, error) {
	if className, _ := data["objectClassName"].(string); className != "domain" {
		return "", lookupError{key: "lookup_missing", status: 404}
	}

	dates := map[string]any{}
	if events, ok := data["events"].([]any); ok {
		for i, event := range events {
			if i >= 30 {
				break
			}
			entry, ok := event.(map[string]any)
			if !ok {
				continue
			}
			if action, ok := entry["eventAction"].(string); ok {
				dates[action] = entry["eventDate"]
			}
		}
	}

	var registrar any
	if entities, ok := data["entities"].([]any); ok {
		for i, entity := range entities {
			if i >= 30 {
				break
			}
			entry, ok := entity.(map[string]any)
			if !ok {
				continue
			}
			if !hasRole(entry, "registrar") {
				continue
			}
			if card, ok := entry["vcardArray"].([]any); ok && len(card) == 2 {
				if items, ok := card[1].([]any); ok {
					for j, item := range items {
						if j >= 30 {
							break
						}
						fields, ok := item.([]any)
						if !ok || len(fields) != 4 {
							continue
						}
						if name, _ := fields[0].(string); name == "fn" {
							registrar = fields[3]
							break
						}
					}
				}
			}
			if registrar != nil {
				break
			}
		}
	}

	var ns, statuses []string
	if nameservers, ok := data["nameservers"].([]any); ok {
		for i, item := range nameservers {
			if i >= 8 {
				break
			}
			if entry, ok := item.(map[string]any); ok {
				ns = append(ns, lookupField(entry["ldhName"], 100))
			}
		}
	}
	if status, ok := data["status"].([]any); ok {
		for i, item := range status {
			if i >= 6 {
				break
			}
			statuses = append(statuses, lookupField(item, 100))
		}
	}
	joinOrDash := func(values []string) string {
		if len(values) == 0 {
			return "—"
		}
		return strings.Join(values, ", ")
	}

	return tf(lang, "lookup_whois_result", map[string]string{
		"domain":     lookupField(target, lookupFieldLn),
		"registrar":  lookupField(registrar, lookupFieldLn),
		"registered": lookupField(dates["registration"], lookupFieldLn),
		"expires":    lookupField(dates["expiration"], lookupFieldLn),
		"changed":    lookupField(dates["last changed"], lookupFieldLn),
		"status":     joinOrDash(statuses),
		"ns":         joinOrDash(ns),
	}), nil
}

func hasRole(entity map[string]any, role string) bool {
	roles, ok := entity["roles"].([]any)
	if !ok {
		return false
	}
	for _, item := range roles {
		if name, ok := item.(string); ok && name == role {
			return true
		}
	}
	return false
}

// whoisText chạy cả chuỗi tra cứu và trả câu trả lời đã dịch.
func whoisText(argument, lang string) string {
	target, err := parseDomain(argument)
	if err != nil {
		return t(lang, "lookup_whois_usage")
	}
	data, err := fetchRDAP("https://rdap.org/domain/" + target)
	if err != nil {
		var le lookupError
		if errors.As(err, &le) && le.key != "" {
			return t(lang, le.key)
		}
		return t(lang, "lookup_failed")
	}
	text, err := formatDomain(data, target, lang)
	if err != nil {
		var le lookupError
		if errors.As(err, &le) && le.key != "" {
			return t(lang, le.key)
		}
		return t(lang, "lookup_failed")
	}
	return text
}
