package main

// Lệnh tự điều khiển trong chat của chính tài khoản (.status, .name, .afk, ...).

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"time"

	"github.com/gotd/td/telegram"
	"github.com/gotd/td/telegram/peers"
	"github.com/gotd/td/tg"
)

var (
	reCommand = regexp.MustCompile(`^\.(help|status|update|updaterandom|lsrandom|rmrandom|cancel|previewbio|afk|on|ping|whois|speedtest|speetest|speed|sp|l|updatecheck|updateconfirm|updatecancel|loghere|unloghere|logconfig|logtypes|name|setname|basename|city|pause|resume|nameformat|setnameformat|bioformat|setbio|bio|lastfm|music|preview|weather|lang)(?:\s+([\s\S]+))?$`)
	reHost    = regexp.MustCompile(`^[A-Za-z0-9_.:-]{1,253}$`)
	reIPv4    = regexp.MustCompile(`(?:\d{1,3}\.){3}\d{1,3}`)
)

type commandContext struct {
	engine   *Engine
	client   *telegram.Client
	manager  *peers.Manager
	self     *tg.User
	lang     string
	chatID   int64
	msgID    int
	peer     tg.InputPeerClass
	editFunc func(text string) error
}

func registerCommands(d *tg.UpdateDispatcher, engine *Engine, client *telegram.Client, manager *peers.Manager, self *tg.User) {
	d.OnNewMessage(func(ctx context.Context, e tg.Entities, update *tg.UpdateNewMessage) error {
		msg, ok := update.Message.(*tg.Message)
		if !ok {
			return nil
		}
		return handleMessage(ctx, engine, client, manager, self, msg)
	})
}

func handleMessage(ctx context.Context, engine *Engine, client *telegram.Client, manager *peers.Manager, self *tg.User, msg *tg.Message) error {
	peer, err := manager.FromInputPeer(ctx, inputPeerFor(msg))
	if err != nil {
		return nil
	}
	cc := &commandContext{
		engine: engine, client: client, manager: manager, self: self,
		lang: cfg.Lang(), chatID: peerIDOf(msg.PeerID), msgID: msg.ID, peer: peer.InputPeer(),
	}

	if msg.Out {
		text := strings.TrimSpace(msg.Message)
		match := reCommand.FindStringSubmatch(text)
		if match == nil {
			return nil
		}
		cc.editFunc = func(text string) error {
			return editHTML(ctx, client.API(), cc.peer, msg.ID, text)
		}
		// Chỉ ghi tên lệnh, không ghi tham số: tham số có thể chứa link riêng tư.
		chatLog.Emit("command", map[string]string{"command": "." + match[1]}, "")
		return cc.runCommand(ctx, match[1], strings.TrimSpace(match[2]))
	}

	return cc.handleAfk(ctx, msg)
}

// peerIDOf lấy ID số của peer, không phân biệt user/chat/channel.
func peerIDOf(p tg.PeerClass) int64 {
	switch peer := p.(type) {
	case *tg.PeerUser:
		return peer.UserID
	case *tg.PeerChat:
		return peer.ChatID
	case *tg.PeerChannel:
		return peer.ChannelID
	}
	return 0
}

// inputPeerFor lấy peer thô từ update; access hash đã có trong entities cache.
func inputPeerFor(msg *tg.Message) tg.InputPeerClass {
	switch p := msg.PeerID.(type) {
	case *tg.PeerUser:
		return &tg.InputPeerUser{UserID: p.UserID}
	case *tg.PeerChat:
		return &tg.InputPeerChat{ChatID: p.ChatID}
	case *tg.PeerChannel:
		return &tg.InputPeerChannel{ChannelID: p.ChannelID}
	}
	return &tg.InputPeerEmpty{}
}

