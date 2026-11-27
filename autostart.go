package main

// Autostart: chạy bot cùng OS, không cần sudo. Ưu tiên systemd user unit,
// rồi Termux:Boot, cuối cùng crontab @reboot. Bản Go này chạy chính binary Go
// (không chạy qua trình thông dịch).

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

const (
	unitName    = "tg-name.service"
	cronMark    = "# tg-name-autostart"
	termuxDir   = ".termux/boot"
	termuxStart = "start-tg-name.sh"
)

// autostartCommand trả lệnh khởi động bot: binary đang chạy.
func autostartCommand() []string {
	if exe, err := os.Executable(); err == nil {
		return []string{exe}
	}
	return []string{"tgname"}
}

// shellQuote bọc đối số trong nháy đơn để an toàn trong unit/crontab.
func shellQuote(s string) string {
	if s == "" {
		return "''"
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

func joinQuoted(parts []string) string {
	out := make([]string, len(parts))
	for i, part := range parts {
		out[i] = shellQuote(part)
	}
	return strings.Join(out, " ")
}

func runCommand(args []string) (bool, string) {
	cmd := exec.Command(args[0], args[1:]...)
	output, err := cmd.CombinedOutput()
	text := strings.TrimSpace(string(output))
	if err != nil {
		if text == "" {
			text = err.Error()
		}
		return false, text
	}
	return true, text
}

func homeDir() string {
	home, _ := os.UserHomeDir()
	return home
}

func unitPath() string {
	return filepath.Join(homeDir(), ".config", "systemd", "user", unitName)
}

func wantsPath() string {
	return filepath.Join(homeDir(), ".config", "systemd", "user", "default.target.wants", unitName)
}

func termuxScriptPath() string {
	return filepath.Join(homeDir(), termuxDir, termuxStart)
}

func isTermux() bool {
	return strings.Contains(os.Getenv("PREFIX"), "com.termux") || dirExists("/data/data/com.termux")
}

func dirExists(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.IsDir()
}

func fileExists(path string) bool {
	info, err := os.Stat(path)
	return err == nil && !info.IsDir()
}

func projectDir() string {
	if exe, err := os.Executable(); err == nil {
		return filepath.Dir(exe)
	}
	wd, _ := os.Getwd()
	return wd
}

func unitText() string {
	return fmt.Sprintf(
		"[Unit]\nDescription=Telegram Profile Updater\nAfter=network-online.target\n\n"+
			"[Service]\nType=simple\nWorkingDirectory=%s\nExecStart=%s\nRestart=always\nRestartPreventExitStatus=2\nRestartSec=10\n\n"+
			"[Install]\nWantedBy=default.target\n",
		projectDir(), joinQuoted(autostartCommand()),
	)
}

func termuxText() string {
	return fmt.Sprintf("#!/data/data/com.termux/files/usr/bin/sh\ncd %s || exit 1\nexec %s\n",
		shellQuote(projectDir()), joinQuoted(autostartCommand()))
}

// autostartStatus trả backend đang bật, "" nếu chưa bật. Đọc symlink thay vì
// gọi systemctl: menu vẽ lại mỗi lần bấm nút.
func autostartStatus() string {
	if fileExists(unitPath()) {
		if pathExists(wantsPath()) {
			return "systemd"
		}
	}
	if fileExists(termuxScriptPath()) {
		return "termux"
	}
	if ok, out := runCommand([]string{"crontab", "-l"}); ok && strings.Contains(out, cronMark) {
		return "cron"
	}
	return ""
}

func pathExists(path string) bool {
	_, err := os.Lstat(path)
	return err == nil
}

func autostartBackend() string {
	if !isTermux() && lookPath("systemctl") != "" {
		return "systemd"
	}
	if isTermux() {
		return "termux"
	}
	if lookPath("crontab") != "" {
		return "cron"
	}
	return ""
}

func lookPath(name string) string {
	path, err := exec.LookPath(name)
	if err != nil {
		return ""
	}
	return path
}

// autostartEnable trả (ok, backend, message).
func autostartEnable() (bool, string, string) {
	switch choice := autostartBackend(); choice {
	case "systemd":
		path := unitPath()
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			return false, choice, fmt.Sprintf("Không tạo được %s: %v", filepath.Dir(path), err)
		}
		if err := os.WriteFile(path, []byte(unitText()), 0o644); err != nil {
			return false, choice, fmt.Sprintf("Không ghi được %s: %v", path, err)
		}
		runCommand([]string{"systemctl", "--user", "daemon-reload"})
		ok, out := runCommand([]string{"systemctl", "--user", "enable", "--now", unitName})
		// status() đọc symlink này; systemctl enable thường tạo nó, tự tạo nếu không.
		if wants := wantsPath(); !pathExists(wants) {
			_ = os.MkdirAll(filepath.Dir(wants), 0o755)
			_ = os.Symlink(path, wants)
		}
		// enable-linger: chạy cùng máy, không cần đăng nhập.
		runCommand([]string{"loginctl", "enable-linger", os.Getenv("USER")})
		return ok, choice, out
	case "termux":
		path := termuxScriptPath()
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			return false, choice, fmt.Sprintf("Không tạo được %s: %v", filepath.Dir(path), err)
		}
		if err := os.WriteFile(path, []byte(termuxText()), 0o700); err != nil {
			return false, choice, fmt.Sprintf("Không ghi được %s: %v", path, err)
		}
		return true, choice, "Cần cài app Termux:Boot để script trong ~/.termux/boot chạy."
	case "cron":
		ok, current := runCommand([]string{"crontab", "-l"})
		var lines []string
		if ok {
			for _, line := range strings.Split(current, "\n") {
				if strings.TrimSpace(line) != "" && !strings.Contains(line, cronMark) {
					lines = append(lines, line)
				}
			}
		}
		line := fmt.Sprintf("@reboot cd %s && %s >/dev/null 2>&1 %s",
			shellQuote(projectDir()), joinQuoted(autostartCommand()), cronMark)
		lines = append(lines, line)
		cmd := exec.Command("crontab", "-")
		cmd.Stdin = strings.NewReader(strings.Join(lines, "\n") + "\n")
		if err := cmd.Run(); err != nil {
			return false, choice, err.Error()
		}
		return true, choice, ""
	default:
		return false, "", "Không tìm thấy systemd, Termux:Boot hay crontab."
	}
}

