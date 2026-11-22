package main

// Render tên/bio theo NAME_FORMAT/BIO_FORMAT, đếm ký tự theo UTF-16 như Telegram.

import (
	"fmt"
	"regexp"
	"strings"
	"time"
)

var (
	weekdaysVI   = []string{"Thứ Hai", "Thứ Ba", "Thứ Tư", "Thứ Năm", "Thứ Sáu", "Thứ Bảy", "Chủ Nhật"}
	weekdaysShortVI = []string{"T2", "T3", "T4", "T5", "T6", "T7", "CN"}
	weekdaysEN   = []string{"Monday", "Tuesday", "Wednesday", "Thursday", "Friday", "Saturday", "Sunday"}
	weekdaysShortEN = []string{"Mon", "Tue", "Wed", "Thu", "Fri", "Sat", "Sun"}
	monthsEN     = []string{"January", "February", "March", "April", "May", "June", "July", "August", "September", "October", "November", "December"}
	monthsVI     = []string{"Tháng 1", "Tháng 2", "Tháng 3", "Tháng 4", "Tháng 5", "Tháng 6", "Tháng 7", "Tháng 8", "Tháng 9", "Tháng 10", "Tháng 11", "Tháng 12"}

	reTag   = regexp.MustCompile(`\{(base_name|random)\}`)
	reWords = map[string]*regexp.Regexp{
		"YYYY": regexp.MustCompile(`\bYYYY\b`),
		"YY":   regexp.MustCompile(`\bYY\b`),
		"DD":   regexp.MustCompile(`\bDD\b`),
		"MM":   regexp.MustCompile(`\bMM\b`),
		"HH":   regexp.MustCompile(`\bHH\b`),
		"hh":   regexp.MustCompile(`\bhh\b`),
		"mm":   regexp.MustCompile(`\bmm\b`),
		"ss":   regexp.MustCompile(`\bss\b`),
		"ampm": regexp.MustCompile(`\bampm\b`),
	}
)

// textUnits đếm đơn vị UTF-16: emoji chiếm 2, giống giới hạn của Telegram.
func textUnits(s string) int {
	n := 0
	for _, r := range s {
		if r > 0xFFFF {
			n += 2
		} else {
			n++
		}
	}
	return n
}

// clipUnits cắt theo đơn vị UTF-16, không cắt đôi cặp surrogate.
func clipUnits(s string, limit int) string {
	if textUnits(s) <= limit {
		return s
	}
	units := 0
	for i, r := range s {
		if r > 0xFFFF {
			units += 2
		} else {
			units++
		}
		if units > limit {
			return s[:i]
		}
	}
	return s
}

func gmtOffset(t time.Time) string {
	_, secs := t.Zone()
	minutes := secs / 60
	sign := "+"
	if minutes < 0 {
		sign = "-"
		minutes = -minutes
	}
	h, m := minutes/60, minutes%60
	if m == 0 {
		return fmt.Sprintf("GMT %s%d", sign, h)
	}
	return fmt.Sprintf("GMT %s%d:%02d", sign, h, m)
}

type renderInput struct {
	Template  string
	BaseName  string
	Weather   Weather
	City      string
	TZ        string
	Music     Music
	Random    string
	Lang      string
	Now       time.Time
}