func (cc *commandContext) runCommand(ctx context.Context, cmd, arg string) error {
	engine := cc.engine
	lang := cc.lang

	switch cmd {
	case "help":
		return cc.edit(helpText(lang))
	case "status":
		name, bio, lastErr, lastUpdate, count, _ := engine.Snapshot()
		engine.mu.Lock()
		acc, id := engine.accountName, engine.accountID
		engine.mu.Unlock()
		return cc.edit(fmt.Sprintf(
			"📊 <b>STATUS</b>\n👤 <code>%s</code> (%d)\n📝 Tên: <code>%s</code>\n📄 Bio: <code>%s</code>\n🔁 Cập nhật: %d lần\n🕒 Lần cuối: %s\n⚠️ Lỗi: %s",
			esc(acc), id, esc(name), esc(bio), count, esc(lastUpdate), esc(orDefault(lastErr, "không"))))
	case "update":
		engine.Trigger()
		return cc.edit("🔄 <i>Đã gửi yêu cầu cập nhật profile ngay lập tức...</i>")
	case "cancel":
		// Hủy việc đang chờ: tải file, hoặc để trống nếu không có gì chạy.
		key := "tasks_not_running"
		if cancelTransfer() {
			key = "tasks_cancelled"
		}
		return cc.edit(t(lang, key))
	case "updatecheck":
		go func() {
			// Userbot không gắn nút inline vào tin của chính nó: token in ra text.
			text, _ := updateCheckText(lang, true)
			_ = cc.editFunc(text)
		}()
		return cc.edit(t(lang, "self_update_checking"))
	case "updateconfirm", "updatecancel":
		confirm := cmd == "updateconfirm"
		plan := consumeUpdateToken(strings.TrimSpace(arg))
		if plan == nil {
			return cc.edit(t(lang, "self_update_expired"))
		}
		if !confirm {
			cancelUpdate()
			return cc.edit(t(lang, "self_update_cancelled"))
		}
		go func() {
			snapshot, err := updateApply(plan, func(key string) { _ = cc.editFunc(t(lang, key)) })
			if err != nil {
				_ = cc.editFunc(updateErrorText(err, lang))
				return
			}
			_ = cc.editFunc(tf(lang, "self_update_restarting", map[string]string{
				"old": plan.Current[:7], "new": plan.Latest[:7], "snapshot": esc(snapshot),
			}))
			if err := writePendingUpdate(plan, snapshot); err != nil {
				logf("[⚠️] Không ghi được thông báo cập nhật: %v", err)
			}
			time.Sleep(1500 * time.Millisecond)
			os.Exit(0)
		}()
		return cc.edit(t(lang, "self_update_downloading"))
	case "pause":
		engine.SetPaused(true)
		return cc.edit("⏸️ <i>Đã tạm dừng tự động cập nhật profile!</i>")
	case "resume":
		engine.SetPaused(false)
		engine.Trigger()
		return cc.edit("▶️ <i>Đã tiếp tục tự động cập nhật profile!</i>")
	case "lang":
		switch strings.ToLower(arg) {
		case "en", "english", "anh":
			if err := cfg.Set(map[string]string{"LANGUAGE": "en"}); err != nil {
				return cc.edit("❌ Không ghi được .env: " + esc(err))
			}
			cc.lang = "en"
			engine.Trigger()
			return cc.edit(t("en", "lang_switched"))
		case "vi", "vietnamese", "viet", "tiengviet":
			if err := cfg.Set(map[string]string{"LANGUAGE": "vi"}); err != nil {
				return cc.edit("❌ Không ghi được .env: " + esc(err))
			}
			cc.lang = "vi"
			engine.Trigger()
			return cc.edit(t("vi", "lang_switched"))
		}
		return cc.edit(fmt.Sprintf("🌐 <b>Ngôn ngữ:</b> <code>%s</code>\n• <code>.lang en</code> / <code>.lang vi</code>", esc(cfg.Lang())))
	case "name", "setname", "basename":
		if arg == "" {
			return cc.edit("⚠️ <i>Vui lòng nhập tên mới. Ví dụ:</i> <code>.name HzzMonet</code>")
		}
		if err := cfg.Set(map[string]string{"BASE_NAME": arg}); err != nil {
			return cc.edit("❌ Không ghi được .env: " + esc(err))
		}
		engine.Trigger()
		return cc.edit(fmt.Sprintf("✅ <i>Đã đổi BASE_NAME thành:</i> <b>%s</b>", esc(arg)))
	case "city":
		if arg == "" {
			return cc.edit("⚠️ <i>Vui lòng nhập thành phố mới. Ví dụ:</i> <code>.city Ha Noi</code>")
		}
		if err := cfg.Set(map[string]string{"CITY": arg}); err != nil {
			return cc.edit("❌ Không ghi được .env: " + esc(err))
		}
		engine.Trigger()
		return cc.edit(fmt.Sprintf("✅ <i>Đã đổi thành phố thành:</i> <b>%s</b>", esc(arg)))
	case "nameformat", "setnameformat":
		if arg == "" {
			return cc.edit("⚠️ <i>Nhập mẫu. Ví dụ:</i> <code>.nameformat {base_name} | HH:mm - DD/MM/YYYY</code>")
		}
		if err := cfg.Set(map[string]string{"NAME_FORMAT": arg}); err != nil {
			return cc.edit("❌ Không ghi được .env: " + esc(err))
		}
		engine.Trigger()
		return cc.edit(fmt.Sprintf("✅ <i>Đã đổi NAME_FORMAT!</i>\n• <b>Mẫu:</b> <code>%s</code>", esc(arg)))
	case "previewbio":
		// Luôn là thẻ phân tích; đổi mẫu là việc của .bioformat.
		return cc.edit(newBioPreviewCard(cc.lang))
	case "bioformat", "bio", "setbio":
		// `.bio` không tham số = thẻ phân tích bio (giống bản Python).
		if arg == "" && cmd == "bio" {
			return cc.edit(newBioPreviewCard(cc.lang))
		}
		if arg == "" {
			return cc.edit("⚠️ <i>Nhập mẫu. Ví dụ:</i> <code>.bioformat {weather} ⏰ HH:mm</code>")
		}
		if err := cfg.Set(map[string]string{"BIO_FORMAT": arg}); err != nil {
			return cc.edit("❌ Không ghi được .env: " + esc(err))
		}
		engine.Trigger()
		return cc.edit(fmt.Sprintf("✅ <i>Đã đổi BIO_FORMAT!</i>\n• <b>Mẫu:</b> <code>%s</code>", esc(arg)))
	case "lastfm":
		if arg == "" {
			return cc.edit(fmt.Sprintf("🎵 <i>Last.fm hiện tại:</i> <code>%s</code>\n<i>Để đổi:</i> <code>.lastfm &lt;username&gt;</code>",
				esc(orDefault(cfg.Get("LASTFM_USERNAME"), "chưa cấu hình"))))
		}
		if err := cfg.Set(map[string]string{"LASTFM_USERNAME": arg}); err != nil {
			return cc.edit("❌ Không ghi được .env: " + esc(err))
		}
		engine.Trigger()
		return cc.edit(fmt.Sprintf("✅ <i>Đã kết nối Last.fm:</i> <b>%s</b>", esc(arg)))
	case "music":
		_, _, _, _, _, music := engine.Snapshot()
		if music.Formatted == "" {
			return cc.edit("🎵 <i>Không có bài hát nào đang phát.</i>")
		}
		return cc.edit(fmt.Sprintf("🎧 <b>ĐANG NGHE:</b> %s\n• <b>Bài:</b> <code>%s</code>\n• <b>Ca sĩ:</b> <code>%s</code>\n• <b>Scrobbles:</b> <code>%s</code>",
			esc(music.Formatted), esc(music.Track), esc(music.Artist), esc(music.Scrobbles)))
	case "weather":
		engine.mu.Lock()
		w := engine.weather
		engine.mu.Unlock()
		return cc.edit(fmt.Sprintf("🌤️ <b>%s</b>\n%s\n🌡️ %s (cảm nhận %s)\n💦 %s 💨 %s\n🌅 %s 🌇 %s",
			esc(strings.ToUpper(w.City)), esc(w.Desc), esc(w.Temp), esc(w.FeelsLike),
			esc(w.Humidity), esc(w.Wind), esc(w.Sunrise), esc(w.Sunset)))
	case "preview":
		return cc.edit(cc.previewText())
	case "afk":
		secs, reason, err := parseAfkArgs(arg)
		if err != nil {
			return cc.edit(t(lang, "afk_usage"))
		}
		engine.presence.Enable(reason, secs)
		return cc.edit(engine.presence.Notice(lang, ""))
	case "on":
		engine.presence.Disable()
		return cc.edit(t(lang, "afk_disabled"))
	case "ping":
		return cc.edit(cc.pingText(arg))
	case "whois":
		if strings.TrimSpace(arg) == "" {
			return cc.edit(t(lang, "lookup_whois_usage"))
		}
		go func(text string) {
			_ = cc.editFunc(whoisText(text, lang))
		}(arg)
		return cc.edit(t(lang, "lookup_working"))
	case "l", "link":
		if strings.TrimSpace(arg) == "" {
			return cc.edit(t(lang, "transfer_usage"))
		}
		if _, err := checkTransferURL(arg); err != nil {
			return cc.edit(t(lang, "transfer_unsafe"))
		}
		go func(url string) {
			status := func(text string) { _ = cc.editFunc(text) }
			text := transferText(ctx, cc.client.API(), cc.peer, cc.msgID, url, lang, status)
			_ = cc.editFunc(text)
		}(arg)
		return cc.edit(t(lang, "transfer_starting"))
	case "speedtest", "speetest", "speed", "sp":
		go func() {
			_ = cc.editFunc(speedtestText(lang))
		}()
		return cc.edit(t(lang, "speed_running"))
	case "loghere", "unloghere", "logconfig", "logtypes":
		text := chatLog.Command(cmd, arg, lang, cc.chatID)
		if cmd == "unloghere" {
			return cc.edit(text)
		}
		// Bảng có nút bấm: sửa tin lệnh thành bảng, không gửi thêm tin.
		panel, kb := chatLog.Panel(randomNonce(), cc.chatID, lang)
		return editHTMLMarkup(ctx, cc.client.API(), cc.peer, cc.msgID, panel, kb)
	case "updaterandom", "lsrandom", "rmrandom":
		pages := randomCommand(cc.engine.names, cmd, arg, lang)
		if len(pages) == 1 {
			return cc.edit(pages[0])
		}
		// Nhiều trang: sửa tin lệnh bằng trang đầu rồi gửi phần còn lại.
		if err := cc.edit(pages[0]); err != nil {
			return err
		}
		for _, page := range pages[1:] {
			_, _ = sendHTML(ctx, cc.client.API(), cc.peer, page, 0)
		}
		return nil
	}
	return nil
}

