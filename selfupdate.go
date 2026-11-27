package main

// Tự cập nhật code từ GitHub. Bản Python clone rồi merge + pip install; bản Go
// chỉ cần fast-forward rồi thoát: run.sh (hoặc systemd) build lại binary khi
// khởi động, nên không có bước cài thư viện nào.
//
// Không bao giờ tự áp dụng khi chỉ kiểm tra: phải có token xác nhận, và token
// gắn với đúng cặp commit đã hiện trên màn hình.

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/gotd/td/tg"
)

const (
	updateRepo   = "https://github.com/thinhzero/tg-name.git"
	updateBranch = "main"
	updateTTL    = 5 * time.Minute
	snapshotDir  = "snapshots"
)

var reCommit = regexp.MustCompile(`^[0-9a-f]{40,64}$`)

// UpdateError mang khoá i18n + tham số, như bản Python.
type UpdateError struct {
	Key    string
	Params map[string]string
}

func (e *UpdateError) Error() string { return e.Key }

func updateErr(key string, params ...string) *UpdateError {
	out := &UpdateError{Key: key, Params: map[string]string{}}
	for i := 0; i+1 < len(params); i += 2 {
		out.Params[params[i]] = params[i+1]
	}
	return out
}

// UpdatePlan là cặp commit đã kiểm tra, chờ xác nhận.
type UpdatePlan struct {
	Current    string
	Latest     string
	Ahead      int
	LocalAhead int
}

var (
	updateMu    sync.Mutex
	updateToken string
	updateReq   *UpdatePlan
	updateExp   time.Time
	updating    bool
	// gitEnv bỏ các biến có thể chuyển git sang repo khác.
	gitDropEnv = []string{
		"GIT_DIR", "GIT_WORK_TREE", "GIT_COMMON_DIR", "GIT_INDEX_FILE", "GIT_PREFIX",
		"GIT_OBJECT_DIRECTORY", "GIT_ALTERNATE_OBJECT_DIRECTORIES", "GIT_SHALLOW_FILE",
		"GIT_NAMESPACE", "GIT_CEILING_DIRECTORIES", "GIT_CONFIG", "GIT_CONFIG_COUNT",
		"GIT_CONFIG_PARAMETERS", "GIT_IMPLICIT_WORK_TREE", "GIT_CURL_VERBOSE",
	}
)

// repoDirOverride chỉ dùng cho test: trỏ thẳng vào repo tạm.
var repoDirOverride string

// repoDir là thư mục chứa code. Bot được build ngay trong repo (run.sh đặt
// binary cạnh source), nên thư mục binary chính là gốc repo.
func repoDir() string {
	if repoDirOverride != "" {
		return repoDirOverride
	}
	dir := projectDir()
	if cfg != nil {
		// Test và trường hợp chạy binary từ nơi khác: ưu tiên thư mục của .env.
		envDir := filepath.Dir(cfg.path)
		if _, err := os.Stat(filepath.Join(envDir, ".git")); err == nil {
			return envDir
		}
	}
	return dir
}

// git chạy git với môi trường đã lọc. Trả stdout, stderr, mã thoát.
func git(dir string, timeout time.Duration, args ...string) (string, string, int) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Dir = dir
	env := os.Environ()
	drop := map[string]bool{}
	for _, key := range gitDropEnv {
		drop[key] = true
	}
	clean := env[:0]
	for _, entry := range env {
		key, _, _ := strings.Cut(entry, "=")
		if drop[key] || strings.HasPrefix(key, "GIT_TRACE") ||
			strings.HasPrefix(key, "GIT_CONFIG_KEY_") || strings.HasPrefix(key, "GIT_CONFIG_VALUE_") {
			continue
		}
		clean = append(clean, entry)
	}
	// Không để git hỏi user/password: bot chạy không người trực.
	cmd.Env = append(clean, "LC_ALL=C", "GIT_TERMINAL_PROMPT=0", "GCM_INTERACTIVE=Never")
	cmd.Stdin = nil
	var out, errBuf strings.Builder
	cmd.Stdout = &out
	cmd.Stderr = &errBuf
	err := cmd.Run()
	if err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			return out.String(), errBuf.String(), exit.ExitCode()
		}
		if ctx.Err() != nil {
			return out.String(), errBuf.String(), -1
		}
		return out.String(), err.Error(), -1
	}
	return out.String(), errBuf.String(), 0
}

