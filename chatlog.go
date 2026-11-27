package main

// Log AFK / lỗi / cập nhật profile / lệnh vào một chat hoặc kênh đã chọn.
// Bản Python dùng asyncio.Queue + Telethon; bản Go dùng goroutine và gotd.
// Nội dung tin nhắn không bao giờ được sao chép, chỉ metadata + link.

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gotd/td/telegram/peers"
	"github.com/gotd/td/tg"
)

var (
	logTypes   = []string{"afk", "error", "update", "profile", "command"}
	afkFields  = []string{"chat", "sender", "reason", "duration", "status"}
	logMaxText = 3500
)

// logLabels nhãn trường trong tin log; giữ nguyên như bản Python.
var logLabels = map[string]map[string]string{
	"vi": {"afk": "AFK + link 🔒", "error": "Lỗi", "update": "Cập nhật code", "profile": "Tên / bio", "command": "Lệnh (không tham số)",
		"chat": "Chat", "sender": "Người gửi", "reason": "Lý do", "duration": "Thời gian AFK", "status": "Trạng thái",
		"action": "Tác vụ", "name": "Tên", "bio": "Bio"},
	"en": {"afk": "AFK + link 🔒", "error": "Errors", "update": "Code updates", "profile": "Name / bio", "command": "Commands (no arguments)",
		"chat": "Chat", "sender": "Sender", "reason": "Reason", "duration": "AFK time", "status": "Status",
		"action": "Action", "name": "Name", "bio": "Bio"},
}

// logSelections đọc LOG_TYPES / LOG_AFK_FIELDS. AFK luôn được bật: link tin gốc
// là thứ duy nhất cho biết người ta đã nhắn gì khi vắng mặt.
func logSelections() (kinds, fields map[string]bool) {
	kinds = map[string]bool{"afk": true}
	for _, kind := range splitList(cfg.Get("LOG_TYPES")) {
		if contains(logTypes, kind) {
			kinds[kind] = true
		}
	}
	raw := splitList(cfg.Get("LOG_AFK_FIELDS"))
	if len(raw) == 0 {
		for _, field := range afkFields {
			fields = addTo(fields, field)
		}
		return kinds, fields
	}
	for _, field := range raw {
		if contains(afkFields, field) {
			fields = addTo(fields, field)
		}
	}
	return kinds, fields
}

func addTo(set map[string]bool, key string) map[string]bool {
	if set == nil {
		set = map[string]bool{}
	}
	set[key] = true
	return set
}

func splitList(raw string) []string {
	return strings.FieldsFunc(strings.ToLower(raw), func(r rune) bool {
		return r == ',' || r == ' ' || r == '\t' || r == '\n'
	})
}

func contains(list []string, value string) bool {
	for _, item := range list {
		if item == value {
			return true
		}
	}
	return false
}

// logTarget đọc LOG_CHAT_ID. Chấp nhận cả dạng Telethon (-100xxxx cho kênh)
// vì .env có thể do bản Python ghi.
func logTarget() int64 {
	raw := strings.TrimSpace(cfg.Get("LOG_CHAT_ID"))
	if raw == "" {
		return 0
	}
	value, err := strconv.ParseInt(raw, 10, 64)
	if err != nil {
		return 0
	}
	return value
}

// logPeer đổi LOG_CHAT_ID sang PeerClass. Channel lưu dạng -100<id>, chat
// nhóm dạng -<id>, người dùng dạng <id>.
func logPeer(target int64) tg.PeerClass {
	switch {
	case target <= -1000000000000:
		// Telethon ghi kênh dạng -100<channel_id>: dấu âm là phần định dạng.
		return &tg.PeerChannel{ChannelID: -target - 1000000000000}
	case target < 0:
		return &tg.PeerChat{ChatID: -target}
	case target > 0:
		return &tg.PeerUser{UserID: target}
	}
	return nil
}

// logEvent là một bản ghi chờ gửi.
type logEvent struct {
	target int64
	kind   string
	text   string
	token  string
}

// ChatLog gửi log tuần tự, bỏ log khi hàng đợi đầy để bot không phình bộ nhớ.
type ChatLog struct {
	mu       sync.Mutex
	queue    []logEvent
	running  bool
	dropped  int
	lastErr  string
	lastWarn time.Time
	manager  *peers.Manager
	api      *tg.Client
	// cards giữ nonce → đích, để nút bấm ở bảng cũ không đổi nhầm cấu hình.
	cards map[string]int64
}

