package main

import (
	"context"
	"strings"
	"testing"

	"github.com/gotd/td/session"
)

func TestTelethonSessionRoundTrip(t *testing.T) {
	// gotd chỉ đọc định dạng này; nếu encoder sai thì .env ghi ra sẽ không
	// đăng nhập lại được và người dùng mất session.
	key := make([]byte, 256)
	for i := range key {
		key[i] = byte(i)
	}
	original := &session.Data{DC: 4, Addr: "149.154.167.51:443", AuthKey: key}

	encoded, err := encodeTelethonSession(original)
	if err != nil {
		t.Fatalf("encode: %v", err)
	}
	if !strings.HasPrefix(encoded, "1") {
		t.Fatalf("thiếu byte phiên bản: %q", encoded[:1])
	}

	decoded, err := session.TelethonSession(encoded)
	if err != nil {
		t.Fatalf("gotd không đọc lại được chuỗi mình vừa tạo: %v", err)
	}
	if decoded.DC != original.DC {
		t.Errorf("DC = %d, want %d", decoded.DC, original.DC)
	}
	if decoded.Addr != original.Addr {
		t.Errorf("Addr = %q, want %q", decoded.Addr, original.Addr)
	}
	if string(decoded.AuthKey) != string(original.AuthKey) {
		t.Error("auth key khác sau khi round-trip")
	}
}

func TestTelethonSessionIPv6(t *testing.T) {
	key := make([]byte, 256)
	data := &session.Data{DC: 2, Addr: "[2001:67c:4e8:f002::a]:443", AuthKey: key}
	encoded, err := encodeTelethonSession(data)
	if err != nil {
		t.Fatalf("encode IPv6: %v", err)
	}
	decoded, err := session.TelethonSession(encoded)
	if err != nil {
		t.Fatalf("decode IPv6: %v", err)
	}
	if decoded.DC != 2 || decoded.Addr != data.Addr {
		t.Errorf("round-trip IPv6 = DC %d %q", decoded.DC, decoded.Addr)
	}
}

func TestTelethonSessionRejectsBadInput(t *testing.T) {
	if _, err := encodeTelethonSession(&session.Data{DC: 2, Addr: "example.com:443", AuthKey: make([]byte, 256)}); err == nil {
		t.Error("tên miền phải bị từ chối: Telethon chỉ lưu IP")
	}
	if _, err := encodeTelethonSession(&session.Data{DC: 2, Addr: "1.2.3.4:443", AuthKey: make([]byte, 100)}); err == nil {
		t.Error("auth key sai độ dài phải bị từ chối")
	}
}

func TestTelethonSessionFillsAddressWhenMissing(t *testing.T) {
	// Sau khi đăng nhập mới, gotd không set Data.Addr. Không tra IP theo DC thì
	// encoder báo lỗi và người dùng không lưu được session.
	key := make([]byte, 256)
	for dc := 1; dc <= 5; dc++ {
		encoded, err := encodeTelethonSession(&session.Data{DC: dc, AuthKey: key})
		if err != nil {
			t.Fatalf("DC %d: %v", dc, err)
		}
		decoded, err := session.TelethonSession(encoded)
		if err != nil {
			t.Fatalf("DC %d decode: %v", dc, err)
		}
		if decoded.DC != dc {
			t.Errorf("DC = %d, want %d", decoded.DC, dc)
		}
		if decoded.Addr == "" || strings.HasPrefix(decoded.Addr, ":") {
			t.Errorf("DC %d: địa chỉ rỗng (%q)", dc, decoded.Addr)
		}
	}
}

func TestStorageCapturesSessionStringAfterLogin(t *testing.T) {
	// Wizard đăng nhập đọc lại chuỗi từ đây; StoreSession không ghi thì
	// người dùng đăng nhập xong vẫn không có SESSION_STRING.
	storage := &telethonStorage{}
	key := make([]byte, 256)
	raw, err := marshalSession(&session.Data{DC: 2, Addr: "149.154.167.41:443", AuthKey: key})
	if err != nil {
		t.Fatal(err)
	}
	if err := storage.StoreSession(context.Background(), raw); err != nil {
		t.Fatalf("StoreSession: %v", err)
	}
	storage.mu.Lock()
	saved := storage.saved
	storage.mu.Unlock()
	if saved == "" {
		t.Fatal("không giữ lại chuỗi Telethon sau khi lưu session")
	}
	decoded, err := session.TelethonSession(saved)
	if err != nil {
		t.Fatalf("chuỗi giữ lại không đọc được: %v", err)
	}
	if decoded.DC != 2 {
		t.Errorf("DC = %d, want 2", decoded.DC)
	}
}

func TestStorageEmptyMeansNoSession(t *testing.T) {
	// Client tạm chưa kết nối: phải báo chưa có, không trả chuỗi rác.
	if _, err := (&telethonStorage{}).LoadSession(context.Background()); err != session.ErrNotFound {
		t.Errorf("LoadSession rỗng = %v, want session.ErrNotFound", err)
	}
}
