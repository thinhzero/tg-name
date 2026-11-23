package main

// Bọc session.TelethonSession thành JSON mà gotd Loader đọc được, và ghi ngược
// lại SESSION_STRING khi gotd cập nhật session (ví dụ sau khi đăng nhập hoặc
// khi auth key được chuyển DC). Nhờ vậy bản Go và bản Python dùng chung .env.

import (
	"context"
	"encoding/json"
	"sync"

	"github.com/gotd/td/session"
)

type sessionJSON struct {
	Version int          `json:"version"`
	Data    session.Data `json:"data"`
}

func marshalSession(data *session.Data) ([]byte, error) {
	return json.Marshal(sessionJSON{Version: 1, Data: *data})
}

type telethonStorage struct {
	value string

	mu     sync.Mutex
	onSave func(string) // gọi khi chuỗi Telethon thay đổi; nil = không ghi
	saved  string
}

func (s *telethonStorage) LoadSession(context.Context) ([]byte, error) {
	s.mu.Lock()
	value := s.value
	s.mu.Unlock()
	if value == "" {
		return nil, session.ErrNotFound
	}
	data, err := session.TelethonSession(value)
	if err != nil {
		return nil, err
	}
	return marshalSession(data)
}

// StoreSession nhận JSON của gotd và ghi lại dạng Telethon. Không có hook thì
// bỏ qua, để .env không bị ghi đè ngoài ý muốn.
func (s *telethonStorage) StoreSession(_ context.Context, raw []byte) error {
	if len(raw) == 0 {
		return nil
	}
	var parsed sessionJSON
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return err
	}
	encoded, err := encodeTelethonSession(&parsed.Data)
	if err != nil {
		return err
	}

	s.mu.Lock()
	changed := encoded != s.saved && encoded != s.value
	callback := s.onSave
	s.saved = encoded
	s.mu.Unlock()
	if changed && callback != nil {
		callback(encoded)
	}
	return nil
}

// setSession thay chuỗi Telethon đang dùng (sau khi đăng nhập trong chat).
func (s *telethonStorage) setSession(value string) {
	s.mu.Lock()
	s.value = value
	s.mu.Unlock()
}
