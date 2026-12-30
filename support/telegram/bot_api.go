package telegram

import (
	"bytes"
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

func validate(m Message) error {
	if m.TTL < 0 || m.TTL >= 48*60*60 {
		return errors.New("Telegram 消息保留时长须小于 48 小时")
	}
	if m.Photo != "" && m.Video != "" || m.Document != "" && (m.Photo != "" || m.Video != "") {
		return errors.New("一条 Telegram 消息只能包含一个媒体文件")
	}
	if m.Photo == "" && m.Video == "" && m.Document == "" && strings.TrimSpace(m.Text) == "" {
		return errors.New("Telegram 消息不能为空")
	}
	if len(m.Keyboard) > 0 && m.HasReplyKeyboard() || len(m.ReplyKeyboard) > 0 && m.RemoveKeyboard {
		return errors.New("内联键盘、回复键盘和移除键盘只能选择一种")
	}
	for _, row := range m.ReplyKeyboard {
		for _, b := range row {
			if b.Text == "" || b.RequestUsers != nil && b.RequestChat != nil {
				return errors.New("请填写按钮文字，每个按钮只能请求一种分享")
			}
			if u := b.RequestUsers; u != nil && (u.MaxQuantity < 0 || u.MaxQuantity > 10) {
				return errors.New("每次最多选择 10 位 Telegram 用户")
			}
		}
	}
	for _, row := range m.Keyboard {
		for _, b := range row {
			if b.Text == "" || (b.URL == "") == (b.CallbackData == "") || len(b.CallbackData) > 64 {
				return errors.New("请填写按钮文字，并选择链接或 1 至 64 字节的回调数据")
			}
		}
	}
	return nil
}

func call(ctx context.Context, client *http.Client, token, chatID string, messageID int64, action string, msg Message) (int64, time.Duration, error) {
	body := map[string]any{"chat_id": chatID}
	var method string
	media := msg.Photo != "" || msg.Video != "" || msg.Document != ""
	switch action {
	case "send":
		switch {
		case msg.Photo != "":
			method, body["photo"] = "sendPhoto", msg.Photo
		case msg.Video != "":
			method, body["video"] = "sendVideo", msg.Video
		case msg.Document != "":
			method, body["document"] = "sendDocument", msg.Document
		default:
			method = "sendMessage"
		}
		if msg.ThreadID != 0 {
			body["message_thread_id"] = msg.ThreadID
		}
		if msg.ReplyTo != 0 {
			body["reply_parameters"] = map[string]int64{"message_id": msg.ReplyTo}
		}
	case "edit":
		method, body["message_id"] = "editMessageText", messageID
		if media {
			method = "editMessageCaption"
		}
	case "delete":
		method, body["message_id"] = "deleteMessage", messageID
	default:
		return 0, 0, errors.New("Telegram 操作无效")
	}
	if action != "delete" {
		if media {
			body["caption"] = msg.Text
		} else {
			body["text"] = msg.Text
		}
		if msg.ParseMode != "" {
			body["parse_mode"] = msg.ParseMode
		}
		switch {
		case action == "edit" || len(msg.Keyboard) > 0:
			body["reply_markup"] = map[string]any{"inline_keyboard": msg.Keyboard}
		case len(msg.ReplyKeyboard) > 0:
			body["reply_markup"] = map[string]any{"keyboard": msg.ReplyKeyboard, "resize_keyboard": true, "one_time_keyboard": true}
		case msg.RemoveKeyboard:
			body["reply_markup"] = map[string]bool{"remove_keyboard": true}
		}
	}

	var sent struct {
		ID int64 `json:"message_id"`
	}
	var result any
	if action == "send" {
		result = &sent
	}
	wait, err := request(ctx, client, token, method, body, result)
	if err != nil {
		return 0, wait, err
	}
	if action == "send" {
		if sent.ID == 0 {
			return 0, 0, errors.New("Telegram 未返回消息编号")
		}
		messageID = sent.ID
	}
	return messageID, 0, nil
}

var errUnavailable = errors.New("Telegram 暂时无法连接")

func request(ctx context.Context, client *http.Client, token, method string, body, result any) (time.Duration, error) {
	data, err := json.Marshal(body)
	if err != nil {
		return 0, errors.New("Telegram 消息格式无效")
	}
	// The bot token is part of the URL. Do not log or propagate transport errors.
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://api.telegram.org/bot"+token+"/"+method, bytes.NewReader(data))
	if err != nil {
		return 0, errors.New("Telegram 请求地址无效")
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return 0, errUnavailable
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 500 {
		return 0, errUnavailable
	}
	var reply struct {
		OK          bool           `json:"ok"`
		ErrorCode   int            `json:"error_code"`
		Description string         `json:"description"`
		Result      jsontext.Value `json:"result"`
		Parameters  struct {
			RetryAfter int `json:"retry_after"`
		} `json:"parameters"`
	}
	limit := int64(1 << 20)
	if method == "getUpdates" {
		limit = 8 << 20
	}
	err = json.UnmarshalRead(io.LimitReader(resp.Body, limit), &reply)
	if resp.StatusCode == 429 || reply.ErrorCode == 429 {
		return time.Duration(max(1, reply.Parameters.RetryAfter)) * time.Second, errors.New("Telegram 请求过于频繁")
	}
	if err != nil || resp.StatusCode != 200 || !reply.OK {
		if reply.ErrorCode == 400 && (strings.HasPrefix(method, "editMessage") && strings.Contains(reply.Description, "message is not modified") ||
			method == "deleteMessage" && strings.Contains(reply.Description, "message to delete not found")) {
			return 0, nil
		}
		if strings.HasSuffix(reply.Description, "FROZEN_METHOD_INVALID") {
			return 0, errors.New("Telegram 限制了此操作 (FROZEN_METHOD_INVALID)")
		}
		switch resp.StatusCode {
		case http.StatusUnauthorized, http.StatusNotFound:
			return 0, errors.New("机器人 Token 无效，请检查后重试")
		case http.StatusConflict:
			return 0, errors.New("机器人已由其他服务接收消息，请手动填写群 ID")
		}
		return 0, fmt.Errorf("Telegram %s 请求失败 (HTTP %d)", method, resp.StatusCode)
	}
	if result != nil && json.Unmarshal(reply.Result, result) != nil {
		return 0, errors.New("Telegram 返回数据格式无效")
	}
	return 0, nil
}
