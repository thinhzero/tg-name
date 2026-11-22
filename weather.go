package main

// Thời tiết: OpenWeatherMap nếu có key, không thì wttr.in, cuối cùng là fallback.

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

type Weather struct {
	City      string
	Temp      string
	FeelsLike string
	Humidity  string
	Wind      string
	Pressure  string
	Desc      string
	Icon      string
	Sunrise   string
	Sunset    string
	Short     string
	Medium    string
	Full      string
	Detail    string
	Formatted string
}

var httpClient = &http.Client{Timeout: 6 * time.Second}

func weatherIcon(desc string) string {
	d := strings.ToLower(desc)
	switch {
	case containsAny(d, "dông", "sấm", "thunder", "storm", "lightning"):
		return "⛈️"
	case containsAny(d, "mưa rào", "shower", "xối xả", "heavy rain", "torrential"):
		return "🌧️"
	case containsAny(d, "mưa", "rain", "drizzle", "phùn"):
		return "🌦️"
	case containsAny(d, "tuyết", "snow", "sleet"):
		return "❄️"
	case containsAny(d, "sương mù", "fog", "mist", "haze"):
		return "🌫️"
	case containsAny(d, "nhiều mây", "cloud", "overcast", "u ám"):
		return "☁️"
	case containsAny(d, "ít mây", "partly"):
		return "⛅"
	default:
		return "☀️"
	}
}

func containsAny(s string, subs ...string) bool {
	for _, sub := range subs {
		if strings.Contains(s, sub) {
			return true
		}
	}
	return false
}

func capitalize(s string) string {
	if s == "" {
		return s
	}
	r := []rune(s)
	return strings.ToUpper(string(r[0])) + string(r[1:])
}

func formatUnix(ts int64, tz *time.Location) string {
	if ts == 0 {
		return "--:--"
	}
	return time.Unix(ts, 0).In(tz).Format("15:04")
}

func buildWeather(city string, temp, feels, humidity int, wind float64, pressure any, desc, sunrise, sunset, lang string) Weather {
	icon := weatherIcon(desc)
	feelsLabel := "Cảm nhận"
	if lang == "en" {
		feelsLabel = "Feels like"
	}
	w := Weather{
		City: city, Desc: desc, Icon: icon, Sunrise: sunrise, Sunset: sunset,
		Temp:      fmt.Sprintf("%d°C", temp),
		FeelsLike: fmt.Sprintf("%d°C", feels),
		Humidity:  fmt.Sprintf("%d%%", humidity),
		Wind:      fmt.Sprintf("%.1fm/s", wind),
		Pressure:  fmt.Sprintf("%vhPa", pressure),
	}
	w.Short = fmt.Sprintf("%s %d°C", icon, temp)
	w.Medium = fmt.Sprintf("%s %s %d°C | 💦%d%%", icon, city, temp, humidity)
	w.Full = fmt.Sprintf("%s %s %d°C | 💦%d%% 💨%.1fm/s", icon, city, temp, humidity, wind)
	w.Detail = fmt.Sprintf("%s %s: %d°C (%s %d°C), %s | 💦%d%% 💨%.1fm/s | 🌅%s 🌇%s",
		icon, city, temp, feelsLabel, feels, desc, humidity, wind, sunrise, sunset)
	w.Formatted = w.Medium
	return w
}

func fallbackWeather(city, lang string) Weather {
	desc := "Không có dữ liệu"
	if lang == "en" {
		desc = "No data"
	}
	w := Weather{
		City: city, Temp: "--°C", FeelsLike: "--°C", Humidity: "--%", Wind: "--m/s",
		Pressure: "--", Desc: desc, Icon: "📍", Sunrise: "--:--", Sunset: "--:--",
	}
	w.Short = "📍 " + city
	w.Medium, w.Full, w.Detail, w.Formatted = w.Short, w.Short, w.Short, w.Short
	return w
}

func fetchJSON(ctx context.Context, rawURL string, headers map[string]string, out any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return err
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := httpClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	return json.NewDecoder(resp.Body).Decode(out)
}

