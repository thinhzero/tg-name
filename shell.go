package main

// /shell: chạy lệnh Linux/Termux cho admin, có timeout, giới hạn output và che
// secret.

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"sync"
	"syscall"
	"time"
)

var (
	reShellSecretValue = []*regexp.Regexp{
		regexp.MustCompile(`(?i)\b(appid|api_key|apikey|token|access_token|key)=[^&\s"'<>]+`),
		regexp.MustCompile(`(?:gh[pousr]_[A-Za-z0-9]{20,}|github_pat_[A-Za-z0-9_]{20,})`),
		regexp.MustCompile(`\b\d{6,12}:[A-Za-z0-9_-]{30,}\b`),
	}
	rePrivateKey  = regexp.MustCompile(`(?s)-----BEGIN [^\n]*PRIVATE KEY-----.*?(?:-----END [^\n]*PRIVATE KEY-----|$)`)
	reSensitiveNM = regexp.MustCompile(`(?i)(?:^|_)(?:TOKEN|SECRET|PASSWORD|PASSWD|API_KEY|API_HASH|SESSION_STRING|PRIVATE_KEY)(?:_|$)`)
	reOSC         = regexp.MustCompile("\x1b\\][^\x07]*?(?:\x07|\x1b\\\\)")
	reCSISeq      = regexp.MustCompile("\x1b\\[[0-?]*[ -/]*[@-~]")
)

var sensitiveKeys = map[string]bool{
	"BOT_TOKEN": true, "API_HASH": true, "SESSION_STRING": true,
	"WEATHER_API": true, "LASTFM_API_KEY": true,
}

const (
	shellTimeout   = 30 * time.Second
	shellMaxOutput = 65536
	shellMaxCmd    = 4096
)

// shellError bọc khoá i18n để câu báo lỗi dịch được.
type shellError struct{ key string }

func (e shellError) Error() string { return e.key }

type shellResult struct {
	command    string
	output     string
	returncode int
	timedOut   bool
	cancelled  bool
	truncated  bool
}

var shellMu sync.Mutex

// shellSecrets gom giá trị cần che: cả khoá trong .env lẫn biến môi trường
// nhạy cảm (biến môi trường bị xoá trước khi chạy lệnh).
func shellSecrets() []string {
	var out []string
	for key, value := range cfg.All() {
		if value != "" && (sensitiveKeys[key] || reSensitiveNM.MatchString(key)) {
			out = append(out, value)
		}
	}
	return out
}

// redact che secret đã biết và các mẫu phổ biến (token URL, GitHub token,
// bot token, private key).
func redact(text string, secrets []string) string {
	unique := map[string]bool{}
	var values []string
	for _, value := range secrets {
		if value != "" && !unique[value] {
			unique[value] = true
			values = append(values, value)
		}
	}
	// Giá trị dài trước: che chuỗi con ngắn trước sẽ để lộ phần còn lại.
	sort.Slice(values, func(i, j int) bool { return len(values[i]) > len(values[j]) })
	for _, value := range values {
		text = strings.ReplaceAll(text, value, "[REDACTED]")
	}
	for _, re := range reShellSecretValue {
		text = re.ReplaceAllString(text, "$1[REDACTED]")
	}
	text = rePrivateKey.ReplaceAllString(text, "[REDACTED PRIVATE KEY]")
	return text
}

func normalizeShell(command string) (string, error) {
	command = strings.TrimSpace(command)
	if strings.HasPrefix(command, "{") && strings.HasSuffix(command, "}") {
		command = strings.TrimSpace(command[1 : len(command)-1])
	}
	if command == "" || len(command) > shellMaxCmd || strings.ContainsRune(command, 0) {
		return "", shellError{"shell_usage"}
	}
	return command, nil
}

