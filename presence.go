package main

// AFK: tự trả lời khi có người nhắn, có cooldown và tự xóa sau N giây.

import (
	"fmt"
	"html"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

var reAfkTime = regexp.MustCompile(`(?i)^([0-9]{1,6})([smh]?)$`)
var reAfkBad = regexp.MustCompile(`(?i)^[+-]?[0-9]+(?:\.[0-9]+)?[smh]?$`)

const defaultAfkDelete = 10

// parseAfkArgs trả (giây tự xóa, lý do). Số không đơn vị = giây.
func parseAfkArgs(arg string) (int, string, error) {
	arg = strings.TrimSpace(arg)
	if arg == "" {
		return defaultAfkDelete, "", nil
	}
	token, rest, _ := strings.Cut(arg, " ")
	token = strings.TrimSpace(token)
	rest = strings.TrimSpace(rest)

	if m := reAfkTime.FindStringSubmatch(token); m != nil {
		n, err := strconv.Atoi(m[1])
		if err != nil {
			return 0, "", fmt.Errorf("invalid AFK deletion time")
		}
		mult := map[string]int{"": 1, "s": 1, "m": 60, "h": 3600}[strings.ToLower(m[2])]
		secs := n * mult
		if secs < 1 || secs > 86400 {
			return 0, "", fmt.Errorf("AFK deletion time must be between 1 second and 24 hours")
		}
		return secs, rest, nil
	}
	if reAfkBad.MatchString(token) {
		return 0, "", fmt.Errorf("invalid AFK deletion time")
	}
	return defaultAfkDelete, arg, nil
}

func elapsed(seconds int) string {
	if seconds < 0 {
		seconds = 0
	}
	d := seconds / 86400
	h := (seconds % 86400) / 3600
	m := (seconds % 3600) / 60
	s := seconds % 60
	return fmt.Sprintf("%dd %dh %dm %ds", d, h, m, s)
}

type Presence struct {
	mu          sync.Mutex
	since       time.Time
	active      bool
	reason      string
	cooldown    time.Duration
	deleteAfter int
	replies     map[string]time.Time
}

func NewPresence() *Presence {
	return &Presence{cooldown: 60 * time.Second, deleteAfter: defaultAfkDelete, replies: map[string]time.Time{}}
}

func (p *Presence) Enable(reason string, deleteAfter int) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if len(reason) > 500 {
		reason = reason[:500]
	}
	p.since = time.Now()
	p.active = true
	p.reason = strings.TrimSpace(reason)
	if deleteAfter > 0 {
		p.deleteAfter = deleteAfter
	}
	p.replies = map[string]time.Time{}
}

func (p *Presence) Disable() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.active = false
	p.reason = ""
	p.replies = map[string]time.Time{}
}

func (p *Presence) Active() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.active
}

func (p *Presence) Notice(lang, name string) string {
	p.mu.Lock()
	reason, since, deleteAfter := p.reason, p.since, p.deleteAfter
	p.mu.Unlock()
	if reason == "" {
		reason = t(lang, "afk_no_reason")
	}
	if name != "" {
		return tf(lang, "afk_reply", map[string]string{
			"name": html.EscapeString(name), "duration": elapsed(int(time.Since(since).Seconds())),
			"reason": html.EscapeString(reason),
		})
	}
	return tf(lang, "afk_enabled", map[string]string{
		"reason": html.EscapeString(reason), "delete_after": strconv.Itoa(deleteAfter),
	})
}

// ShouldReply kiểm cooldown theo (chat, người gửi).
func (p *Presence) ShouldReply(chatID, senderID int64) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	key := fmt.Sprintf("%d:%d", chatID, senderID)
	now := time.Now()
	if last, ok := p.replies[key]; ok && now.Sub(last) < p.cooldown {
		return false
	}
	p.replies[key] = now
	if len(p.replies) > 1024 {
		for k := range p.replies {
			delete(p.replies, k)
			if len(p.replies) <= 1024 {
				break
			}
		}
	}
	return true
}

func (p *Presence) DeleteAfter() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.deleteAfter
}

// Reason trả lý do AFK hiện tại ("" nếu không có).
func (p *Presence) Reason() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.reason
}

// Since trả thời điểm bật AFK.
func (p *Presence) Since() time.Time {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.since
}