func getWeather(ctx context.Context, city, apiKey, tzName, lang string) Weather {
	city = strings.TrimSpace(city)
	if city == "" {
		city = "Bac Ninh"
	}
	loc, err := time.LoadLocation(tzName)
	if err != nil {
		loc = time.UTC
	}

	if apiKey != "" {
		var data struct {
			Main struct {
				Temp      float64 `json:"temp"`
				FeelsLike float64 `json:"feels_like"`
				Humidity  int     `json:"humidity"`
				Pressure  int     `json:"pressure"`
			} `json:"main"`
			Wind struct {
				Speed float64 `json:"speed"`
			} `json:"wind"`
			Weather []struct {
				Description string `json:"description"`
			} `json:"weather"`
			Sys struct {
				Sunrise int64 `json:"sunrise"`
				Sunset  int64 `json:"sunset"`
			} `json:"sys"`
		}
		rawURL := fmt.Sprintf("https://api.openweathermap.org/data/2.5/weather?q=%s&appid=%s&units=metric&lang=%s",
			url.QueryEscape(city), url.QueryEscape(apiKey), lang)
		if err := fetchJSON(ctx, rawURL, nil, &data); err == nil && len(data.Weather) > 0 {
			return buildWeather(city,
				int(math.Round(data.Main.Temp)), int(math.Round(data.Main.FeelsLike)),
				data.Main.Humidity, data.Wind.Speed, data.Main.Pressure,
				capitalize(data.Weather[0].Description),
				formatUnix(data.Sys.Sunrise, loc), formatUnix(data.Sys.Sunset, loc), lang)
		} else if err != nil {
			logf("⚠️ OpenWeatherMap lỗi (%v), chuyển sang wttr.in...", err)
		}
	}

	var data struct {
		Current []struct {
			TempC       string                   `json:"temp_C"`
			FeelsLikeC  string                   `json:"FeelsLikeC"`
			Humidity    string                   `json:"humidity"`
			WindKmph    string                   `json:"windspeedKmph"`
			Pressure    string                   `json:"pressure"`
			LangVI      []struct{ Value string } `json:"lang_vi"`
			WeatherDesc []struct{ Value string } `json:"weatherDesc"`
		} `json:"current_condition"`
		Weather []struct {
			Astronomy []struct {
				Sunrise string `json:"sunrise"`
				Sunset  string `json:"sunset"`
			} `json:"astronomy"`
		} `json:"weather"`
	}
	rawURL := fmt.Sprintf("https://wttr.in/%s?format=j1&lang=%s", url.QueryEscape(city), lang)
	if err := fetchJSON(ctx, rawURL, map[string]string{"User-Agent": "curl/7.68.0"}, &data); err == nil && len(data.Current) > 0 {
		cur := data.Current[0]
		temp := atoiOr(cur.TempC, 25)
		feels := atoiOr(cur.FeelsLikeC, temp)
		humidity := atoiOr(cur.Humidity, 70)
		wind := floatOr(cur.WindKmph, 10) / 3.6
		pressure := cur.Pressure
		if pressure == "" {
			pressure = "1013"
		}

		viDesc, enDesc := "", ""
		if len(cur.LangVI) > 0 {
			viDesc = strings.TrimSpace(cur.LangVI[0].Value)
		}
		if len(cur.WeatherDesc) > 0 {
			enDesc = strings.TrimSpace(cur.WeatherDesc[0].Value)
		}
		desc := enDesc
		if lang != "en" {
			desc = viDesc
		}
		if desc == "" {
			desc = viDesc
		}
		if desc == "" {
			desc = enDesc
		}
		if desc == "" {
			desc = "Clear"
		}

		sunrise, sunset := "05:45", "18:00"
		if len(data.Weather) > 0 && len(data.Weather[0].Astronomy) > 0 {
			astro := data.Weather[0].Astronomy[0]
			sunrise = to24h(astro.Sunrise)
			sunset = to24h(astro.Sunset)
		}
		return buildWeather(city, temp, feels, humidity, wind, pressure,
			capitalize(desc), sunrise, sunset, lang)
	} else if err != nil {
		logf("⚠️ wttr.in lỗi: %v", err)
	}
	return fallbackWeather(city, lang)
}

// to24h đổi "06:00 PM" sang "18:00"; trả nguyên nếu không khớp.
func to24h(s string) string {
	s = strings.TrimSpace(s)
	for _, layout := range []string{"03:04 PM", "3:04 PM"} {
		if t, err := time.Parse(layout, s); err == nil {
			return t.Format("15:04")
		}
	}
	return s
}

func atoiOr(s string, fallback int) int {
	if v, err := strconv.Atoi(strings.TrimSpace(s)); err == nil {
		return v
	}
	return fallback
}

func floatOr(s string, fallback float64) float64 {
	if v, err := strconv.ParseFloat(strings.TrimSpace(s), 64); err == nil {
		return v
	}
	return fallback
}
