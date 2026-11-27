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
	// exitRestart: chủ động khởi động lại sau /reset hoặc tự cập nhật code.
	exitRestart = 75
)

// Biến để test chạy nhanh; giá trị thật là 1s → 30s.
var (
	minBackoff = time.Second
	maxBackoff = 30 * time.Second
)

func main() {
	root := projectRoot()
	cfg = loadConfig(root)
	sessionString := strings.TrimSpace(cfg.Get("SESSION_STRING"))
	hasBot := strings.TrimSpace(cfg.Get("BOT_TOKEN")) != "" && strings.TrimSpace(cfg.Get("ADMIN_ID")) != ""
	missingAPI := strings.TrimSpace(cfg.Get("API_ID")) == "" || strings.TrimSpace(cfg.Get("API_HASH")) == ""

	if missingAPI {
		if !hasBot {
			fmt.Println("[❌] Cần API_ID và API_HASH trong .env (hoặc BOT_TOKEN + ADMIN_ID để cài qua Helper Bot)")
			os.Exit(1)
		}
		// Máy mới: gotd chưa dùng được, cài API qua Bot API HTTP rồi chạy tiếp.
		fmt.Println("[🛠] Thiếu API_ID/API_HASH: mở Helper Bot để cài trong Telegram.")
		bootCtx, stopBoot := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		ok := runBootstrap(bootCtx, root)
		stopBoot()
		if !ok {
			return
		}
		sessionString = strings.TrimSpace(cfg.Get("SESSION_STRING"))
	}

	hasBot = strings.TrimSpace(cfg.Get("BOT_TOKEN")) != "" && strings.TrimSpace(cfg.Get("ADMIN_ID")) != ""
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
		h := newHelper(engine)
		helperRef = h
		go func() {
			if err := runForever(ctx, h.run); err != nil {
				logf("[❌] Helper Bot dừng: %v", err)
			}
		}()
	} else {
		logf("[ℹ️] Không có BOT_TOKEN/ADMIN_ID: chỉ chạy userbot.")
	}

	// client.Run chỉ dùng một lần, nên mỗi lần rớt mạng phải dựng client mới.
	// Vòng ngoài xử lý trường hợp đổi session (đăng nhập tài khoản khác): huỷ
	// client đang chạy rồi dựng lại bằng SESSION_STRING mới trong .env.
	for ctx.Err() == nil {
		if strings.TrimSpace(cfg.Get("SESSION_STRING")) == "" {
			if waitForSession(ctx) == "" {
				break
			}
			logf("[✅] Đã có session mới, khởi động userbot.")
		}
		runCtx, cancel := context.WithCancel(ctx)
		setUserbotRestart(cancel)
		err := runForever(runCtx, func(c context.Context) error {
			return serve(c, engine)
		})
		cancel()
		setUserbotRestart(nil)
		if errors.Is(err, errSessionInvalid) {
			logf("[❌] %v", err)
			os.Exit(exitFatal)
		}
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

// waitForSession chờ tới khi có SESSION_STRING (đăng nhập qua Helper Bot).
func waitForSession(ctx context.Context) string {
	ticker := time.NewTicker(2 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return ""
		case <-ticker.C:
			if value := strings.TrimSpace(cfg.Get("SESSION_STRING")); value != "" {
				return value
			}
		}
	}
}

// userbotRestart cho phép Helper Bot huỷ userbot đang chạy sau khi đổi session.
var (
	userbotMu     sync.Mutex
	userbotCancel context.CancelFunc
)

func setUserbotRestart(cancel context.CancelFunc) {
	userbotMu.Lock()
	userbotCancel = cancel
	userbotMu.Unlock()
}

// restartUserbot dừng vòng chạy hiện tại; main dựng lại client với session mới.
func restartUserbot() {
	userbotMu.Lock()
	cancel := userbotCancel
	userbotMu.Unlock()
	if cancel != nil {
		cancel()
	}
}

// serve dựng client mới, chạy engine và chặn tới khi lỗi hoặc bị hủy.
func serve(parent context.Context, engine *Engine) error {
	ctx, cancel := context.WithCancel(parent)
	defer cancel()

	// Đọc lại mỗi lần dựng client: đăng nhập trong chat ghi SESSION_STRING mới
	// vào .env, và userbot phải bắt đầu chạy mà không cần khởi động lại tiến trình.
	sessionString := strings.TrimSpace(cfg.Get("SESSION_STRING"))
	if sessionString == "" {
		// Chưa đăng nhập: Helper Bot lo phần cài đặt. Chờ .env có session rồi chạy.
		logf("[ℹ️] Chưa có SESSION_STRING: chờ đăng nhập qua Helper Bot.")
		sessionString = waitForSession(ctx)
		if sessionString == "" {
			return nil
		}
		logf("[✅] Đã có session mới, khởi động userbot.")
	}

	var (
		stateMu  sync.RWMutex
		manager  *peers.Manager
		self     *tg.User
		dispatch = tg.NewUpdateDispatcher()
		client   *telegram.Client
	)
	// OnAnyNewMessage nhận cả chat thường lẫn supergroup/channel (UpdateNewChannelMessage).
	dispatch.OnAnyNewMessage(func(ctx context.Context, e tg.Entities, update tg.MessageClass) error {
		msg, ok := update.(*tg.Message)
		if !ok {
			return nil
		}
		stateMu.RLock()
		m, me := manager, self
		stateMu.RUnlock()
		if m == nil {
			return nil
		}
		return handleMessage(ctx, engine, client, m, me, e, msg)
	})
	handler := telegram.UpdateHandlerFunc(func(ctx context.Context, u tg.UpdatesClass) error {
		stateMu.RLock()
		m := manager
		stateMu.RUnlock()
		if m != nil {
			return m.UpdateHook(dispatch).Handle(ctx, u)
		}
		return dispatch.Handle(ctx, u)
	})

	client = telegram.NewClient(atoiOr(cfg.Get("API_ID"), 0), strings.TrimSpace(cfg.Get("API_HASH")),
		telegram.Options{
			SessionStorage: &telethonStorage{
				value: sessionString,
				// Telegram có thể đổi auth key; không ghi lại thì .env cầm key cũ
				// và lần khởi động sau bắt đăng nhập lại.
				onSave: func(value string) {
					if err := cfg.Set(map[string]string{"SESSION_STRING": value}); err != nil {
						logf("[⚠️] Không cập nhật được SESSION_STRING: %v", err)
					}
				},
			},
			UpdateHandler: handler,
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
		m := peers.Options{}.Build(client.API())
		if err := m.Init(ctx); err != nil {
			return fmt.Errorf("nạp peers: %w", err)
		}
		stateMu.Lock()
		manager, self = m, me
		stateMu.Unlock()
		// Log cần client đang chạy; engine, AFK và handler lệnh dùng chung hàng đợi.
		chatLog.Bind(client.API(), m)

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
