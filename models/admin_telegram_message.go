package models

import "go.laravel.com/db"

type TelegramButton struct {
	Text         string `json:"text"`
	URL          string `json:"url,omitempty"`
	CallbackData string `json:"callback_data,omitempty"`
}

type TelegramRequestUsers struct {
	RequestID   int `json:"request_id"`
	MaxQuantity int `json:"max_quantity,omitzero"`
}

type TelegramRequestChat struct {
	RequestID     int  `json:"request_id"`
	ChatIsChannel bool `json:"chat_is_channel"`
}

type TelegramReplyButton struct {
	Text         string                `json:"text"`
	RequestUsers *TelegramRequestUsers `json:"request_users,omitempty"`
	RequestChat  *TelegramRequestChat  `json:"request_chat,omitempty"`
}

type TelegramContent struct {
	Text           string                  `json:"text,omitempty"`
	Photo          string                  `json:"photo,omitempty"`
	Video          string                  `json:"video,omitempty"`
	Document       string                  `json:"document,omitempty"`
	ParseMode      string                  `json:"parse_mode,omitempty"`
	ThreadID       int64                   `json:"thread_id,omitempty"`
	TTL            int                     `json:"ttl,omitzero"` // 送达后保留的秒数，0 不自动删除。
	ReplyTo        int64                   `json:"reply_to,omitempty"`
	Keyboard       [][]TelegramButton      `json:"keyboard,omitempty"`
	ReplyKeyboard  [][]TelegramReplyButton `json:"reply_keyboard,omitempty"`
	RemoveKeyboard bool                    `json:"remove_keyboard,omitzero"`
}

func (m TelegramContent) HasReplyKeyboard() bool {
	return len(m.ReplyKeyboard) > 0 || m.RemoveKeyboard
}

type AdminTelegramMessage struct {
	ID        int64                    `json:"id"`
	BotID     string                   `json:"bot_id"`
	ChatID    string                   `json:"chat_id"`
	MessageID int64                    `json:"message_id"`
	Payload   db.JSON[TelegramContent] `json:"-"`
	Status    string                   `json:"status"`
	Version   int64                    `json:"version"`
	Timestamps
}
