package main

// Điểm khởi chạy: đọc .env, chạy engine + handler lệnh trên cùng client.

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/gotd/td/telegram"
	"github.com/gotd/td/telegram/peers"
	"github.com/gotd/td/tg"
)

var startedAt = time.Now()

func main() {
	root := projectRoot()
	cfg = loadConfig(root)
	if strings.TrimSpace(cfg.Get("API_ID")) == "" || strings.TrimSpace(cfg.Get("API_HASH")) == "" {
		fmt.Println("[❌] Cần API_ID và API_HASH trong .env")
		os.Exit(1)
	}
	sessionString := strings.TrimSpace(cfg.Get("SESSION_STRING"))
	if sessionString == "" {
		fmt.Println("[❌] Cần SESSION_STRING trong .env (đăng nhập bằng bản Python trước)")
		os.Exit(1)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	engine := NewEngine()
	engine.names = &RandomNames{path: filepath.Join(root, "name.txt")}

	// Manager/self chỉ có sau khi kết nối, nên handler nạp lười một lần.
	var (
		once     sync.Once
		manager  *peers.Manager
		self     *tg.User
		initErr  error
		dispatch = tg.NewUpdateDispatcher()
		client   *telegram.Client
	)
	dispatch.OnNewMessage(func(ctx context.Context, e tg.Entities, update *tg.UpdateNewMessage) error {
		once.Do(func() {
			manager = peers.Options{}.Build(client.API())
			initErr = manager.Init(ctx)
		})
		if initErr != nil {
			return nil
		}
		msg, ok := update.Message.(*tg.Message)
		if !ok {
			return nil
		}
		return handleMessage(ctx, engine, client, manager, self, msg)
	})

	client = telegram.NewClient(atoiOr(cfg.Get("API_ID"), 0), strings.TrimSpace(cfg.Get("API_HASH")),
		telegram.Options{
			SessionStorage: &telethonStorage{value: sessionString},
			UpdateHandler:  dispatch,
		})

	err := client.Run(ctx, func(ctx context.Context) error {
		status, err := client.Auth().Status(ctx)
		if err != nil {
			return fmt.Errorf("kiểm tra đăng nhập: %w", err)
		}
		if !status.Authorized {
			return fmt.Errorf("phiên đăng nhập không hợp lệ hoặc đã hết hạn")
		}
		me, err := client.Self(ctx)
		if err != nil {
			return fmt.Errorf("lấy tài khoản: %w", err)
		}
		self = me

		engine.mu.Lock()
		engine.accountName = strings.TrimSpace(me.FirstName + " " + me.LastName)
		engine.accountID = me.ID
		engine.running = true
		engine.mu.Unlock()
		logf("[🚀] Đã đăng nhập: %s (%d)", engine.accountName, engine.accountID)

		go func() {
			if err := engine.run(ctx, client); err != nil && ctx.Err() == nil {
				logf("[❌] Engine dừng: %v", err)
			}
		}()

		<-ctx.Done()
		return nil
	})
	if err != nil && ctx.Err() == nil {
		logf("[❌] %v", err)
		os.Exit(1)
	}
}

// projectRoot tìm thư mục có .env, ưu tiên cạnh binary rồi tới thư mục hiện tại.
func projectRoot() string {
	if exe, err := os.Executable(); err == nil {
		dir := filepath.Dir(exe)
		if _, err := os.Stat(filepath.Join(dir, ".env")); err == nil {
			return dir
		}
	}
	if wd, err := os.Getwd(); err == nil {
		return wd
	}
	return "."
}
