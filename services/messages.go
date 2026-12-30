package services

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"time"
	"unicode/utf8"

	laravel "go.laravel.com"
	"go.laravel.com/cache"
	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/event"
	"go.laravel.com/model"
	"go.laravel.com/notification"
	"go.laravel.com/web"

	"github.com/dawnim/laravel-go-server/events"
	"github.com/dawnim/laravel-go-server/models"
	"github.com/dawnim/laravel-go-server/notifications"
)

func RegisterNotifications(r *laravel.Registrar) {
	r.NotificationChannels(notification.NewChannel("admin-inbox", func(u *models.AdminUser) int64 { return u.ID }, deliverNotice))
}

func Notify(ctx context.Context, userID int64, title, body, path string) error {
	if userID <= 0 {
		return web.Errorf(422, "通知接收人无效")
	}
	return notification.Send(ctx, notifications.Inbox{Title: title, Body: body, Path: path}, &models.AdminUser{ID: userID})
}

func deliverNotice(ctx context.Context, userID int64, n notifications.Inbox) error {
	return db.Transaction(ctx, func(ctx context.Context) error {
		row := models.AdminNotification{UserID: userID, Title: n.Title, Body: n.Body, Path: n.Path, CreatedAt: date.Now(ctx).Unix()}
		if err := model.Create(ctx, &row); err != nil {
			return err
		}
		return dispatchInbox(ctx, "notification.created", row.ID, 0, userID)
	})
}

// Laravel defers delivery until the surrounding transaction commits.
func dispatchInbox(ctx context.Context, name string, id, readAt int64, users ...int64) error {
	err := event.Dispatch(ctx, events.InboxChanged{Name: name, Users: users, ID: id, ReadAt: readAt})
	if err != nil {
		slog.ErrorContext(ctx, "inbox broadcast unavailable", "event", name, "id", id, "error", err)
	}
	return nil
}

type SendMessageInput struct {
	ReceiverID   int64  `json:"receiver_id"`
	RequestID    string `json:"request_id"`
	Body         string `json:"body"`
	AttachmentID int64  `json:"attachment_id"`
}

func SendMessage(ctx context.Context, senderID int64, in SendMessageInput) (models.AdminMessage, error) {
	var row models.AdminMessage
	in.Body = strings.TrimSpace(in.Body)
	in.RequestID = strings.TrimSpace(in.RequestID)
	if in.ReceiverID <= 0 || in.ReceiverID == senderID {
		return row, web.Errorf(422, "接收人无效")
	}
	if in.RequestID == "" || len(in.RequestID) > 80 {
		return row, web.Errorf(422, "请提供有效的消息标识")
	}
	if (in.Body == "" && in.AttachmentID == 0) || utf8.RuneCountInString(in.Body) > 4000 || in.AttachmentID < 0 {
		return row, web.Errorf(422, "请输入消息内容或选择附件，正文最多 4000 字")
	}
	key := fmt.Sprintf("%s%d:%s", LockMessage, senderID, in.RequestID)
	send := func(ctx context.Context) error {
		return db.Transaction(ctx, func(ctx context.Context) error {
			previous, err := model.Query[models.AdminMessage]().WhereEq("sender_id", senderID).WhereEq("request_id", in.RequestID).First(ctx)
			if err == nil {
				if previous.ReceiverID != in.ReceiverID || previous.Body != in.Body || (previous.AttachmentID == 0) != (in.AttachmentID == 0) {
					return web.Errorf(409, "消息标识已用于其他内容")
				}
				row = previous
				return nil
			}
			if !db.IsNotFound(err) {
				return err
			}
			if _, err := model.Query[models.AdminUser]().WhereEq("status", 1).Find(ctx, in.ReceiverID); err != nil {
				return err
			}
			row = models.AdminMessage{SenderID: senderID, ReceiverID: in.ReceiverID, RequestID: in.RequestID, Body: in.Body, CreatedAt: date.Now(ctx).Unix()}
			if in.AttachmentID != 0 {
				src, err := uploadSource(ctx, senderID, in.AttachmentID)
				if err != nil {
					return err
				}
				if src.Scope == "personal" {
					if err := publishMessageUpload(ctx, src); err != nil {
						return err
					}
				}
				// A sent message keeps its own reference even if the upload is removed.
				src.ID, src.Scope, src.CategoryID, src.UserID = 0, "message", 0, senderID
				if err := model.Create(ctx, &src); err != nil {
					return err
				}
				row.AttachmentID = src.ID
			}
			if err := model.Create(ctx, &row); err != nil {
				return err
			}
			if row.AttachmentID > 0 {
				if err := BindAttachments(ctx, "admin_messages", row.ID, []int64{row.AttachmentID}); err != nil {
					return err
				}
			}
			return dispatchInbox(ctx, "message.created", row.ID, 0, senderID, row.ReceiverID)
		})
	}
	err := cache.Lock(key, 30*time.Second).BlockRun(ctx, 5*time.Second, func(ctx context.Context) error {
		if in.AttachmentID == 0 {
			return send(ctx)
		}
		// Only publishing a draft can create a library row. Hold the upload
		// checksum lock until commit, including concurrent ordinary uploads.
		checksum, err := Owner{Type: "admin", ID: senderID}.fileSHA256(ctx, "personal", in.AttachmentID)
		if db.IsNotFound(err) {
			return send(ctx)
		}
		if err != nil {
			return err
		}
		return withFile(ctx, checksum, send)
	})
	if err != nil {
		return row, err
	}
	list := []models.AdminMessage{row}
	err = LoadMessageFiles(ctx, list)
	return list[0], err
}

