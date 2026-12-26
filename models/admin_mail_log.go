package models

type AdminMailLog struct {
	Sender    string `json:"sender"`
	Gateway   string `json:"gateway"`
	ID        int64  `json:"id"`
	UserID    int64  `json:"user_id"`
	Email     string `json:"email"`
	Subject   string `json:"subject"`
	Mailer    string `json:"mailer"`
	Status    int    `json:"status"`
	Message   string `json:"message"`
	CreatedAt int64  `json:"created_at"`
}
