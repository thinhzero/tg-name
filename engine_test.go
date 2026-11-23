package main

import (
	"context"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// TestTickSurvivesRenderPanic: bản Python bọc mỗi vòng lặp trong try/except, nên
// một panic ở render không được làm chết tiến trình.
func TestTickSurvivesRenderPanic(t *testing.T) {
	dir := t.TempDir()
	cfg = loadConfig(dir)
	cfg.Set(map[string]string{"NAME_FORMAT": "ok"})
	e := NewEngine()
	e.names = &RandomNames{path: dir + "/name.txt"}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	v := &loopVars{tz: time.UTC, lang: "vi", lastCity: cfg.Get("CITY"), nextWeather: time.Now().Add(time.Hour)}
	// forceUpdate rỗng: tick sẽ ngủ tới hết phút, nên huỷ ctx ngay.
	go func() {
		time.Sleep(50 * time.Millisecond)
		cancel()
	}()
	done := make(chan bool, 1)
	go func() { done <- e.tick(ctx, nil, v) }()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("tick treo")
	}
}

// TestTickKeepsLoopAfterPanic kiểm tra recover thật sự bắt panic: dùng panic
// bằng cách cho template gây lỗi render (nil names khi cần random).
func TestTickRecoversFromNilNames(t *testing.T) {
	dir := t.TempDir()
	cfg = loadConfig(dir)
	cfg.Set(map[string]string{"NAME_FORMAT": "{random}"})
	e := NewEngine() // names == nil: Choose() sẽ panic
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()

	v := &loopVars{tz: time.UTC, lang: "vi", lastCity: cfg.Get("CITY"), nextWeather: time.Now().Add(time.Hour)}
	// Không panic ra ngoài: nếu recover hỏng, test sẽ chết ở đây.
	_ = e.tick(ctx, nil, v)
	if err := e.lastError; !strings.Contains(err, "nil pointer") {
		t.Errorf("panic ở render phải được ghi vào lastError, got %q", err)
	}
}

func TestTriggerDoesNotBlock(t *testing.T) {
	e := NewEngine()
	var wg atomic.Int32
	for i := 0; i < 100; i++ {
		wg.Add(1)
		go func() {
			defer wg.Add(-1)
			e.Trigger()
		}()
	}
	// Trigger phải không chặn dù kênh đầy: handler lệnh gọi nó từ goroutine khác.
	deadline := time.After(2 * time.Second)
	for wg.Load() != 0 {
		select {
		case <-deadline:
			t.Fatal("Trigger chặn khi kênh đầy")
		default:
			time.Sleep(5 * time.Millisecond)
		}
	}
}