func NewChatLog() *ChatLog { return &ChatLog{cards: map[string]int64{}} }

// Bind gắn client hiện tại; log chỉ gửi được khi đã có kết nối.
func (l *ChatLog) Bind(api *tg.Client, manager *peers.Manager) {
	l.mu.Lock()
	l.api, l.manager = api, manager
	l.mu.Unlock()
}

// signal dấu vân tay cấu hình log: đổi cấu hình thì log cũ bị bỏ.
func logSignature() string {
	return cfg.Get("LOG_CHAT_ID") + "|" + cfg.Get("LOG_TYPES") + "|" + cfg.Get("LOG_AFK_FIELDS")
}

// Emit ghép tin log và xếp hàng. Trả false nếu bị bỏ qua.
func (l *ChatLog) Emit(kind string, details map[string]string, link string) bool {
	kinds, fields := logSelections()
	target := logTarget()
	if target == 0 || !kinds[kind] || (kind == "afk" && link == "") {
		return false
	}
	lang := cfg.Lang()
	secrets := append(shellSecrets(), cfg.Get("API_ID"))
	text := t(lang, "log_event_"+kind)
	for _, key := range logDetailOrder {
		value, ok := details[key]
		if !ok {
			continue
		}
		if kind == "afk" && !fields[key] {
			continue
		}
		label, known := logLabels[lang][key]
		if !known {
			continue
		}
		clean, _ := clippedHTML(redact(value, secrets), 250)
		text += "\n<b>" + label + ":</b> " + clean
	}
	if link != "" {
		text += "\n🔗 <a href=\"" + esc(link) + "\">" + t(lang, "log_original") + "</a>"
		if strings.HasPrefix(link, "tg://openmessage?") {
			text += "\n<code>" + esc(link) + "</code>\n<i>" + t(lang, "log_private_note") + "</i>"
		}
	}
	if textUnits(text) > logMaxText {
		text = clipUnits(text, logMaxText)
	}

	l.mu.Lock()
	if len(l.queue) >= 100 {
		l.dropped++
		if kind != "afk" {
			l.mu.Unlock()
			return false
		}
		// AFK là log duy nhất không tái tạo được: đẩy log cũ nhất ra.
		l.queue = l.queue[1:]
	}
	l.queue = append(l.queue, logEvent{target: target, kind: kind, text: text, token: logSignature()})
	start := !l.running
	l.running = true
	l.mu.Unlock()

	if start {
		go l.drain()
	}
	return true
}

// logDetailOrder giữ thứ tự trường ổn định trong tin nhắn.
var logDetailOrder = []string{"chat", "sender", "reason", "duration", "status", "action", "name", "bio", "command", "error"}

// drain gửi hết hàng đợi rồi thoát; lần Emit sau lại khởi động.
func (l *ChatLog) drain() {
	for {
		l.mu.Lock()
		if len(l.queue) == 0 {
			l.running = false
			l.mu.Unlock()
			return
		}
		event := l.queue[0]
		l.queue = l.queue[1:]
		api, manager := l.api, l.manager
		l.mu.Unlock()

		if api == nil || manager == nil {
			l.note(fmt.Errorf("chưa kết nối"))
			continue
		}
		// Cấu hình đổi giữa chừng: log cũ không còn đúng đích/loại.
		kinds, _ := logSelections()
		if event.token != logSignature() || !kinds[event.kind] || logTarget() != event.target {
			continue
		}
		if err := l.send(api, manager, event); err != nil {
			l.note(err)
			continue
		}
		l.mu.Lock()
		l.lastErr = ""
		l.mu.Unlock()
	}
}

func (l *ChatLog) note(err error) {
	l.mu.Lock()
	l.lastErr = err.Error()
	warn := time.Since(l.lastWarn) >= 60*time.Second
	if warn {
		l.lastWarn = time.Now()
	}
	l.mu.Unlock()
	if warn {
		logf("[ℹ️] Chưa gửi được log (%v); kiểm tra quyền gửi tin ở chat log.", err)
	}
}

