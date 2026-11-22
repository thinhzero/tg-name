package main

// Tra chuỗi i18n. Dữ liệu nằm trong i18n.json, dùng chung với bản Python;
// nhúng vào binary để không phụ thuộc file lúc chạy.

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"html"
	"strings"
)

//go:embed i18n.json
var i18nJSON []byte

type i18nData struct {
	Languages     map[string]string            `json:"languages"`
	Weekdays      map[string][]string          `json:"weekdays"`
	WeekdaysShort map[string][]string          `json:"weekdays_short"`
	Months        map[string][]string          `json:"months"`
	Texts         map[string]map[string]string `json:"texts"`
}

var data i18nData

func init() {
	if err := json.Unmarshal(i18nJSON, &data); err != nil {
		panic(fmt.Sprintf("i18n.json hỏng: %v", err))
	}
}

func t(lang, key string) string {
	byLang, ok := data.Texts[key]
	if !ok {
		return key
	}
	if v, ok := byLang[lang]; ok {
		return v
	}
	return byLang["vi"]
}

// tf thay {placeholder}; giá trị được escape sẵn bởi nơi gọi khi cần.
func tf(lang, key string, args map[string]string) string {
	out := t(lang, key)
	for k, v := range args {
		out = strings.ReplaceAll(out, "{"+k+"}", v)
	}
	return out
}

func langOrDefault(lang string) string {
	if lang == "en" {
		return "en"
	}
	return "vi"
}

// weekday lấy tên thứ, idx 0 = Thứ Hai, như bản Python.
func weekday(idx int, lang string, short bool) string {
	lang = langOrDefault(lang)
	table := data.Weekdays[lang]
	if short {
		table = data.WeekdaysShort[lang]
	}
	return table[idx%7]
}

func monthName(idx int, lang string) string {
	table := data.Months[langOrDefault(lang)]
	return table[(idx-1)%12]
}

func esc(v any) string {
	switch value := v.(type) {
	case nil:
		return ""
	case string:
		return html.EscapeString(value)
	default:
		return html.EscapeString(fmt.Sprint(value))
	}
}
