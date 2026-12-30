package telegram

type botUser struct {
	ID        int64  `json:"id"`
	Username  string `json:"username"`
	FirstName string `json:"first_name"`
	IsBot     bool   `json:"is_bot"`
}

type chatInfo struct {
	ID    int64  `json:"id"`
	Type  string `json:"type"`
	Title string `json:"title"`
}

type messageUpdate struct {
	ID          int64    `json:"message_id"`
	ThreadID    int64    `json:"message_thread_id"`
	Chat        chatInfo `json:"chat"`
	From        botUser  `json:"from"`
	Text        string   `json:"text"`
	MigrateTo   int64    `json:"migrate_to_chat_id"`
	MigrateFrom int64    `json:"migrate_from_chat_id"`
	Left        botUser  `json:"left_chat_member"`
	UsersShared *struct {
		RequestID int `json:"request_id"`
		Users     []struct {
			ID int64 `json:"user_id"`
		} `json:"users"`
	} `json:"users_shared"`
	ChatShared *struct {
		RequestID int   `json:"request_id"`
		ID        int64 `json:"chat_id"`
	} `json:"chat_shared"`
}

type update struct {
	ID       int64          `json:"update_id"`
	Message  *messageUpdate `json:"message"`
	Edited   *messageUpdate `json:"edited_message"`
	Callback *struct {
		ID      string         `json:"id"`
		Data    string         `json:"data"`
		From    botUser        `json:"from"`
		Message *messageUpdate `json:"message"`
	} `json:"callback_query"`
	Member *struct {
		Chat chatInfo `json:"chat"`
		New  struct {
			Status   string `json:"status"`
			CanSend  bool   `json:"can_send_messages"`
			IsMember bool   `json:"is_member"`
		} `json:"new_chat_member"`
	} `json:"my_chat_member"`
}
