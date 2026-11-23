package main

import (
	"strings"
	"testing"
)

func TestLoginStateTransitions(t *testing.T) {
	var s loginState
	if s.current() != loginIdle {
		t.Fatalf("bước đầu = %v, want loginIdle", s.current())
	}
	s.set(loginPhone)
	if s.current() != loginPhone {
		t.Errorf("set không đổi bước")
	}
	s.remember("+84912345678", "hash123")
	if s.current() != loginCode {
		t.Errorf("remember phải chuyển sang loginCode")
	}
	phone, hash := s.credentials()
	if phone != "+84912345678" || hash != "hash123" {
		t.Errorf("credentials = (%q, %q)", phone, hash)
	}
	s.reset()
	if s.current() != loginIdle {
		t.Errorf("reset không xoá bước")
	}
	if phone, hash := s.credentials(); phone != "" || hash != "" {
		t.Errorf("reset không xoá SĐT/code hash: (%q, %q)", phone, hash)
	}
}

func TestLoginPromptMatchesStep(t *testing.T) {
	// Sai bước thì người dùng không biết bot đang chờ gì, và gõ lại từ đầu.
	h := &helper{}
	if h.loginPrompt("vi") != "" {
		t.Error("loginIdle phải không có câu hỏi")
	}
	h.login.set(loginPhone)
	if !strings.Contains(h.loginPrompt("vi"), "số điện thoại") {
		t.Errorf("loginPhone prompt = %q", h.loginPrompt("vi"))
	}
	h.login.set(loginCode)
	if !strings.Contains(h.loginPrompt("en"), "OTP") {
		t.Errorf("loginCode prompt en = %q", h.loginPrompt("en"))
	}
	h.login.set(loginPassword)
	if !strings.Contains(h.loginPrompt("en"), "2FA") {
		t.Errorf("loginPassword prompt en = %q", h.loginPrompt("en"))
	}
}

func TestCancelLoginResetsStateAndFlow(t *testing.T) {
	h := &helper{}
	h.login.set(loginCode)
	h.flow = &loginFlow{}
	h.cancelLogin()
	if h.login.current() != loginIdle {
		t.Error("cancelLogin không đưa về loginIdle")
	}
	if h.currentFlow() != nil {
		t.Error("cancelLogin không đóng client tạm")
	}
}

func TestHandleLoginInputIgnoresTextWhenIdle(t *testing.T) {
	// Ngoài wizard, văn bản tự do không được coi là SĐT/OTP.
	h := &helper{}
	if h.handleLoginInput(&botUser{text: "+84912345678"}, "vi") {
		t.Error("handleLoginInput tiêu thụ tin khi không có wizard")
	}
}
