package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// newGitRepo tạo repo tạm có một commit, trả (dir, HEAD).
func newGitRepo(t *testing.T) (string, string) {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("không có git")
	}
	dir := t.TempDir()
	run := func(args ...string) string {
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(),
			"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t", "GIT_COMMITTER_NAME=t",
			"GIT_COMMITTER_EMAIL=t@t", "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null",
		)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	run("init", "-q")
	if err := os.WriteFile(filepath.Join(dir, "main.go"), []byte("package main\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	run("add", "-A")
	run("commit", "-q", "-m", "init")
	return dir, run("rev-parse", "HEAD")
}

func TestUpdateTokenIsSingleUse(t *testing.T) {
	cancelUpdate()
	plan := &UpdatePlan{Current: strings.Repeat("a", 40), Latest: strings.Repeat("b", 40)}
	token := newUpdateToken(plan)
	if token == "" {
		t.Fatal("không tạo được token")
	}
	if got := consumeUpdateToken(token); got != plan {
		t.Fatal("token đúng phải trả plan")
	}
	// Lần hai phải hỏng: nếu không, một cú bấm đúp sẽ cập nhật hai lần.
	if got := consumeUpdateToken(token); got != nil {
		t.Error("token đã dùng vẫn còn hiệu lực")
	}
}

func TestUpdateTokenRejectsWrongValue(t *testing.T) {
	cancelUpdate()
	plan := &UpdatePlan{Current: strings.Repeat("a", 40), Latest: strings.Repeat("b", 40)}
	token := newUpdateToken(plan)
	if got := consumeUpdateToken(token + "x"); got != nil {
		t.Error("token sai phải bị từ chối")
	}
	// Token sai cũng phải xoá luôn token thật: kẻ gửi bừa không được để treo.
	if got := consumeUpdateToken(token); got != nil {
		t.Error("token thật phải bị huỷ sau lần thử sai")
	}
	if got := consumeUpdateToken(""); got != nil {
		t.Error("token rỗng phải bị từ chối")
	}
}

func TestUpdateTokenExpires(t *testing.T) {
	cancelUpdate()
	plan := &UpdatePlan{Current: strings.Repeat("a", 40), Latest: strings.Repeat("b", 40)}
	token := newUpdateToken(plan)
	updateMu.Lock()
	updateExp = time.Now().Add(-time.Second)
	updateMu.Unlock()
	if got := consumeUpdateToken(token); got != nil {
		t.Error("token hết hạn vẫn dùng được")
	}
}

func TestUpdateApplyRequiresPlan(t *testing.T) {
	if _, err := updateApply(nil, func(string) {}); err == nil {
		t.Fatal("plan nil phải bị từ chối")
	}
	bad := &UpdatePlan{Current: "xyz", Latest: strings.Repeat("b", 40)}
	if _, err := updateApply(bad, func(string) {}); err == nil {
		t.Fatal("commit không phải hash phải bị từ chối")
	}
}

func TestSnapshotAllowedFiltersSecrets(t *testing.T) {
	blocked := []string{
		".env", "name.txt", "tgname", ".env.local", ".env.production",
		"data/bot.session", "data/bot.session-journal",
		"snapshots/20250101-000000-abc1234/main.go",
		".update-status/pending.json",
		"../etc/passwd",
		".git/config", "venv/lib/x.py", "__pycache__/a.pyc", ".go/bin/go",
	}
	for _, rel := range blocked {
		if snapshotAllowed(rel) {
			t.Errorf("%q phải bị loại khỏi snapshot", rel)
		}
	}
	allowed := []string{".env.example", "main.go", "go.mod", "go.sum", "i18n.json",
		"README.md", "run.sh", "name.service", "conf.yml", ".gitignore"}
	for _, rel := range allowed {
		if !snapshotAllowed(rel) {
			t.Errorf("%q phải được đưa vào snapshot", rel)
		}
	}
}

func TestValidateSourceRejectsCommittedSecrets(t *testing.T) {
	dir, _ := newGitRepo(t)
	if err := validateSource(dir); err != nil {
		t.Fatalf("repo sạch bị từ chối: %v", err)
	}
	for _, secret := range []string{".env", "name.txt", "data/bot.session", ".env.local"} {
		path := filepath.Join(dir, secret)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for _, args := range [][]string{{"add", "-A"}, {"commit", "-q", "-m", "secrets", "--no-verify"}} {
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t",
			"GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	err := validateSource(dir)
	var upd *UpdateError
	if err == nil {
		t.Fatal("commit chứa .env phải bị từ chối")
	}
	if !asUpdateError(err, &upd) || upd.Key != "self_update_unsafe_file" {
		t.Errorf("khoá lỗi = %v, want self_update_unsafe_file", err)
	}
}

func asUpdateError(err error, target **UpdateError) bool {
	upd, ok := err.(*UpdateError)
	if ok {
		*target = upd
	}
	return ok
}

func TestPendingUpdateRoundTrip(t *testing.T) {
	dir, head := newGitRepo(t)
	repoDirOverride = dir
	defer func() { repoDirOverride = "" }()

	plan := &UpdatePlan{Current: strings.Repeat("a", 40), Latest: head}
	if err := writePendingUpdate(plan, "snapshots/x"); err != nil {
		t.Fatal(err)
	}
	p := takePendingUpdate()
	if p == nil {
		t.Fatal("thông báo bị mất")
	}
	if p.From != plan.Current || p.To != head || p.Snapshot != "snapshots/x" {
		t.Errorf("payload sai: %+v", p)
	}
	// Gửi một lần rồi xoá: thông báo lặp lại mỗi lần /start là lỗi khó chịu.
	if again := takePendingUpdate(); again != nil {
		t.Error("thông báo phải bị xoá sau khi gửi")
	}
}

func TestPendingUpdateIgnoredWhenHeadDiffers(t *testing.T) {
	dir, head := newGitRepo(t)
	repoDirOverride = dir
	defer func() { repoDirOverride = "" }()

	// Commit mới không phải HEAD: bản cũ vẫn đang chạy thì không báo "đã xong".
	plan := &UpdatePlan{Current: strings.Repeat("a", 40), Latest: strings.Repeat("b", 40)}
	if err := writePendingUpdate(plan, "snapshots/x"); err != nil {
		t.Fatal(err)
	}
	if p := takePendingUpdate(); p != nil {
		t.Errorf("báo nhầm khi HEAD (%s) chưa phải commit mới: %+v", head[:7], p)
	}
}

func TestPendingUpdateRejectsBrokenJSON(t *testing.T) {
	dir, _ := newGitRepo(t)
	repoDirOverride = dir
	defer func() { repoDirOverride = "" }()

	path := filepath.Join(dir, ".update-status", "pending.json")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	if p := takePendingUpdate(); p != nil {
		t.Error("JSON hỏng phải trả nil, không panic")
	}
	if _, err := os.Stat(path); err == nil {
		t.Error("file hỏng phải bị xoá để lần sau không kẹt")
	}
}

func TestPendingUpdateEscapesSnapshotPath(t *testing.T) {
	// Snapshot do git sinh ra nhưng vẫn escape trước khi nhét vào HTML.
	dir, head := newGitRepo(t)
	repoDirOverride = dir
	defer func() { repoDirOverride = "" }()

	plan := &UpdatePlan{Current: strings.Repeat("a", 40), Latest: head}
	if err := writePendingUpdate(plan, "<b>evil</b>"); err != nil {
		t.Fatal(err)
	}
	text := tf("vi", "self_update_completed", map[string]string{
		"old": "aaaaaaa", "new": "bbbbbbb", "snapshot": esc("<b>evil</b>"),
	})
	if strings.Contains(text, "<b>evil</b>") {
		t.Errorf("HTML chưa được escape:\n%s", text)
	}
}
