package main

// Gửi/sửa tin nhắn có HTML. Telegram chỉ hiểu định dạng qua message entities,
// nên chuỗi phải được parse thành entity rồi gửi kèm; gửi text thô thì người
// dùng thấy nguyên văn "<b>" và "<code>".

import (
	"context"
	"strings"

	"github.com/gotd/td/telegram/message/entity"
	"github.com/gotd/td/telegram/message/html"
	"github.com/gotd/td/tg"
)

// parseHTML chuyển chuỗi HTML sang text thuần + entity.
func parseHTML(text string) (string, []tg.MessageEntityClass) {
	var b entity.Builder
	if err := html.HTML(strings.NewReader(text), &b, html.Options{}); err != nil {
		// HTML hỏng: gửi nguyên văn còn hơn không gửi gì.
		return text, nil
	}
	return b.Complete()
}

func sendHTML(ctx context.Context, api *tg.Client, peer tg.InputPeerClass, text string, replyTo int) (int, error) {
	return sendHTMLMarkup(ctx, api, peer, text, replyTo, nil)
}

func sendHTMLMarkup(ctx context.Context, api *tg.Client, peer tg.InputPeerClass, text string, replyTo int, kb tg.ReplyMarkupClass) (int, error) {
	plain, entities := parseHTML(text)
	req := &tg.MessagesSendMessageRequest{
		Peer: peer, Message: plain, RandomID: randomID(), Silent: true, NoWebpage: true,
	}
	if len(entities) > 0 {
		req.Entities = entities
	}
	if replyTo > 0 {
		req.ReplyTo = &tg.InputReplyToMessage{ReplyToMsgID: replyTo}
	}
	if kb != nil {
		req.SetReplyMarkup(kb)
	}
	res, err := api.MessagesSendMessage(ctx, req)
	if err != nil {
		return 0, err
	}
	return sentMessageID(res), nil
}

func editHTML(ctx context.Context, api *tg.Client, peer tg.InputPeerClass, msgID int, text string) error {
	return editHTMLMarkup(ctx, api, peer, msgID, text, nil)
}

// editHTMLMarkup như editHTML nhưng gắn thêm bàn phím inline (bảng cấu hình log).
func editHTMLMarkup(ctx context.Context, api *tg.Client, peer tg.InputPeerClass, msgID int, text string, kb tg.ReplyMarkupClass) error {
	plain, entities := parseHTML(text)
	req := &tg.MessagesEditMessageRequest{Peer: peer, ID: msgID, Message: plain, NoWebpage: true}
	if len(entities) > 0 {
		req.Entities = entities
	}
	if kb != nil {
		req.SetReplyMarkup(kb)
	}
	_, err := api.MessagesEditMessage(ctx, req)
	return err
}
