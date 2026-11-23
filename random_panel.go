package main

// /updaterandom, /lsrandom, /rmrandom và panel Random trong Helper Bot.
// Dùng chung RandomNames (name.txt) với userbot, nên thêm/xoá ở đâu cũng như nhau.

import (
	"fmt"
	"strings"

	"github.com/gotd/td/tg"
)

const randomPageSize = 6

// formatRandomPages chia danh sách thành nhiều tin, không vượt giới hạn
// Telegram (3500 UTF-16 unit như bản Python).
func formatRandomPages(title string, entries []RandomEntry) []string {
	var pages []string
	page := title
	for _, entry := range entries {
		display := clipUnits(entry.Text, 160)
		if textUnits(entry.Text) > 160 {
			display += "…"
		}
		line := "\n• <code>" + esc(entry.UID) + "</code> — <code>" + esc(display) + "</code>"
		if textUnits(page+line) > 3500 {
			pages = append(pages, page)
			page = title
		}
		page += line
	}
	return append(pages, page)
}

// randomCommand trả các trang tin nhắn cho một lệnh random.
func randomCommand(names *RandomNames, field, arg, lang string) []string {
	switch field {
	case "updaterandom":
		if strings.TrimSpace(arg) == "" {
			return []string{t(lang, "random_add_usage")}
		}
		added, err := names.Add(arg)
		if err != nil {
			return []string{tf(lang, "random_file_error", map[string]string{"details": esc(clipUnits(err.Error(), 500))})}
		}
		if len(added) == 0 {
			return []string{t(lang, "random_duplicate")}
		}
		return formatRandomPages(tf(lang, "random_added", map[string]string{"count": fmt.Sprint(len(added))}), added)
	case "lsrandom":
		entries := names.Entries()
		if len(entries) == 0 {
			return []string{t(lang, "random_empty")}
		}
		return formatRandomPages(tf(lang, "random_list", map[string]string{"count": fmt.Sprint(len(entries))}), entries)
	case "rmrandom":
		id := strings.TrimSpace(strings.Trim(strings.TrimSpace(arg), "{}"))
		if id == "" {
			return []string{t(lang, "random_remove_usage")}
		}
		removed, err := names.Remove(id)
		if err != nil {
			return []string{tf(lang, "random_file_error", map[string]string{"details": esc(clipUnits(err.Error(), 500))})}
		}
		if removed == nil {
			return []string{tf(lang, "random_not_found", map[string]string{"uid": esc(clipUnits(id, 80))})}
		}
		return formatRandomPages(t(lang, "random_removed"), []RandomEntry{*removed})
	}
	return nil
}

// randomPanel là màn hình quản lý Random trong Helper Bot: 6 mục mỗi trang,
// mỗi mục có nút xoá, kèm nút thêm và phân trang.
func (h *helper) randomPanel(page int, lang string) (string, tg.ReplyMarkupClass) {
	entries := h.engine.names.Entries()
	pages := (len(entries) + randomPageSize - 1) / randomPageSize
	if pages < 1 {
		pages = 1
	}
	if page < 0 {
		page = 0
	}
	if page >= pages {
		page = pages - 1
	}
	start := page * randomPageSize
	end := start + randomPageSize
	if end > len(entries) {
		end = len(entries)
	}
	visible := entries[start:end]

	countLabel := "mục"
	if lang == "en" {
		countLabel = "entries"
	}
	var b strings.Builder
	fmt.Fprintf(&b, "🎲 <b>Random — %d %s</b> (%d/%d)\n", len(entries), countLabel, page+1, pages)

	rowsIn := make([][]btn, 0, len(visible)+4)
	for _, entry := range visible {
		display := entry.Text
		label := display
		if textUnits(label) > 24 {
			label = clipUnits(label, 24) + "…"
		}
		b.WriteString("\n<code>" + esc(entry.UID) + "</code> — " + esc(clipUnits(display, 80)))
		if textUnits(display) > 80 {
			b.WriteString("…")
		}
		rowsIn = append(rowsIn, []btn{{"🗑 " + label, "random_remove:" + entry.UID}})
	}
	if len(entries) == 0 {
		b.WriteString("\n" + t(lang, "random_empty"))
	}

	addLabel := "➕ Thêm random"
	if lang == "en" {
		addLabel = "➕ Add random"
	}
	rowsIn = append(rowsIn, []btn{{addLabel, "setup_random_add"}})

	var nav []btn
	if page > 0 {
		nav = append(nav, btn{"⬅️", fmt.Sprintf("menu_random:%d", page-1)})
	}
	if page+1 < pages {
		nav = append(nav, btn{"➡️", fmt.Sprintf("menu_random:%d", page+1)})
	}
	if len(nav) > 0 {
		rowsIn = append(rowsIn, nav)
	}
	rowsIn = append(rowsIn, []btn{{t(lang, "btn_back"), "menu_settings"}})
	return b.String(), keyboard(rowsIn...)
}
