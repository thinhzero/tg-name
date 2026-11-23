package main

// Engine: vòng lặp cập nhật profile mỗi phút.

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/gotd/td/telegram"
	"github.com/gotd/td/tg"
	"github.com/gotd/td/tgerr"
)

var (
	cfg   *Config
	logMu sync.Mutex
	// engineRef là engine đang chạy, để preview đọc thời tiết/nhạc hiện tại.
	engineRef *Engine
	// chatLog dùng chung: engine, AFK và handler lệnh đều ghi vào một hàng đợi.
	chatLog = NewChatLog()
)

func logf(format string, args ...any) {
	logMu.Lock()
	defer logMu.Unlock()
	fmt.Printf(format+"\n", args...)
}

type Engine struct {
	mu       sync.Mutex
	running  bool
	paused   bool
	presence *Presence
	names    *RandomNames

	forceUpdate chan struct{}
	lastError   string
	updateCount int
	lastUpdate  string
	accountName string
	accountID   int64
	currentName string
	currentBio  string
	music       Music
	weather     Weather
}

func NewEngine() *Engine {
	return &Engine{presence: NewPresence(), forceUpdate: make(chan struct{}, 1)}
}

func (e *Engine) Trigger() {
	select {
	case e.forceUpdate <- struct{}{}:
	default:
	}
}

func (e *Engine) SetPaused(paused bool) {
	e.mu.Lock()
	e.paused = paused
	e.mu.Unlock()
}

func (e *Engine) Snapshot() (name, bio, lastError, lastUpdate string, count int, music Music) {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.currentName, e.currentBio, e.lastError, e.lastUpdate, e.updateCount, e.music
}

func (e *Engine) setError(msg string) {
	e.mu.Lock()
	e.lastError = msg
	e.mu.Unlock()
}

// run là vòng lặp chính; gọi bên trong client.Run.
func (e *Engine) run(ctx context.Context, client *telegram.Client) error {
	tz := loadTZ(cfg.Get("TIMEZONE"))
	lang := cfg.Lang()
	e.weather = getWeather(ctx, cfg.Get("CITY"), cfg.Get("WEATHER_API"), tz.String(), lang)
	nextWeather := time.Now().Add(time.Hour)
	lastCity := cfg.Get("CITY")

	for {
		if ctx.Err() != nil {
			return nil
		}

		e.mu.Lock()
		paused := e.paused
		e.mu.Unlock()
		if paused {
			if !sleepCtx(ctx, 4*time.Second) {
				return nil
			}
			continue
		}

		tz = loadTZ(cfg.Get("TIMEZONE"))
		now := time.Now().In(tz)
		city := cfg.Get("CITY")

		if now.After(nextWeather) || city != lastCity {
			e.weather = getWeather(ctx, city, cfg.Get("WEATHER_API"), tz.String(), lang)
			nextWeather = now.Add(time.Hour)
			lastCity = city
		}

		var music Music
		if user := strings.TrimSpace(cfg.Get("LASTFM_USERNAME")); user != "" {
			music = getLastfm(ctx, user, cfg.Get("LASTFM_API_KEY"))
		}

		nameFormat, bioFormat := cfg.Get("NAME_FORMAT"), cfg.Get("BIO_FORMAT")
		randomText := ""
		if strings.Contains(nameFormat, "{random}") || strings.Contains(bioFormat, "{random}") {
			randomText = e.names.Choose()
		}

		base := renderInput{
			BaseName: cfg.Get("BASE_NAME"), Weather: e.weather, City: city, TZ: tz.String(),
			Music: music, Random: randomText, Lang: lang, Now: now,
		}
		nameInput := base
		nameInput.Template = nameFormat
		first, last := renderProfileName(nameInput)

		bioInput := base
		bioInput.Template = bioFormat
		bio := clipUnits(bioInput.render(), 70)

		e.mu.Lock()
		e.currentName = strings.TrimSpace(first + " " + last)
		e.currentBio = bio
		e.music = music
		e.mu.Unlock()

		if err := e.updateProfile(ctx, client, first, last, bio); err != nil {
			if wait, ok := tgerr.AsFloodWait(err); ok {
				logf("[⏳] FloodWait: chờ %s", wait)
				e.setError(fmt.Sprintf("FloodWait (%s)", wait))
				chatLog.Emit("error", map[string]string{"action": "profile", "error": fmt.Sprintf("FloodWait (%ds)", int(wait.Seconds()))}, "")
				if !sleepCtx(ctx, wait) {
					return nil
				}
			} else {
				e.setError(err.Error())
				logf("[❌] Lỗi cập nhật profile: %v", err)
				chatLog.Emit("error", map[string]string{"action": "profile", "error": err.Error()}, "")
			}
		} else {
			e.mu.Lock()
			e.lastUpdate = time.Now().In(tz).Format("15:04:05 (02/01)")
			e.updateCount++
			e.lastError = ""
			name := e.currentName
			e.mu.Unlock()
			logf("[✅] %s Đã cập nhật | Tên: %s | Bio: %s", now.Format("15:04"), name, bio)
			chatLog.Emit("profile", map[string]string{"name": name, "bio": bio}, "")
		}

		sleep := time.Duration(60-time.Now().Second()) * time.Second
		if sleep < time.Second {
			sleep = time.Second
		}
		select {
		case <-ctx.Done():
			return nil
		case <-e.forceUpdate:
			logf("[⚡] Cập nhật ngay theo yêu cầu")
		case <-time.After(sleep):
		}
	}
}

func (e *Engine) updateProfile(ctx context.Context, client *telegram.Client, first, last, bio string) error {
	req := &tg.AccountUpdateProfileRequest{FirstName: first, LastName: last, About: bio}
	if _, err := client.API().AccountUpdateProfile(ctx, req); err != nil {
		if tgerr.Is(err, "ABOUT_TOO_LONG") {
			fallback := clipUnits(fmt.Sprintf("📍 %s ⏰ %s", cfg.Get("CITY"), time.Now().Format("15:04")), 70)
			req.About = fallback
			if _, retryErr := client.API().AccountUpdateProfile(ctx, req); retryErr != nil {
				return retryErr
			}
			e.mu.Lock()
			e.currentBio = fallback
			e.mu.Unlock()
			logf("[⚠️] Bio quá 70 ký tự, đã rút gọn")
			return nil
		}
		return err
	}
	return nil
}

func loadTZ(name string) *time.Location {
	loc, err := time.LoadLocation(strings.TrimSpace(name))
	if err != nil {
		if loc, err = time.LoadLocation("Asia/Ho_Chi_Minh"); err != nil {
			return time.UTC
		}
	}
	return loc
}

func sleepCtx(ctx context.Context, d time.Duration) bool {
	select {
	case <-ctx.Done():
		return false
	case <-time.After(d):
		return true
	}
}