func (in renderInput) render() string {
	now := in.Now
	wd := int(now.Weekday())
	// Go: Sunday=0. Python: Monday=0. Đưa về Monday=0.
	idx := (wd + 6) % 7

	thuVI, thuShortVI := weekdaysVI[idx], weekdaysShortVI[idx]
	dayEN, dayShortEN := weekdaysEN[idx], weekdaysShortEN[idx]
	thu, thuShort := thuVI, thuShortVI
	monthName := monthsVI[now.Month()-1]
	if in.Lang == "en" {
		thu, thuShort = dayEN, dayShortEN
		monthName = monthsEN[now.Month()-1]
	}

	hh12 := now.Hour() % 12
	if hh12 == 0 {
		hh12 = 12
	}
	ampm := "AM"
	if now.Hour() >= 12 {
		ampm = "PM"
	}

	w := in.Weather
	weatherStr := w.Formatted
	if weatherStr == "" {
		weatherStr = "📍 " + in.City
	}
	musicOrWeather := weatherStr
	if in.Music.IsPlaying && in.Music.Formatted != "" {
		musicOrWeather = in.Music.Formatted
	}

	res := in.Template
	if res == "" {
		res = defaults["NAME_FORMAT"]
	}
	res = strings.ReplaceAll(res, `\n`, "\n")

	tags := [][2]string{
		{"{YYYY}", now.Format("2006")},
		{"{YY}", now.Format("06")},
		{"{DD}", now.Format("02")},
		{"{MM}", now.Format("01")},
		{"{HH}", now.Format("15")},
		{"{hh}", fmt.Sprintf("%02d", hh12)},
		{"{mm}", now.Format("04")},
		{"{ss}", now.Format("05")},
		{"{ampm}", ampm},
		{"{thu}", thu},
		{"{thu_ngan}", thuShort},
		{"{day}", dayEN},
		{"{day_short}", dayShortEN},
		{"{day_name}", dayEN},
		{"{month_name}", monthName},
		{"{ngay}", now.Format("02/01")},
		{"{gio}", now.Format("15:04")},
		{"{gio12}", fmt.Sprintf("%02d:%s %s", hh12, now.Format("04"), ampm)},
		{"{date}", now.Format("02/01/2006")},
		{"{time}", now.Format("15:04")},
		{"{gmt}", gmtOffset(now)},
		{"{city}", in.City},
		{"{weather}", weatherStr},
		{"{weather_short}", w.Short},
		{"{weather_medium}", w.Medium},
		{"{weather_full}", w.Full},
		{"{weather_detail}", w.Detail},
		{"{temp}", w.Temp},
		{"{nhiet_do}", w.Temp},
		{"{feels_like}", w.FeelsLike},
		{"{cam_giac}", w.FeelsLike},
		{"{humidity}", w.Humidity},
		{"{do_am}", w.Humidity},
		{"{wind}", w.Wind},
		{"{gio_toc}", w.Wind},
		{"{pressure}", w.Pressure},
		{"{weather_desc}", w.Desc},
		{"{thoi_tiet}", w.Desc},
		{"{weather_icon}", w.Icon},
		{"{sunrise}", w.Sunrise},
		{"{binh_minh}", w.Sunrise},
		{"{sunset}", w.Sunset},
		{"{hoang_hon}", w.Sunset},
		{"{music}", in.Music.Formatted},
		{"{music_or_weather}", musicOrWeather},
		{"{track}", in.Music.Track},
		{"{artist}", in.Music.Artist},
		{"{album}", in.Music.Album},
		{"{scrobbles}", in.Music.Scrobbles},
	}
	for _, tag := range tags {
		res = strings.ReplaceAll(res, tag[0], tag[1])
	}

	words := map[string]string{
		"YYYY": now.Format("2006"), "YY": now.Format("06"), "DD": now.Format("02"),
		"MM": now.Format("01"), "HH": now.Format("15"),
		"hh": fmt.Sprintf("%02d", hh12), "mm": now.Format("04"), "ss": now.Format("05"), "ampm": ampm,
	}
	for key, re := range reWords {
		res = re.ReplaceAllString(res, words[key])
	}

	// Chèn tên người dùng sau cùng để HH/{tag} trong tên không bị diễn giải.
	values := map[string]string{"base_name": in.BaseName, "random": in.Random}
	res = reTag.ReplaceAllStringFunc(res, func(m string) string {
		return values[m[1:len(m)-1]]
	})
	return strings.TrimSpace(res)
}

// renderProfileName giữ base_name nguyên văn ở first_name, chỉ render phần sau.
func renderProfileName(in renderInput) (first, last string) {
	suffixTemplate := strings.ReplaceAll(in.Template, "{base_name}", "")
	suffix := ""
	if strings.TrimSpace(suffixTemplate) != "" {
		copied := in
		copied.Template = suffixTemplate
		suffix = copied.render()
	}
	return clipUnits(in.BaseName, 64), clipUnits(suffix, 64)
}