func publishMessageUpload(ctx context.Context, draft models.AdminAttachment) error {
	owner := Owner{Type: "admin", ID: draft.UserID}
	found, err := owner.attachments("library").WhereEq("file_id", draft.FileID).Exists(ctx)
	if err != nil || found {
		return err
	}
	file, err := model.Find[models.AdminFile](ctx, draft.FileID)
	if err != nil {
		return err
	}
	categoryID, err := owner.uploadCategory(ctx, FileInfo{Name: draft.Name}, file.Mime)
	if err != nil {
		return err
	}
	draft.ID, draft.Scope, draft.CategoryID = 0, "library", categoryID
	return model.Create(ctx, &draft)
}

func LoadMessageFiles(ctx context.Context, rows []models.AdminMessage) error {
	var ids []int64
	for _, row := range rows {
		if row.AttachmentID > 0 {
			ids = append(ids, row.AttachmentID)
		}
	}
	if len(ids) == 0 {
		return nil
	}
	files, err := model.Query[models.AdminAttachment]().WhereEq("scope", "message").WhereIn("id", ids).Get(ctx)
	if err != nil {
		return err
	}
	if err = LoadFiles(ctx, files); err != nil {
		return err
	}
	byID := make(map[int64]*models.AdminAttachment, len(files))
	for i := range files {
		byID[files[i].ID] = &files[i]
	}
	for i := range rows {
		rows[i].Attachment = byID[rows[i].AttachmentID]
	}
	return nil
}

func ReadMessages(ctx context.Context, userID, peerID, throughID int64) error {
	if throughID <= 0 {
		return web.Errorf(422, "缺少已读消息标识")
	}
	return db.Transaction(ctx, func(ctx context.Context) error {
		now := date.Now(ctx).Unix()
		n, err := model.Query[models.AdminMessage]().WhereEq("receiver_id", userID).WhereEq("sender_id", peerID).Where("id", "<=", throughID).WhereEq("read_at", 0).Update(ctx, db.Values{"read_at": now})
		if err != nil || n == 0 {
			return err
		}
		return dispatchInbox(ctx, "message.read", throughID, now, userID, peerID)
	})
}

func ReadNotifications(ctx context.Context, userID, id int64) error {
	return db.Transaction(ctx, func(ctx context.Context) error {
		q := model.Query[models.AdminNotification]().WhereEq("user_id", userID)
		if id > 0 {
			if _, err := q.Find(ctx, id); err != nil {
				return err
			}
			q = q.WhereEq("id", id)
		}
		now := date.Now(ctx).Unix()
		n, err := q.WhereEq("read_at", 0).Update(ctx, db.Values{"read_at": now})
		if err != nil || n == 0 {
			return err
		}
		return dispatchInbox(ctx, "notification.read", id, now, userID)
	})
}