func gitOut(dir string, timeout time.Duration, args ...string) (string, error) {
	out, errText, code := git(dir, timeout, args...)
	if code != 0 {
		return "", fmt.Errorf("git %s: %s", strings.Join(args, " "), strings.TrimSpace(errText+out))
	}
	return strings.TrimSpace(out), nil
}

// checkCheckout xác nhận thư mục chạy bot đúng là gốc repo.
func checkCheckout(dir string) error {
	out, errText, code := git(dir, 30*time.Second, "rev-parse", "--show-toplevel")
	if code != 0 {
		lower := strings.ToLower(errText)
		switch {
		case strings.Contains(lower, "dubious ownership"), strings.Contains(lower, "unsafe repository"):
			return updateErr("self_update_git_ownership", "directory", dir)
		case strings.Contains(lower, "not a git repository"):
			return updateErr("self_update_not_git", "directory", dir)
		}
		return updateErr("self_update_command_failed", "details", esc(clipUnits(errText, 1800)))
	}
	root := strings.TrimSpace(out)
	if resolved, err := filepath.EvalSymlinks(root); err == nil {
		root = resolved
	}
	if resolved, err := filepath.EvalSymlinks(dir); err == nil {
		dir = resolved
	}
	if root != dir {
		return updateErr("self_update_wrong_directory", "directory", dir, "root", root)
	}
	return nil
}

func checkClean(dir string) error {
	out, _, code := git(dir, 60*time.Second, "status", "--porcelain", "--untracked-files=no")
	if code != 0 {
		return updateErr("self_update_command_failed", "details", "git status")
	}
	if strings.TrimSpace(out) != "" {
		return updateErr("self_update_dirty")
	}
	return nil
}

// updateCheck chỉ fetch lịch sử để đếm commit; không đổi working tree.
func updateCheck() (*UpdatePlan, error) {
	updateMu.Lock()
	if updating {
		updateMu.Unlock()
		return nil, updateErr("self_update_busy")
	}
	updateMu.Unlock()

	if _, err := exec.LookPath("git"); err != nil {
		return nil, updateErr("self_update_missing_git")
	}
	dir := repoDir()
	if err := checkCheckout(dir); err != nil {
		return nil, err
	}
	current, err := gitOut(dir, 60*time.Second, "rev-parse", "HEAD")
	if err != nil {
		return nil, updateErr("self_update_command_failed", "details", err.Error())
	}
	remote, errText, code := git(dir, 120*time.Second, "ls-remote", "--exit-code", updateRepo, "refs/heads/"+updateBranch)
	if code != 0 {
		return nil, updateErr("self_update_command_failed", "details", esc(clipUnits(errText, 1800)))
	}
	fields := strings.Fields(remote)
	if len(fields) == 0 || !reCommit.MatchString(fields[0]) {
		return nil, updateErr("self_update_command_failed", "details", "ls-remote không trả commit")
	}
	latest := fields[0]
	plan := &UpdatePlan{Current: current, Latest: latest}
	if current == latest {
		return plan, nil
	}

	shallow, _ := gitOut(dir, 30*time.Second, "rev-parse", "--is-shallow-repository")
	args := []string{"fetch", "--quiet", "--no-tags", "--no-write-fetch-head"}
	if shallow == "true" {
		args = append(args, "--unshallow")
	}
	args = append(args, "--", updateRepo, latest)
	if _, err := gitOut(dir, 300*time.Second, args...); err != nil {
		return nil, updateErr("self_update_command_failed", "details", esc(clipUnits(err.Error(), 1800)))
	}

	counts, err := gitOut(dir, 60*time.Second, "rev-list", "--left-right", "--count", current+"..."+latest)
	if err != nil {
		return nil, updateErr("self_update_command_failed", "details", err.Error())
	}
	var localAhead, ahead int
	if _, err := fmt.Sscan(counts, &localAhead, &ahead); err != nil {
		return nil, updateErr("self_update_command_failed", "details", "rev-list: "+counts)
	}
	plan.Ahead, plan.LocalAhead = ahead, localAhead

	// HEAD đổi trong lúc fetch nghĩa là có người can thiệp: bỏ, không đoán.
	if head, err := gitOut(dir, 30*time.Second, "rev-parse", "HEAD"); err != nil || head != current {
		return nil, updateErr("self_update_changed")
	}
	return plan, nil
}

