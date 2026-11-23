package main

// Điểm khởi chạy: đọc .env, chạy engine + handler lệnh trên cùng client.

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/gotd/td/telegram"
	"github.com/gotd/td/telegram/auth"
	"github.com/gotd/td/telegram/peers"
	"github.com/gotd/td/tg"
)

var startedAt = time.Now()

// errSessionInvalid không tự khỏi được: thử lại chỉ tốn request, phải đăng nhập lại.
var errSessionInvalid = errors.New("phiên đăng nhập không hợp lệ hoặc đã hết hạn")

const (
	// exitFatal: lỗi không tự khỏi (sai session/cấu hình), thử lại chỉ vô ích.
	exitFatal = 2
)

// Biến để test chạy nhanh; giá trị thật là 1s → 30s.
var (
	minBackoff = time.Second
	maxBackoff = 30 * time.Second
)

func main() {
	root := projectRoot()
	cfg = loadConfig(root)
	if strings.TrimSpace(cfg.Get("API_ID")) == "" || strings.TrimSpace(cfg.Get("API_HASH")) == "" {
		fmt.Println("[❌] Cần API_ID và API_HASH trong .env")
		os.Exit(1)
	}
	sessionString := strings.TrimSpace(cfg.Get("SESSION_STRING"))
	hasBot := strings.TrimSpace(cfg.Get("BOT_TOKEN")) != "" && strings.TrimSpace(cfg.Get("ADMIN_ID")) != ""
	if sessionString == "" && !hasBot {
		fmt.Println("[❌] Cần SESSION_STRING, hoặc BOT_TOKEN + ADMIN_ID để cài qua Helper Bot")
		os.Exit(1)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	engine := NewEngine()
	engine.names = &RandomNames{path: filepath.Join(root, "name.txt")}
	engineRef = engine

	// Helper Bot chạy song song, dựng lại độc lập: bot lỗi không được kéo
	// userbot chết theo và ngược lại.
	if hasBot {
		go func() {
			h := newHelper(engine)
			if err := runForever(ctx, h.run); err != nil {
				logf("[❌] Helper Bot dừng: %v", err)
			}
		}()
	} else {
		logf("[ℹ️] Không có BOT_TOKEN/ADMIN_ID: chỉ chạy userbot.")
	}

	if sessionString == "" {
		// Chưa đăng nhập: Helper Bot lo phần cài đặt, userbot chờ.
		logf("[ℹ️] Chưa có SESSION_STRING: chỉ chạy Helper Bot.")
		<-ctx.Done()
		return
	}

	// client.Run chỉ dùng một lần, nên mỗi lần rớt mạng phải dựng client mới.
	err := runForever(ctx, func(ctx context.Context) error {
		return serve(ctx, engine, sessionString)
	})
	if errors.Is(err, errSessionInvalid) {
		logf("[❌] %v", err)
		os.Exit(exitFatal)
	}
}

// runForever nối lại khi mất kết nối; trả lỗi ngay nếu lỗi không tự khỏi.
func runForever(ctx context.Context, serve func(context.Context) error) error {
	backoff := minBackoff
	for ctx.Err() == nil {
		start := time.Now()
		err := serve(ctx)
		if ctx.Err() != nil {
			return nil
		}
		if errors.Is(err, errSessionInvalid) {
			return err
		}
		if err == nil {
			err = errors.New("kết nối đóng")
		}
		if time.Since(start) > time.Minute {
			backoff = minBackoff // chạy được một lúc rồi mới lỗi: thử lại ngay
		}
		logf("[🔄] Mất kết nối (%v), thử lại sau %s", err, backoff)
		if !sleepCtx(ctx, backoff) {
			return nil
		}
		backoff = nextBackoff(backoff)
	}
	return nil
}

// nextBackoff gấp đôi thời gian chờ, chặn trên maxBackoff để không đợi quá lâu.
func nextBackoff(current time.Duration) time.Duration {
	next := current * 2
	if next > maxBackoff {
		return maxBackoff
	}
	return next
}

// serve dựng client mới, chạy engine và chặn tới khi lỗi hoặc bị hủy.
func serve(parent context.Context, engine *Engine, sessionString string) error {
	ctx, cancel := context.WithCancel(parent)
	defer cancel()

	var (
		once     sync.Once
		manager  *peers.Manager
		self     *tg.User
		initErr  error
		dispatch = tg.NewUpdateDispatcher()
		client   *telegram.Client
	)
	// Manager/self chỉ có sau khi kết nối, nên handler nạp lười một lần.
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
		// Dùng Self thay cho Auth().Status: Status nuốt lỗi 401 thành Authorized=false,
		// nên mất mạng cũng bị coi là session chết và bot thoát oan.
		me, err := client.Self(ctx)
		if err != nil {
			if auth.IsUnauthorized(err) {
				return errSessionInvalid
			}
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
			// Engine chết mà kết nối vẫn sống thì profile đứng im: dựng lại cả client.
			cancel()
		}()

		<-ctx.Done()
		return nil
	})

	engine.mu.Lock()
	engine.running = false
	engine.mu.Unlock()
	return err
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