// stripControl bỏ escape màu/điều khiển terminal, giữ newline và tab.
func stripControl(text string) string {
	text = reOSC.ReplaceAllString(text, "")
	text = reCSISeq.ReplaceAllString(text, "")
	var b strings.Builder
	b.Grow(len(text))
	for _, r := range text {
		if r == '\n' || r == '\t' || (r >= 32 && r != 127) {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// runShell chạy lệnh với timeout mặc định 30 giây.
func runShell(command string) (shellResult, error) {
	return runShellTimeout(command, shellTimeout)
}

// runShellTimeout cho phép lệnh dài hơn (speedtest cần tới 120 giây).
func runShellTimeout(command string, timeout time.Duration) (shellResult, error) {
	return runShellCtx(context.Background(), command, timeout)
}

func runShellCtx(parent context.Context, command string, timeout time.Duration) (shellResult, error) {
	if !isLinuxOrAndroid() {
		return shellResult{}, shellError{"shell_linux_only"}
	}
	command, err := normalizeShell(command)
	if err != nil {
		return shellResult{}, err
	}
	if !shellMu.TryLock() {
		return shellResult{}, shellError{"shell_busy"}
	}
	defer shellMu.Unlock()

	shellPath := lookPath("bash")
	if shellPath == "" {
		shellPath = lookPath("sh")
	}
	if shellPath == "" {
		return shellResult{}, shellError{"shell_missing_shell"}
	}

	secrets := shellSecrets()
	ctx, cancel := context.WithTimeout(parent, timeout)
	defer cancel()

	cmd := exec.Command(shellPath, "-c", command)
	cmd.Dir = projectRoot()
	cmd.Env = shellEnv()
	cmd.Stdin = nil
	// Setpgid để kill cả nhóm tiến trình con khi timeout.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	var out bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &out

	if err := cmd.Start(); err != nil {
		return shellResult{}, shellError{"shell_failed"}
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()

	timedOut, cancelled := false, false
	select {
	case <-ctx.Done():
		cancelled = parent.Err() != nil
		timedOut = !cancelled
		killGroup(cmd)
		<-done
	case <-done:
	}

	text := out.String()
	truncated := false
	if len(text) > shellMaxOutput {
		text = text[:shellMaxOutput]
		truncated = true
	}
	code := -1
	if cmd.ProcessState != nil {
		code = cmd.ProcessState.ExitCode()
	}
	return shellResult{
		command:    redact(command, secrets),
		output:     redact(strings.TrimSpace(stripControl(text)), secrets),
		returncode: code,
		timedOut:   timedOut,
		cancelled:  cancelled,
		truncated:  truncated,
	}, nil
}

func killGroup(cmd *exec.Cmd) {
	if cmd.Process == nil {
		return
	}
	// Lấy PID làm PGID vì Setpgid đặt con làm trưởng nhóm.
	_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
}

// shellEnv sao chép môi trường nhưng bỏ biến nhạy cảm, để lệnh không đọc được
// BOT_TOKEN/API_HASH.
func shellEnv() []string {
	env := os.Environ()
	out := make([]string, 0, len(env))
	for _, entry := range env {
		key, _, ok := strings.Cut(entry, "=")
		if ok && (sensitiveKeys[key] || reSensitiveNM.MatchString(key)) {
			continue
		}
		out = append(out, entry)
	}
	return out
}

func isLinuxOrAndroid() bool {
	// Termux cũng báo linux; chỉ Windows/macOS mới bị từ chối.
	return runtime.GOOS == "linux" || runtime.GOOS == "android"
}

// clippedHTML cắt theo đơn vị UTF-16 của Telegram, escape từng ký tự.
func clippedHTML(text string, budget int) (string, bool) {
	var b strings.Builder
	size := 0
	for _, r := range text {
		part := esc(string(r))
		units := textUnits(part)
		if size+units > budget {
			return b.String() + "…", true
		}
		b.WriteString(part)
		size += units
	}
	return b.String(), false
}

func formatShellResult(result shellResult, lang string) string {
	command, cmdShort := clippedHTML(result.command, 500)
	output := result.output
	if output == "" {
		output = t(lang, "shell_empty_output")
	}
	output, outShort := clippedHTML(output, 2500)
	text := fmt.Sprintf("💻 <b>Shell · Linux / Termux</b>\n<code>%s</code>\nExit: <code>%d</code>\n<pre>%s</pre>",
		command, result.returncode, output)
	if result.timedOut {
		text += "\n" + t(lang, "shell_timeout")
	}
	if result.truncated || outShort || cmdShort {
		text += "\n" + t(lang, "shell_truncated")
	}
	return text
}
