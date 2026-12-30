package testmail

import (
	"context"
	address "net/mail"

	"go.laravel.com/config"
	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/mail"
	"go.laravel.com/model"
	"go.laravel.com/web"

	"github.com/dawnim/laravel-go-server/handlers"
	"github.com/dawnim/laravel-go-server/models"
	"github.com/dawnim/laravel-go-server/services"
)

func Store(r *web.Request) *web.Response {
	f, err := r.Bind[struct {
		Email  string         `json:"email"`
		Values map[string]any `json:"values"`
	}]()
	if err != nil {
		return web.Fail(err)
	}
	recipient, err := address.ParseAddress(f.Email)
	if err != nil || len(recipient.Address) > 254 {
		return handlers.Error(422, "请输入有效邮箱")
	}
	settings, err := services.Settings(r)
	if err != nil {
		return web.Fail(err)
	}

	ctx, err := services.TestOptions(r, "mail", f.Values)
	if err != nil {
		return web.Fail(err)
	}
	name, mailer, err := services.MailSettings(ctx)
	if err != nil {
		return web.Fail(err)
	}
	log := models.AdminMailLog{
		UserID: models.CurrentUser(r).ID, Email: recipient.Address, Subject: settings.Title + " · 测试邮件",
		Sender: config.From(r).Mail.FromAddress, Mailer: name, CreatedAt: date.Now(r).Unix(), Status: 1, Message: "已提交邮件服务",
	}
	if name == "smtp" {
		smtp, err := services.OptionStrings(ctx, "smtp")
		if err != nil {
			return web.Fail(err)
		}
		log.Sender, log.Gateway = smtp["from"], smtp["host"]
	}
	sendErr := mailer.Send(ctx, mail.Message{To: []mail.Address{{Email: log.Email}}, Subject: log.Subject, Text: "这是一封系统邮件配置测试。"})
	if sendErr != nil {
		log.Status, log.Message = 2, "邮件发送失败，请检查通道配置"
	} else if log.Mailer == "log" {
		log.Message = "仅写入本地日志"
	}
	err = db.Transaction(r, func(ctx context.Context) error {
		if err := model.Create(ctx, &log); err != nil {
			return err
		}
		return services.Audit(ctx, r, "settings", "test-mail", log.ID, nil, map[string]any{"email": log.Email, "mailer": log.Mailer, "status": log.Status})
	})
	if err != nil {
		return web.Fail(err)
	}
	if sendErr != nil {
		return handlers.Error(502, log.Message)
	}
	return handlers.OK(log.Mailer)
}
