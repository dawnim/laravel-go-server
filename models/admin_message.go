package models

type AdminMessage struct {
	Attachment   *AdminAttachment `db:"-" json:"attachment,omitempty"`
	ID           int64            `json:"id"`
	SenderID     int64            `json:"sender_id"`
	ReceiverID   int64            `json:"receiver_id"`
	RequestID    string           `json:"request_id"`
	Body         string           `json:"body"`
	AttachmentID int64            `json:"attachment_id"`
	ReadAt       int64            `json:"read_at"`
	CreatedAt    int64            `json:"created_at"`
}