func (l *ChatLog) send(api *tg.Client, manager *peers.Manager, event logEvent) error {
	peerClass := logPeer(event.target)
	if peerClass == nil {
		return fmt.Errorf("LOG_CHAT_ID không hợp lệ")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	peer, err := manager.ResolvePeer(ctx, peerClass)
	if err != nil {
		return err
	}
	_, err = sendHTML(ctx, api, peer.InputPeer(), event.text, 0)
	return err
}

// DiscardPending bỏ log đang chờ: cấu hình vừa đổi nên chúng không còn đúng.
func (l *ChatLog) DiscardPending() {
	l.mu.Lock()
	l.queue = nil
	l.mu.Unlock()
}

// messageLink dựng link tới tin nhắn gốc, chỉ khi có đủ chat id và msg id.
func messageLink(peer tg.PeerClass, msgID int) string {
	switch p := peer.(type) {
	case *tg.PeerChannel:
		if msgID > 0 {
			return fmt.Sprintf("https://t.me/c/%d/%d", p.ChannelID, msgID)
		}
	case *tg.PeerChat:
		if msgID > 0 {
			return fmt.Sprintf("tg://openmessage?chat_id=%d&message_id=%d", p.ChatID, msgID)
		}
	case *tg.PeerUser:
		if msgID > 0 {
			return fmt.Sprintf("tg://openmessage?user_id=%d&message_id=%d", p.UserID, msgID)
		}
	}
	return ""
}

// logPanel text + bàn phím cấu hình log cho Helper Bot.
func (l *ChatLog) Panel(nonce string, target int64, lang string) (string, tg.ReplyMarkupClass) {
	kinds, fields := logSelections()
	status := "❌ OFF"
	if logTarget() == target {
		status = "✅ ON"
	}
	l.mu.Lock()
	lastErr, dropped := l.lastErr, l.dropped
	l.mu.Unlock()
	if lastErr == "" {
		lastErr = "—"
	}
	text := tf(lang, "log_panel", map[string]string{
		"target": fmt.Sprint(target), "status": status,
		"error": esc(lastErr), "dropped": fmt.Sprint(dropped),
	})

	var rows [][]btn
	for _, kind := range logTypes {
		mark := "❌"
		if kinds[kind] {
			mark = "✅"
		}
		rows = append(rows, []btn{{mark + " " + logLabels[lang][kind], "logcfg:" + nonce + ":cat_" + kind}})
	}
	for _, field := range afkFields {
		mark := "❌"
		if fields[field] {
			mark = "✅"
		}
		rows = append(rows, []btn{{mark + " " + logLabels[lang][field], "logcfg:" + nonce + ":field_" + field}})
	}
	label := t(lang, "log_enable")
	if status == "✅ ON" {
		label = t(lang, "log_disable")
	}
	rows = append(rows, []btn{{label, "logcfg:" + nonce + ":enabled"}})
	l.mu.Lock()
	if l.cards == nil {
		l.cards = map[string]int64{}
	}
	l.cards[nonce] = target
	// Giữ tối đa 32 bảng như bản Python; bảng cũ hơn coi như hết hạn.
	for len(l.cards) > 32 {
		for key := range l.cards {
			delete(l.cards, key)
			break
		}
	}
	l.mu.Unlock()
	return text, keyboard(rows...)
}

// logCommand xử lý .loghere / .unloghere / .logconfig / .logtypes.
func (l *ChatLog) Command(cmd, arg string, lang string, chatID int64) string {
	target := logTarget()
	switch cmd {
	case "unloghere":
		if target != chatID {
			return t(lang, "log_not_here")
		}
		if err := cfg.Set(map[string]string{"LOG_CHAT_ID": ""}); err != nil {
			return t(lang, "log_save_failed")
		}
		l.DiscardPending()
		return tf(lang, "log_configured", map[string]string{
			"target": fmt.Sprint(chatID), "status": "❌ OFF", "kinds": strings.Join(logTypes, ", "),
		})
	}
	updates := map[string]string{}
	if cmd == "loghere" {
		updates["LOG_CHAT_ID"] = fmt.Sprint(chatID)
	}
	if strings.TrimSpace(arg) != "" {
		kinds := splitList(arg)
		for _, kind := range kinds {
			if !contains(logTypes, kind) {
				return t(lang, "log_usage")
			}
		}
		if len(kinds) > 0 {
			set := map[string]bool{"afk": true}
			for _, kind := range kinds {
				set[kind] = true
			}
			updates["LOG_TYPES"] = strings.Join(sortedKeys(set), ",")
		}
	}
	if len(updates) > 0 {
		if err := cfg.Set(updates); err != nil {
			return t(lang, "log_save_failed")
		}
		l.DiscardPending()
	}
	status := "❌ OFF"
	if logTarget() != 0 {
		status = "✅ ON"
	}
	kinds, _ := logSelections()
	return tf(lang, "log_configured", map[string]string{
		"target": fmt.Sprint(chatID), "status": status, "kinds": strings.Join(sortedKeys(kinds), ", "),
	})
}

func sortedKeys(set map[string]bool) []string {
	out := make([]string, 0, len(set))
	for _, key := range append(append([]string{}, logTypes...), afkFields...) {
		if set[key] {
			out = append(out, key)
		}
	}
	return out
}

// CardTarget trả đích của bảng theo nonce (0 nếu bảng đã hết hạn).
func (l *ChatLog) CardTarget(nonce string) int64 {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.cards[nonce]
}

// DropCard hủy một bảng không còn sửa được nữa.
func (l *ChatLog) DropCard(nonce string) {
	l.mu.Lock()
	delete(l.cards, nonce)
	l.mu.Unlock()
}

// showLogControls gửi bảng nút ✅/❌ qua Helper Bot: ưu tiên inline query từ
// Userbot (để bảng hiện ngay tại nhóm/kênh dù bot chưa vào đó), dự phòng gửi
// trực tiếp bằng Helper Bot vào đích hoặc về chat riêng của ADMIN_ID.
func showLogControls(ctx context.Context, userAPI *tg.Client, userPeer tg.InputPeerClass, target int64, lang string) bool {
	api, botSelf, pm := helperRef.conn()
	if api == nil || botSelf == nil || pm == nil {
		return false
	}
	nonce := randomNonce()
	panel, kb := chatLog.Panel(nonce, target, lang)

	if userAPI != nil && userPeer != nil && botSelf.Username != "" {
		iCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
		sent := sendInlineLogPanel(iCtx, userAPI, userPeer, botSelf.Username, botSelf.ID, nonce)
		cancel()
		if sent {
			return true
		}
	}

	destinations := []int64{target}
	if helperRef.admin != 0 && helperRef.admin != target {
		destinations = append(destinations, helperRef.admin)
	}
	for _, dest := range destinations {
		peerClass := logPeer(dest)
		if peerClass == nil {
			continue
		}
		dCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
		peer, err := pm.ResolvePeer(dCtx, peerClass)
		if err == nil {
			_, err = sendHTMLMarkup(dCtx, api, peer.InputPeer(), panel, 0, kb)
		}
		cancel()
		if err == nil {
			return true
		}
	}
	chatLog.DropCard(nonce)
	return false
}

func sendInlineLogPanel(ctx context.Context, userAPI *tg.Client, peer tg.InputPeerClass, botUsername string, botID int64, nonce string) bool {
	resolved, err := userAPI.ContactsResolveUsername(ctx, &tg.ContactsResolveUsernameRequest{Username: botUsername})
	if err != nil {
		return false
	}
	var botUser tg.InputUserClass
	for _, item := range resolved.Users {
		if u, ok := item.(*tg.User); ok && u.ID == botID {
			botUser = u.AsInput()
			break
		}
	}
	if botUser == nil {
		return false
	}
	results, err := userAPI.MessagesGetInlineBotResults(ctx, &tg.MessagesGetInlineBotResultsRequest{
		Bot: botUser, Peer: peer, Query: "tgname_log " + nonce,
	})
	if err != nil || len(results.Results) == 0 {
		return false
	}
	_, err = userAPI.MessagesSendInlineBotResult(ctx, &tg.MessagesSendInlineBotResultRequest{
		Silent: true, Peer: peer, RandomID: randomID(),
		QueryID: results.QueryID, ID: results.Results[0].GetID(),
	})
	return err == nil
}

func (h *helper) handleInlineQuery(ctx context.Context, update *tg.UpdateBotInlineQuery) {
	api, _, _ := h.conn()
	if api == nil {
		return
	}
	empty := func() {
		_, _ = api.MessagesSetInlineBotResults(ctx, &tg.MessagesSetInlineBotResultsRequest{
			Private: true, QueryID: update.QueryID, CacheTime: 0,
		})
	}
	if !h.isLogOwner(update.UserID) {
		empty()
		return
	}
	fields := strings.Fields(update.Query)
	if len(fields) != 2 || fields[0] != "tgname_log" {
		empty()
		return
	}
	nonce := fields[1]
	target := chatLog.CardTarget(nonce)
	if target == 0 {
		empty()
		return
	}
	panel, kb := chatLog.Panel(nonce, target, h.lang())
	plain, entities := parseHTML(panel)
	msg := &tg.InputBotInlineMessageText{NoWebpage: true, Message: plain}
	if len(entities) > 0 {
		msg.SetEntities(entities)
	}
	if kb != nil {
		msg.SetReplyMarkup(kb)
	}
	result := &tg.InputBotInlineResult{
		ID: "log_" + nonce, Type: "article", SendMessage: msg,
	}
	result.SetTitle("🧾 Log settings")
	_, _ = api.MessagesSetInlineBotResults(ctx, &tg.MessagesSetInlineBotResultsRequest{
		Private: true, QueryID: update.QueryID,
		Results: []tg.InputBotInlineResultClass{result}, CacheTime: 0,
	})
}

func (h *helper) handleInlineCallback(ctx context.Context, update *tg.UpdateInlineBotCallbackQuery) {
	api, _, _ := h.conn()
	if api == nil {
		return
	}
	lang := h.lang()
	answer := func(message string, alert bool) {
		req := &tg.MessagesSetBotCallbackAnswerRequest{QueryID: update.QueryID, Alert: alert}
		if message != "" {
			req.Message = message
		}
		_, _ = api.MessagesSetBotCallbackAnswer(ctx, req)
	}
	data := string(update.Data)
	if !strings.HasPrefix(data, "logcfg:") {
		answer("", false)
		return
	}
	if !h.isLogOwner(update.UserID) {
		answer(t(lang, "log_denied"), true)
		return
	}
	parts := strings.SplitN(strings.TrimPrefix(data, "logcfg:"), ":", 2)
	if len(parts) != 2 {
		answer(t(lang, "log_expired"), true)
		return
	}
	nonce, action := parts[0], parts[1]
	target := chatLog.CardTarget(nonce)
	if target == 0 {
		answer(t(lang, "log_expired"), true)
		return
	}
	if problem := chatLog.logToggle(action, target, lang); problem != "" {
		answer(problem, true)
		return
	}
	panel, kb := chatLog.Panel(nonce, target, lang)
	plain, entities := parseHTML(panel)
	req := &tg.MessagesEditInlineBotMessageRequest{NoWebpage: true, ID: update.MsgID}
	req.SetMessage(plain)
	if len(entities) > 0 {
		req.SetEntities(entities)
	}
	if kb != nil {
		req.SetReplyMarkup(kb)
	}
	if _, err := api.MessagesEditInlineBotMessage(ctx, req); err != nil {
		chatLog.DropCard(nonce)
		answer(t(lang, "log_panel_refresh"), true)
		return
	}
	answer("", false)
}

// logToggle áp dụng một lần bấm trong bảng log. Trả chuỗi lỗi rỗng nếu xong.
func (l *ChatLog) logToggle(action string, target int64, lang string) string {
	kinds, fields := logSelections()
	switch {
	case action == "cat_afk":
		return t(lang, "log_afk_required")
	case strings.HasPrefix(action, "cat_") && contains(logTypes, strings.TrimPrefix(action, "cat_")):
		key := strings.TrimPrefix(action, "cat_")
		if kinds[key] {
			delete(kinds, key)
		} else {
			kinds[key] = true
		}
		if err := cfg.Set(map[string]string{"LOG_TYPES": strings.Join(sortedKeys(kinds), ",")}); err != nil {
			return t(lang, "log_save_failed")
		}
	case strings.HasPrefix(action, "field_") && contains(afkFields, strings.TrimPrefix(action, "field_")):
		key := strings.TrimPrefix(action, "field_")
		if fields[key] {
			delete(fields, key)
		} else {
			fields[key] = true
		}
		value := strings.Join(sortedKeys(fields), ",")
		if value == "" {
			// "-" giữ nghĩa "không trường nào"; rỗng lại bị hiểu là mặc định.
			value = "-"
		}
		if err := cfg.Set(map[string]string{"LOG_AFK_FIELDS": value}); err != nil {
			return t(lang, "log_save_failed")
		}
	case action == "enabled":
		value := ""
		if logTarget() != target {
			value = fmt.Sprint(target)
		}
		if err := cfg.Set(map[string]string{"LOG_CHAT_ID": value}); err != nil {
			return t(lang, "log_save_failed")
		}
	default:
		return t(lang, "log_expired")
	}
	l.DiscardPending()
	return ""
}
