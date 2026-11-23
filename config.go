package main

// Đọc/ghi .env tương thích python-dotenv để dùng chung file với bản Python.

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

type Config struct {
	values map[string]string
	path   string
}

var defaults = map[string]string{
	"API_ID":          "",
	"API_HASH":        "",
	"SESSION_STRING":  "",
	"SESSION_NAME":    "bot",
	"BOT_TOKEN":       "",
	"ADMIN_ID":        "",
	"WEATHER_API":     "",
	"CITY":            "Bac Ninh",
	"BASE_NAME":       "tên",
	"TIMEZONE":        "Asia/Ho_Chi_Minh",
	"LANGUAGE":        "vi",
	"NAME_FORMAT":     "{base_name} | HH:mm - DD/MM | {gmt} | {random}",
	"BIO_FORMAT":      "{weather} ⏰ HH:mm",
	"LASTFM_USERNAME": "",
	"LASTFM_API_KEY":  "",
	// Log: key thiếu ở defaults thì loadConfig bỏ dòng trong .env và Set không
	// ghi được, nên log không bao giờ bật lên được.
	"LOG_CHAT_ID":    "",
	"LOG_TYPES":      "afk,error,update",
	"LOG_AFK_FIELDS": "chat,sender,reason,duration,status",
}

// unquote bỏ nháy và giải escape giống python-dotenv.
func unquote(v string) string {
	v = strings.TrimSpace(v)
	if len(v) < 2 {
		return v
	}
	quote := v[0]
	if (quote != '"' && quote != '\'') || v[len(v)-1] != quote {
		return v
	}
	body := v[1 : len(v)-1]
	if quote == '\'' {
		return body
	}
	var out strings.Builder
	for i := 0; i < len(body); i++ {
		if body[i] != '\\' || i+1 >= len(body) {
			out.WriteByte(body[i])
			continue
		}
		i++
		switch body[i] {
		case 'n':
			out.WriteByte('\n')
		case 'r':
			out.WriteByte('\r')
		case 't':
			out.WriteByte('\t')
		case '\\':
			out.WriteByte('\\')
		case '"':
			out.WriteByte('"')
		default:
			out.WriteByte('\\')
			out.WriteByte(body[i])
		}
	}
	return out.String()
}

func loadConfig(dir string) *Config {
	c := &Config{values: map[string]string{}, path: filepath.Join(dir, ".env")}
	for k, v := range defaults {
		c.values[k] = v
	}
	raw, err := os.ReadFile(c.path)
	if err != nil {
		return c
	}
	for _, line := range strings.Split(string(raw), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		key, rest, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		key = strings.TrimSpace(key)
		if _, known := c.values[key]; !known {
			continue
		}
		c.values[key] = unquote(stripComment(rest))
	}
	return c
}

// stripComment cắt '#' ngoài nháy và đứng sau khoảng trắng, như python-dotenv.
func stripComment(rest string) string {
	var quote byte
	escaped := false
	for i := 0; i < len(rest); i++ {
		ch := rest[i]
		switch {
		case escaped:
			escaped = false
		case ch == '\\' && quote != 0:
			escaped = true
		case quote != 0:
			if ch == quote {
				quote = 0
			}
		case ch == '"' || ch == '\'':
			quote = ch
		case ch == '#' && (i == 0 || rest[i-1] == ' ' || rest[i-1] == '\t'):
			return rest[:i]
		}
	}
	return rest
}

func (c *Config) Get(key string) string {
	if v, ok := c.values[key]; ok {
		return v
	}
	return defaults[key]
}

func (c *Config) Lang() string {
	if c.Get("LANGUAGE") == "en" {
		return "en"
	}
	return "vi"
}

// All trả bản sao toàn bộ cặp khoá/giá trị đang có (dùng để che secret trong log).
func (c *Config) All() map[string]string {
	out := make(map[string]string, len(c.values))
	for key, value := range c.values {
		out[key] = value
	}
	return out
}

// Set ghi giá trị vào .env nguyên tử, giữ nguyên chú thích và thứ tự dòng.
func (c *Config) Set(updates map[string]string) error {
	lines, _ := os.ReadFile(c.path)
	var out []string
	handled := map[string]bool{}
	for _, line := range strings.Split(string(lines), "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed != "" && !strings.HasPrefix(trimmed, "#") {
			if key, rest, ok := strings.Cut(trimmed, "="); ok {
				key = strings.TrimSpace(key)
				if value, want := updates[key]; want {
					tail := ""
					if idx := strings.Index(rest, "#"); idx >= 0 {
						tail = " " + strings.TrimSpace(rest[idx:])
					}
					out = append(out, fmt.Sprintf("%s=%q%s", key, value, tail))
					handled[key] = true
					continue
				}
			}
		}
		out = append(out, line)
	}
	for key, value := range updates {
		if handled[key] {
			continue
		}
		if len(out) > 0 && !strings.HasSuffix(out[len(out)-1], "\n") && out[len(out)-1] != "" {
			out[len(out)-1] += "\n"
		}
		out = append(out, fmt.Sprintf("%s=%q", key, value))
	}
	body := strings.TrimSuffix(strings.Join(out, "\n"), "\n") + "\n"

	// Ghi file tạm rồi thay thế: lỗi giữa chừng không làm mất BOT_TOKEN/API_ID.
	tmp, err := os.CreateTemp(filepath.Dir(c.path), ".env-*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	defer os.Remove(name)
	if err := tmp.Chmod(0o600); err != nil && os.Getenv("OS") != "windows" {
		tmp.Close()
		return err
	}
	if _, err := tmp.WriteString(body); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(name, c.path); err != nil {
		return err
	}
	for key, value := range updates {
		c.values[key] = value
	}
	return nil
}