func newUpdateToken(plan *UpdatePlan) string {
	buf := make([]byte, 12)
	if _, err := rand.Read(buf); err != nil {
		return ""
	}
	token := hex.EncodeToString(buf)
	updateMu.Lock()
	updateToken, updateReq, updateExp = token, plan, time.Now().Add(updateTTL)
	updateMu.Unlock()
	return token
}

// consumeUpdateToken trả plan đã xác nhận; token luôn bị xoá.
func consumeUpdateToken(token string) *UpdatePlan {
	updateMu.Lock()
	defer updateMu.Unlock()
	if updateToken == "" || token != updateToken || time.Now().After(updateExp) {
		updateToken, updateReq = "", nil
		return nil
	}
	plan := updateReq
	updateToken, updateReq = "", nil
	return plan
}

func cancelUpdate() {
	updateMu.Lock()
	updateToken, updateReq = "", nil
	updateMu.Unlock()
}

// isUpdating dùng cho /reset: đổi code giữa lúc reset là cách chắc chắn hỏng.
func isUpdating() bool {
	updateMu.Lock()
	defer updateMu.Unlock()
	return updating
}

// updateApply chỉ áp dụng đúng commit đã xác nhận. progress nhận khoá i18n.
func updateApply(plan *UpdatePlan, progress func(string)) (snapshot string, err error) {
	if plan == nil || !reCommit.MatchString(plan.Current) || !reCommit.MatchString(plan.Latest) {
		return "", updateErr("self_update_confirmation_required")
	}
	updateMu.Lock()
	if updating {
		updateMu.Unlock()
		return "", updateErr("self_update_busy")
	}
	updating = true
	updateMu.Unlock()
	defer func() {
		updateMu.Lock()
		updating = false
		updateMu.Unlock()
	}()

	dir := repoDir()
	if err := checkCheckout(dir); err != nil {
		return "", err
	}
	current, err := gitOut(dir, 60*time.Second, "rev-parse", "HEAD")
	if err != nil {
		return "", updateErr("self_update_command_failed", "details", err.Error())
	}
	if current != plan.Current {
		return "", updateErr("self_update_changed")
	}
	if plan.Latest == current {
		return "", nil
	}
	// Chỉ fast-forward: local có commit riêng thì git merge-base sẽ trả != 0.
	if _, _, code := git(dir, 60*time.Second, "merge-base", "--is-ancestor", current, plan.Latest); code != 0 {
		return "", updateErr("self_update_diverged")
	}
	if err := checkClean(dir); err != nil {
		return "", err
	}

	progress("self_update_snapshot")
	snapshot, err = createSnapshot(dir, plan.Current, plan.Latest)
	if err != nil {
		return "", updateErr("self_update_snapshot_failed", "details", err.Error())
	}

	progress("self_update_downloading")
	if err := verifyBuild(dir, plan.Latest); err != nil {
		return "", err
	}

	if err := checkClean(dir); err != nil {
		return "", err
	}
	if head, err := gitOut(dir, 30*time.Second, "rev-parse", "HEAD"); err != nil || head != current {
		return "", updateErr("self_update_changed")
	}
	progress("self_update_validating")
	if _, err := gitOut(dir, 180*time.Second, "merge", "--ff-only", "--no-edit", "--no-overwrite-ignore", plan.Latest); err != nil {
		return snapshot, updateErr("self_update_command_failed", "details", esc(clipUnits(err.Error(), 1800)))
	}
	// Thay luôn tgname trên đĩa (nếu đang chạy dạng binary dựng sẵn với systemd/pm2).
	rebuildInstalledBinary(dir)
	return snapshot, nil
}