func (cc *commandContext) edit(text string) error {
	if cc.editFunc == nil {
		return nil
	}
	return cc.editFunc(text)
}

func (cc *commandContext) previewText() string {
	engine := cc.engine
	engine.mu.Lock()
	name, bio := engine.currentName, engine.currentBio
	engine.mu.Unlock()
	return fmt.Sprintf("👤 <b>Tên:</b> <code>%s</code> (%d/64)\n📄 <b>Bio:</b> <code>%s</code> (%d/70)",
		esc(name), textUnits(name), esc(bio), textUnits(bio))
}

func (cc *commandContext) pingText(target string) string {
	return pingTextFor(cc.lang, target)
}

// pingTextFor dùng chung cho userbot và Helper Bot; IP/host luôn bị che.
func pingTextFor(lang, target string) string {
	target = strings.TrimSpace(target)
	if target != "" && (!reHost.MatchString(target) || strings.HasPrefix(target, "-")) {
		return t(lang, "ping_usage")
	}
	started := time.Now()
	latency := float64(time.Since(started).Microseconds()) / 1000
	uptime := elapsed(int(time.Since(startedAt).Seconds()))

	out := tf(lang, "ping_result", map[string]string{
		"latency": fmt.Sprintf("%.2f", latency), "uptime": uptime,
	})
	if target == "" {
		return out
	}

	path, err := exec.LookPath("ping")
	if err != nil {
		return out + "\n<pre>" + esc(t(lang, "ping_missing")) + "</pre>"
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	raw, err := exec.CommandContext(ctx, path, "-c", "1", "-W", "2", target).Output()
	label := target
	if reIPv4.MatchString(target) || strings.Contains(target, ":") {
		label = "hidden"
	}
	body := t(lang, "ping_failed")
	if err == nil {
		if m := regexp.MustCompile(`\btime\s*([=<])\s*([0-9]{1,8}(?:\.[0-9]{1,6})?)\s*ms\b`).FindStringSubmatch(string(raw)); m != nil {
			body = "RTT: " + m[1] + m[2] + " ms"
		}
	}
	return out + fmt.Sprintf("\n🌐 <code>%s</code>\n<pre>%s</pre>\n🔒 IP: <code>hidden</code>", esc(label), esc(body))
}

// handleAfk trả lời tin đến khi AFK bật.
func (cc *commandContext) handleAfk(ctx context.Context, msg *tg.Message) error {
	engine := cc.engine
	if !engine.presence.Active() {
		return nil
	}
	if msg.FromID == nil {
		return nil
	}
	senderID := peerIDOf(msg.FromID)
	engine.mu.Lock()
	ownerID := engine.accountID
	engine.mu.Unlock()
	if senderID == ownerID || senderID == 777000 {
		return nil
	}
	if _, viaBot := msg.GetViaBotID(); viaBot {
		return nil
	}

	isPrivate := false
	switch msg.PeerID.(type) {
	case *tg.PeerUser:
		isPrivate = true
	}
	if !isPrivate && !msg.Mentioned {
		return nil
	}
	if !engine.presence.ShouldReply(cc.chatID, senderID) {
		return nil
	}

	text := engine.presence.Notice(cc.lang, cfg.Get("BASE_NAME"))
	// Log AFK kèm link tin gốc: link là cách duy nhất biết người ta đã nhắn gì.
	chatLog.Emit("afk", map[string]string{
		"chat":     fmt.Sprint(cc.chatID),
		"sender":   fmt.Sprintf("%d", senderID),
		"reason":   engine.presence.Reason(),
		"duration": elapsed(int(time.Since(engine.presence.Since()).Seconds())),
		"status":   "AFK",
	}, messageLink(msg.PeerID, msg.ID))
	msgID, err := sendHTML(ctx, cc.client.API(), cc.peer, text, msg.ID)
	if err != nil {
		return nil
	}

	// Tự xóa sau N giây, không giữ goroutine nếu bot dừng.
	if msgID == 0 {
		return nil
	}
	go func() {
		time.Sleep(time.Duration(engine.presence.DeleteAfter()) * time.Second)
		_, _ = cc.client.API().MessagesDeleteMessages(context.Background(), &tg.MessagesDeleteMessagesRequest{
			Revoke: true, ID: []int{msgID},
		})
	}()
	return nil
}

func sentMessageID(updates tg.UpdatesClass) int {
	switch u := updates.(type) {
	case *tg.Updates:
		for _, item := range u.Updates {
			if m, ok := item.(*tg.UpdateNewMessage); ok {
				if msg, ok := m.Message.(*tg.Message); ok {
					return msg.ID
				}
			}
		}
	case *tg.UpdatesCombined:
		for _, item := range u.Updates {
			if m, ok := item.(*tg.UpdateNewMessage); ok {
				if msg, ok := m.Message.(*tg.Message); ok {
					return msg.ID
				}
			}
		}
	}
	return 0
}

func randomID() int64 {
	return time.Now().UnixNano()
}

// randomNonce là mã ngắn gắn bảng log với tin nhắn đã gửi, để nút bấm ở bảng
// cũ không sửa được bảng mới.
func randomNonce() string {
	buf := make([]byte, 6)
	if _, err := rand.Read(buf); err != nil {
		return fmt.Sprintf("%d", time.Now().UnixNano()%1e12)
	}
	return hex.EncodeToString(buf)
}

func orDefault(v, fallback string) string {
	if strings.TrimSpace(v) == "" {
		return fallback
	}
	return v
}

func helpText(lang string) string {
	return helpTextFor(lang, false)
}

// helpTextFor in hướng dẫn; helper=true dùng tiền tố "/" và thêm mục /shell.
func helpTextFor(lang string, helper bool) string {
	p := "."
	if helper {
		p = "/"
	}
	nameCmd, cityCmd := "name", "city"
	if helper {
		nameCmd, cityCmd = "setname", "setcity"
	}
	shellLine := ""
	if helper {
		if lang == "en" {
			shellLine = "• <code>/shell &lt;command&gt;</code> — any Linux/Termux command, admin only (30s)\n"
		} else {
			shellLine = "• <code>/shell &lt;lệnh&gt;</code> — lệnh Linux/Termux bất kỳ, chỉ admin (30 giây)\n"
		}
	}
	whoisLine := "• <code>" + p + "whois example.com</code> — tra tên miền (RDAP)\n"
	speedLine := "• <code>" + p + "sp</code> / <code>" + p + "speedtest</code> — đo mạng, ẩn IP\n"
	if lang == "en" {
		whoisLine = "• <code>" + p + "whois example.com</code> — domain lookup (RDAP)\n"
		speedLine = "• <code>" + p + "sp</code> / <code>" + p + "speedtest</code> — speed test, IP hidden\n"
	}
	// Lệnh chỉ có trên userbot: pause/resume và quản lý random.
	extra := ""
	if !helper {
		if lang == "en" {
			extra = "• <code>.pause</code> / <code>.resume</code>\n" +
				"• <code>.updaterandom text</code>, <code>.lsrandom</code>, <code>.rmrandom uid</code>\n" +
				"• <code>.loghere</code> / <code>.unloghere</code>, <code>.logconfig</code> — log panel, AFK + link required\n" +
				"• <code>.previewbio</code>, <code>.updatecheck</code>, <code>.cancel</code>\n"
		} else {
			extra = "• <code>.pause</code> / <code>.resume</code>\n" +
				"• <code>.updaterandom nội dung</code>, <code>.lsrandom</code>, <code>.rmrandom uid</code>\n" +
				"• <code>.loghere</code> / <code>.unloghere</code>, <code>.logconfig</code> — bảng log, bắt buộc AFK + link\n" +
				"• <code>.previewbio</code>, <code>.updatecheck</code>, <code>.cancel</code>\n"
		}
	}
	if lang == "en" {
		return "🛠 <b>Commands</b>\n" +
			"• <code>" + p + "status</code> — current state\n" +
			"• <code>" + p + "update</code> — update profile now\n" +
			"• <code>" + p + nameCmd + " Bob</code> — set base name\n" +
			"• <code>" + p + cityCmd + " Hanoi</code> — set city\n" +
			"• <code>" + p + "nameformat {base_name} | HH:mm</code>\n" +
			"• <code>" + p + "bioformat {weather} ⏰ HH:mm</code>\n" +
			"• <code>" + p + "lastfm user</code> — connect Last.fm\n" +
			"• <code>" + p + "afk 30s sleeping</code> / <code>" + p + "on</code>\n" +
			shellLine + extra +
			whoisLine + speedLine +
			"• <code>" + p + "ping [host]</code> — latency, IP hidden\n" +
			"• <code>" + p + "preview</code>, <code>" + p + "weather</code>, <code>" + p + "lang en|vi</code>"
	}
	return "🛠 <b>Danh sách lệnh</b>\n" +
		"• <code>" + p + "status</code> — trạng thái hiện tại\n" +
		"• <code>" + p + "update</code> — cập nhật profile ngay\n" +
		"• <code>" + p + nameCmd + " Bob</code> — đổi tên cố định\n" +
		"• <code>" + p + cityCmd + " Hanoi</code> — đổi thành phố\n" +
		"• <code>" + p + "nameformat {base_name} | HH:mm</code>\n" +
		"• <code>" + p + "bioformat {weather} ⏰ HH:mm</code>\n" +
		"• <code>" + p + "lastfm user</code> — kết nối Last.fm\n" +
		"• <code>" + p + "afk 30s đi ngủ</code> / <code>" + p + "on</code>\n" +
		shellLine + extra +
		whoisLine + speedLine +
		"• <code>" + p + "ping [host]</code> — độ trễ, ẩn IP\n" +
		"• <code>" + p + "preview</code>, <code>" + p + "weather</code>, <code>" + p + "lang en|vi</code>"
}
