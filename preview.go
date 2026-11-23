package main

// Preview: render tên/bio từ cấu hình hiện tại, kèm dữ liệu mẫu khi chưa có
// thời tiết hoặc nhạc, giống generate_preview của bản Python.

import (
	"strings"
	"time"
)

func generatePreview() (name, bio string) {
	tz := loadTZ(cfg.Get("TIMEZONE"))
	now := time.Now().In(tz)
	city := cfg.Get("CITY")
	base := orDefault(cfg.Get("BASE_NAME"), "tên")

	weather := cfgWeather()
	music := cfgMusic()

	nameFormat := orDefault(cfg.Get("NAME_FORMAT"), defaults["NAME_FORMAT"])
	bioFormat := orDefault(cfg.Get("BIO_FORMAT"), defaults["BIO_FORMAT"])
	randomText := ""
	if strings.Contains(nameFormat, "{random}") || strings.Contains(bioFormat, "{random}") {
		randomText = previewRandom()
	}

	nameInput := renderInput{
		Template: nameFormat, BaseName: base, Weather: weather, City: city,
		TZ: tz.String(), Music: music, Random: randomText, Lang: cfg.Lang(), Now: now,
	}
	first, last := renderProfileName(nameInput)
	name = strings.TrimSpace(first + " " + last)

	bioInput := nameInput
	bioInput.Template = bioFormat
	bio = clipUnits(bioInput.render(), 70)
	return name, bio
}

// cfgWeather lấy thời tiết đã cập nhật; chưa có thì dùng chuỗi chỗ trống.
func cfgWeather() Weather {
	engineRef.mu.Lock()
	w := engineRef.weather
	engineRef.mu.Unlock()
	if w.Formatted == "" {
		w.Formatted = "📍 " + cfg.Get("CITY")
	}
	return w
}

// cfgMusic lấy bài đang nghe; chưa có thì dùng dữ liệu mẫu để bản xem trước
// không trông như lỗi.
func cfgMusic() Music {
	engineRef.mu.Lock()
	m := engineRef.music
	engineRef.mu.Unlock()
	if m.Formatted == "" {
		return Music{
			Formatted: "🎧 Blinding Lights - The Weeknd", IsPlaying: true,
			Track: "Blinding Lights", Artist: "The Weeknd", Album: "After Hours", Scrobbles: "1234",
		}
	}
	return m
}

func previewRandom() string {
	if engineRef.names == nil {
		return ""
	}
	return engineRef.names.Choose()
}