func rebuildInstalledBinary(dir string) {
	target := filepath.Join(dir, "tgname")
	if !fileExists(target) {
		return
	}
	goBin := goToolchain(dir)
	if goBin == "" {
		return
	}
	staging := filepath.Join(dir, ".tgname.new")
	defer os.Remove(staging)
	cmd := exec.Command(goBin, "build", "-p", "1", "-gcflags=all=-c=1", "-trimpath", "-ldflags=-s -w", "-o", staging, ".")
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "CGO_ENABLED=0", "GOGC=50", "GOFLAGS=-mod=mod", "GOPROXY=off")
	if err := cmd.Run(); err != nil {
		return
	}
	if err := os.Rename(staging, target); err == nil {
		if head, err := gitOut(dir, 10*time.Second, "rev-parse", "HEAD"); err == nil && head != "" {
			_ = os.WriteFile(filepath.Join(dir, ".tgname.commit"), []byte(head+"\n"), 0o644)
		}
	}
}

// verifyBuild build thử commit mới ra file tạm trước khi đụng working tree:
// code không biên dịch được thì không được thay mã đang chạy.
func verifyBuild(dir, commit string) error {
	// Tạo worktree tạm: không đổi file nào của bản đang chạy.
	tmp, err := os.MkdirTemp("", "tg-name-verify-")
	if err != nil {
		return updateErr("self_update_snapshot_failed", "details", err.Error())
	}
	defer os.RemoveAll(tmp)
	worktree := filepath.Join(tmp, "src")
	if _, err := gitOut(dir, 120*time.Second, "worktree", "add", "--detach", worktree, commit); err != nil {
		return updateErr("self_update_command_failed", "details", esc(clipUnits(err.Error(), 1800)))
	}
	defer func() {
		_, _, _ = git(dir, 60*time.Second, "worktree", "remove", "--force", worktree)
	}()

	if err := validateSource(worktree); err != nil {
		return err
	}
	goBin := goToolchain(dir)
	if goBin == "" {
		// run.sh tự tải Go khi khởi động; thiếu Go không phải lỗi cập nhật.
		// ponytail: bỏ qua kiểm tra build khi máy chưa có Go, run.sh sẽ build và
		// nếu hỏng thì snapshot còn để rollback.
		return nil
	}
	cmd := exec.Command(goBin, "build", "-p", "1", "-gcflags=all=-c=1", "-o", filepath.Join(tmp, "verify"), ".")
	cmd.Dir = worktree
	cmd.Env = append(os.Environ(), "CGO_ENABLED=0", "GOGC=50", "GOFLAGS=-mod=mod", "GOPROXY=off")
	// GOPROXY=off: chỉ dùng module đã có trong cache, không tải mạng lúc cập nhật.
	if out, err := cmd.CombinedOutput(); err != nil {
		return updateErr("self_update_invalid_source", "details", esc(clipUnits(string(out), 1200)))
	}
	return nil
}

// goToolchain tìm go trong PATH hoặc bản cài cục bộ của run.sh.
func goToolchain(dir string) string {
	if path, err := exec.LookPath("go"); err == nil {
		return path
	}
	local := filepath.Join(dir, ".go", "bin", "go")
	if info, err := os.Stat(local); err == nil && !info.IsDir() {
		return local
	}
	return ""
}

// validateSource chặn file cấu hình/dữ liệu cá nhân lọt vào bản cập nhật, và
// kiểm tra mã Go parse được.
func validateSource(root string) error {
	files, err := gitOut(root, 60*time.Second, "ls-files", "-z")
	if err != nil {
		return updateErr("self_update_command_failed", "details", err.Error())
	}
	for _, name := range strings.Split(files, "\x00") {
		if name == "" {
			continue
		}
		clean := filepath.ToSlash(name)
		base := filepath.Base(clean)
		lower := strings.ToLower(base)
		switch {
		case base == ".env", base == "name.txt":
			return updateErr("self_update_unsafe_file", "filename", base)
		case strings.Contains(lower, ".session"):
			return updateErr("self_update_unsafe_file", "filename", base)
		case strings.HasPrefix(clean, snapshotDir+"/"), strings.HasPrefix(clean, ".update-status/"):
			return updateErr("self_update_unsafe_file", "filename", clean)
		case strings.HasPrefix(lower, ".env.") && lower != ".env.example":
			return updateErr("self_update_unsafe_file", "filename", base)
		case strings.Contains(clean, ".."):
			return updateErr("self_update_unsafe_file", "filename", clean)
		}
	}
	return nil
}