// autostartDisable dọn mọi backend từng bật, không chỉ backend hiện tại.
func autostartDisable() (bool, string) {
	var errs []string
	if fileExists(unitPath()) {
		runCommand([]string{"systemctl", "--user", "disable", "--now", unitName})
		for _, path := range []string{wantsPath(), unitPath()} {
			if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
				errs = append(errs, err.Error())
			}
		}
		runCommand([]string{"systemctl", "--user", "daemon-reload"})
	}
	if fileExists(termuxScriptPath()) {
		if err := os.Remove(termuxScriptPath()); err != nil && !os.IsNotExist(err) {
			errs = append(errs, err.Error())
		}
	}
	if ok, current := runCommand([]string{"crontab", "-l"}); ok && strings.Contains(current, cronMark) {
		var kept []string
		for _, line := range strings.Split(current, "\n") {
			if !strings.Contains(line, cronMark) {
				kept = append(kept, line)
			}
		}
		body := strings.Join(kept, "\n")
		if len(kept) > 0 {
			body += "\n"
		}
		cmd := exec.Command("crontab", "-")
		cmd.Stdin = strings.NewReader(body)
		if err := cmd.Run(); err != nil {
			errs = append(errs, err.Error())
		}
	}
	return len(errs) == 0, strings.Join(errs, "; ")
}

// autostartToggle đảo trạng thái, trả (đang bật, backend, message).
func autostartToggle() (bool, string, string) {
	if autostartStatus() != "" {
		ok, message := autostartDisable()
		if !ok {
			return false, "", message
		}
		return false, "", ""
	}
	ok, backend, message := autostartEnable()
	return ok && autostartStatus() != "", backend, message
}
