package main

// Đăng nhập userbot ngay trong chat Helper Bot: SĐT → OTP → 2FA, rồi lưu
// SESSION_STRING vào .env. Dùng client riêng để không gián đoạn bot đang chạy.

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/gotd/td/telegram"
	"github.com/gotd/td/telegram/auth"
	"github.com/gotd/td/tg"
	"github.com/gotd/td/tgerr"
)

var (
	errPasswordNeeded = errors.New("cần mật khẩu 2FA")
	errNoSession      = errors.New("Telegram chưa trả session sau khi đăng nhập")
)

// loginFlow giữ client tạm sống giữa các bước nhập liệu: gotd không cho đăng
// nhập nhiều bước trên client đang chạy sẵn.
type loginFlow struct {
	client  *telegram.Client
	flow    *auth.Client
	storage *telethonStorage
	cancel  context.CancelFunc
	ready   chan struct{}
	err     error
}

// startLogin mở client tạm và chờ kết nối xong.
func startLogin(parent context.Context) (*loginFlow, error) {
	ctx, cancel := context.WithCancel(parent)
	storage := &telethonStorage{}
	client := telegram.NewClient(atoiOr(cfg.Get("API_ID"), 0), strings.TrimSpace(cfg.Get("API_HASH")),
		telegram.Options{SessionStorage: storage})
	f := &loginFlow{client: client, storage: storage, cancel: cancel, ready: make(chan struct{})}

	go func() {
		err := client.Run(ctx, func(ctx context.Context) error {
			f.flow = client.Auth()
			close(f.ready)
			<-ctx.Done()
			return nil
		})
		if err != nil {
			f.err = err
			select {
			case <-f.ready:
			default:
				close(f.ready)
			}
		}
	}()

	select {
	case <-f.ready:
		if f.flow == nil {
			cancel()
			if f.err != nil {
				return nil, f.err
			}
			return nil, errors.New("không kết nối được tới Telegram")
		}
		return f, nil
	case <-time.After(30 * time.Second):
		cancel()
		return nil, errors.New("hết thời gian kết nối tới Telegram")
	}
}

func (f *loginFlow) close() {
	if f != nil && f.cancel != nil {
		f.cancel()
	}
}

// sendLoginCode gửi OTP, trả code hash rỗng nếu tài khoản đã đăng nhập sẵn.
func (f *loginFlow) sendLoginCode(ctx context.Context, phone string) (string, error) {
	sent, err := f.flow.SendCode(ctx, phone, auth.SendCodeOptions{})
	if err != nil {
		return "", err
	}
	switch code := sent.(type) {
	case *tg.AuthSentCode:
		return code.PhoneCodeHash, nil
	case *tg.AuthSentCodeSuccess:
		return "", nil
	default:
		return "", fmt.Errorf("phản hồi gửi mã không hỗ trợ: %T", sent)
	}
}

func (f *loginFlow) signIn(ctx context.Context, phone, code, codeHash string) error {
	_, err := f.flow.SignIn(ctx, phone, code, codeHash)
	if errors.Is(err, auth.ErrPasswordAuthNeeded) || tgerr.Is(err, "SESSION_PASSWORD_NEEDED") {
		return errPasswordNeeded
	}
	return err
}

func (f *loginFlow) signInPassword(ctx context.Context, password string) error {
	_, err := f.flow.Password(ctx, password)
	return err
}

// sessionString trả SESSION_STRING đã lưu. gotd chỉ ghi session qua
// StoreSession, nên chuỗi được bắt ở đó chứ không đọc lại từ client.
func (f *loginFlow) sessionString() (string, error) {
	f.storage.mu.Lock()
	value := f.storage.value
	f.storage.mu.Unlock()
	if value != "" {
		return value, nil
	}
	f.storage.mu.Lock()
	saved := f.storage.saved
	f.storage.mu.Unlock()
	if saved != "" {
		return saved, nil
	}
	return "", errNoSession
}

func (f *loginFlow) self(ctx context.Context) (*tg.User, error) {
	return f.client.Self(ctx)
}

// loginStep là bước đang chờ admin nhập.
type loginStep int

const (
	loginIdle loginStep = iota
	loginPhone
	loginCode
	loginPassword
)

// loginState là máy trạng thái nhập liệu của wizard đăng nhập.
type loginState struct {
	mu       sync.Mutex
	step     loginStep
	phone    string
	codeHash string
}

func (l *loginState) current() loginStep {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.step
}

func (l *loginState) set(step loginStep) {
	l.mu.Lock()
	l.step = step
	l.mu.Unlock()
}

// remember lưu SĐT + code hash sau khi gửi OTP thành công.
func (l *loginState) remember(phone, codeHash string) {
	l.mu.Lock()
	l.phone, l.codeHash, l.step = phone, codeHash, loginCode
	l.mu.Unlock()
}

func (l *loginState) credentials() (phone, codeHash string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.phone, l.codeHash
}

func (l *loginState) reset() {
	l.mu.Lock()
	l.step, l.phone, l.codeHash = loginIdle, "", ""
	l.mu.Unlock()
}