// createSnapshot lưu bản source hiện tại vào snapshots/<timestamp>-<commit>/
// để có thể quay lại nếu bản mới hỏng. Không chứa .env, session hay key.
func createSnapshot(dir, current, latest string) (string, error) {
	if _, err := exec.LookPath("git"); err != nil {
		return "", fmt.Errorf("thiếu git")
	}
	files, err := gitOut(dir, 60*time.Second, "ls-files", "--cached", "--others", "--exclude-standard", "-z")
	if err != nil {
		return "", err
	}
	stamp := time.Now().Format("20060102-150405")
	name := filepath.Join(snapshotDir, fmt.Sprintf("%s-%s", stamp, current[:7]))
	target := filepath.Join(dir, name)
	if err := os.MkdirAll(target, 0o700); err != nil {
		return "", err
	}
	secrets := append(shellSecrets(), cfg.Get("API_ID"))
	total := 0
	for _, rel := range strings.Split(files, "\x00") {
		if rel == "" || !snapshotAllowed(rel) {
			continue
		}
		data, err := os.ReadFile(filepath.Join(dir, rel))
		if err != nil {
			continue
		}
		total += len(data)
		// Chặn snapshot phình to: source repo bình thường chỉ vài MB.
		if total > 32<<20 {
			return "", fmt.Errorf("snapshot quá lớn")
		}
		body := redact(string(data), secrets)
		dest := filepath.Join(target, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(dest), 0o700); err != nil {
			return "", err
		}
		if err := os.WriteFile(dest, []byte(body), 0o600); err != nil {
			return "", err
		}
	}
	meta := fmt.Sprintf("current=%s\nlatest=%s\ntime=%s\n", current, latest, time.Now().Format(time.RFC3339))
	if err := os.WriteFile(filepath.Join(target, "SNAPSHOT.txt"), []byte(meta), 0o600); err != nil {
		return "", err
	}
	pruneSnapshots(dir)
	return name, nil
}

// snapshotAllowed lọc file được đưa vào snapshot: bỏ secret, session, build.
func snapshotAllowed(rel string) bool {
	clean := filepath.ToSlash(rel)
	base := filepath.Base(clean)
	lower := strings.ToLower(base)
	switch {
	case base == ".env", base == "name.txt", lower == "tgname":
		return false
	case strings.HasPrefix(lower, ".env.") && lower != ".env.example":
		return false
	case strings.Contains(clean, ".."), strings.Contains(clean, "\x00"):
		return false
	}
	for _, part := range strings.Split(clean, "/") {
		switch part {
		case ".git", snapshotDir, ".update-status", ".venv", "venv", "env", "__pycache__", "node_modules", ".go":
			return false
		}
	}
	// Chỉ source và tài liệu; không copy binary, ảnh, DB.
	switch strings.ToLower(filepath.Ext(base)) {
	case ".go", ".mod", ".sum", ".json", ".md", ".sh", ".txt", ".yml", ".yaml", ".example", ".service", ".py":
		return true
	}
	return base == ".gitignore" || base == "makefile" || base == "dockerfile"
}

// pruneSnapshots giữ 20 bản gần nhất: đủ để rollback, không ăn hết đĩa.
func pruneSnapshots(dir string) {
	entries, err := os.ReadDir(filepath.Join(dir, snapshotDir))
	if err != nil {
		return
	}
	var names []string
	for _, entry := range entries {
		if entry.IsDir() {
			names = append(names, entry.Name())
		}
	}
	if len(names) <= 20 {
		return
	}
	sort.Strings(names)
	for _, name := range names[:len(names)-20] {
		_ = os.RemoveAll(filepath.Join(dir, snapshotDir, name))
	}
}

