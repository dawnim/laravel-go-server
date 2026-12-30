package services

import (
	"cmp"
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"net"
	address "net/mail"
	"net/smtp"
	"strings"
	"time"

	"go.laravel.com/config"
	"go.laravel.com/mail"
)

const SMTPMailer = "admin-smtp"

// MailSettings 返回后台实际使用的通道和 Laravel 邮件发送器。
func MailSettings(ctx context.Context) (string, *mail.Mailer, error) {
	driver, err := OptionValue[string](ctx, "mail.driver")
	if err != nil {
		return "", nil, err
	}
	switch driver {
	case "default", "log":
		if driver == "default" {
			driver = config.From(ctx).Mail.Mailer
		}
	case "smtp":
		return driver, mail.Use(SMTPMailer), nil
	default:
		return "", nil, errors.New("无效的邮件通道")
	}
	return driver, mail.Use(driver), nil
}

// SMTPTransport 由 Laravel 渲染并校验邮件，发送时读取当前后台配置。
type SMTPTransport struct {
	// 内网邮件服务可指定受信任的 CA，默认使用系统根证书。
	RootCAs *x509.CertPool
}

func (t SMTPTransport) Send(ctx context.Context, email *mail.Email) error {
	values, err := OptionStrings(ctx, "smtp")
	if err != nil {
		return err
	}
	host := strings.TrimSpace(values["host"])
	message := *email
	message.From = mail.Addr(values["from"], cmp.Or(strings.TrimSpace(values["name"]), email.From.Name))
	from, err := address.ParseAddress(message.From.Email)
	if err != nil || from.Address != message.From.Email || strings.ContainsAny(message.From.Name, "\r\n") {
		return errors.New("SMTP 发件人无效")
	}
	raw, err := message.MIME(ctx)
	if err != nil {
		return err
	}

	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	conn, err := (&net.Dialer{}).DialContext(ctx, "tcp", net.JoinHostPort(host, values["port"]))
	if err != nil {
		return err
	}
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()
	return deliverSMTP(conn, &tls.Config{ServerName: host, RootCAs: t.RootCAs}, values, &message, raw)
}

func deliverSMTP(conn net.Conn, cfg *tls.Config, values map[string]string, email *mail.Email, raw []byte) error {
	if values["security"] == "tls" {
		conn = tls.Client(conn, cfg)
	}
	client, err := smtp.NewClient(conn, cfg.ServerName)
	if err != nil {
		return err
	}
	if values["security"] != "tls" {
		if err := client.StartTLS(cfg); err != nil {
			return err
		}
	}
	if user := values["username"]; user != "" {
		if err := client.Auth(smtp.PlainAuth("", user, values["password"], cfg.ServerName)); err != nil {
			// 不向日志或调用方透传认证服务端可能回显的凭据。
			return errors.New("SMTP 认证失败")
		}
	}
	if err := client.Mail(email.From.Email); err != nil {
		return err
	}
	for _, group := range [][]mail.Address{email.To, email.CC, email.BCC} {
		for _, recipient := range group {
			if err := client.Rcpt(recipient.Email); err != nil {
				return err
			}
		}
	}
	data, err := client.Data()
	if err != nil {
		return err
	}
	if _, err := data.Write(raw); err != nil {
		return err
	}
	if err := data.Close(); err != nil {
		return err
	}
	// DATA 被接受即表示投递成功，退出连接时的错误不应导致重复发送。
	_ = client.Quit()
	return nil
}