// updateCheckText là toàn bộ luồng /updatecheck: kiểm tra, rồi trả tin nhắn.
// userbot = true thì không trả bàn phím mà in lệnh xác nhận kèm token, vì
// tài khoản người dùng không tự bấm được nút inline của chính nó.
func updateCheckText(lang string, userbot bool) (string, tg.ReplyMarkupClass) {
	plan, err := updateCheck()
	if err != nil {
		return updateErrorText(err, lang), nil
	}
	if plan.Ahead == 0 && plan.LocalAhead == 0 {
		return tf(lang, "self_update_latest", map[string]string{"commit": plan.Current[:7]}), nil
	}
	if plan.LocalAhead > 0 {
		return tf(lang, "self_update_compare_diverged", map[string]string{
			"ahead": fmt.Sprint(plan.Ahead), "local": fmt.Sprint(plan.LocalAhead),
		}), nil
	}
	token := newUpdateToken(plan)
	text := tf(lang, "self_update_offer", map[string]string{
		"count": fmt.Sprint(plan.Ahead), "old": plan.Current[:7], "new": plan.Latest[:7],
	})
	if userbot {
		return text + tf(lang, "self_update_text_confirm", map[string]string{"token": token}), nil
	}
	confirm, cancel := "✅ Có, cập nhật", "❌ Không"
	if lang == "en" {
		confirm, cancel = "✅ Yes, update", "❌ No"
	}
	return text, keyboard([]btn{
		{confirm, "updateconfirm:" + token},
		{cancel, "updatecancel:" + token},
	})
}

func updateErrorText(err error, lang string) string {
	var upd *UpdateError
	if errors.As(err, &upd) {
		params := map[string]string{}
		for key, value := range upd.Params {
			params[key] = esc(value)
		}
		return tf(lang, upd.Key, params)
	}
	return tf(lang, "self_update_command_failed", map[string]string{"details": esc(clipUnits(err.Error(), 1800))})
}

// pendingUpdate là thông báo "đã cập nhật xong" chờ gửi sau khi khởi động lại.
// Bản Python giữ cả id/owner/env để chống gửi trùng qua nhiều kênh; bản Go chỉ
// có một admin và một file, nên xoá file sau khi gửi là đủ.
type pendingUpdate struct {
	From     string `json:"from"`
	To       string `json:"to"`
	Snapshot string `json:"snapshot"`
	Time     string `json:"time"`
}

func pendingPath() string {
	return filepath.Join(repoDir(), ".update-status", "pending.json")
}

// writePendingUpdate ghi lại cặp commit vừa áp dụng trước khi thoát.
func writePendingUpdate(plan *UpdatePlan, snapshot string) error {
	path := pendingPath()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	body, err := json.Marshal(pendingUpdate{
		From: plan.Current, To: plan.Latest, Snapshot: snapshot,
		Time: time.Now().Format(time.RFC3339),
	})
	if err != nil {
		return err
	}
	// Ghi file tạm rồi đổi tên: mất điện giữa chừng không để lại JSON hỏng.
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, body, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// takePendingUpdate đọc và xoá thông báo; trả nil nếu không có hoặc hỏng.
func takePendingUpdate() *pendingUpdate {
	path := pendingPath()
	if info, err := os.Lstat(path); err != nil || info.Mode()&os.ModeSymlink != 0 {
		return nil
	}
	body, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	_ = os.Remove(path)
	var p pendingUpdate
	if err := json.Unmarshal(body, &p); err != nil {
		return nil
	}
	// Chỉ báo khi HEAD thật sự là commit mới: bản cũ vẫn chạy thì thông báo sai.
	head, err := gitOut(repoDir(), 30*time.Second, "rev-parse", "HEAD")
	if err != nil || head != p.To || !reCommit.MatchString(p.From) || len(p.From) < 7 {
		return nil
	}
	return &p
}

// deliverUpdateNotice gửi thông báo hoàn tất cập nhật cho admin sau restart.
func (h *helper) deliverUpdateNotice(lang string) {
	p := takePendingUpdate()
	if p == nil {
		return
	}
	text := tf(lang, "self_update_completed", map[string]string{
		"old": p.From[:7], "new": p.To[:7], "snapshot": esc(p.Snapshot),
	})
	chatLog.Emit("update", map[string]string{
		"action": p.From[:7] + " → " + p.To[:7], "status": "Restart completed",
	}, "")
	h.sendToAdmin(text)
}
