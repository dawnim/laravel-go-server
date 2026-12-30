package testmail_test

import (
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"fmt"
	"net"
	"net/http/httptest"
	"net/textproto"
	"strconv"
	"strings"
	"testing"
	"time"

	laravel "go.laravel.com"
	"go.laravel.com/crypt"
	"go.laravel.com/db"
	"go.laravel.com/db/sqlite"
	"go.laravel.com/laraveltest"
	"go.laravel.com/mail"

	admin "github.com/dawnim/laravel-go-server"
	"github.com/dawnim/laravel-go-server/services"
)

func TestSMTPSettings(t *testing.T) {
	cert := httptest.NewTLSServer(nil)
	roots := x509.NewCertPool()
	roots.AddCert(cert.Certificate())
	cert.Close()
	opts := laravel.Options{
		Packages: []laravel.Package{admin.New()}, Drivers: []db.Driver{sqlite.Driver},
		Mailers: map[string]mail.Transport{services.SMTPMailer: services.SMTPTransport{RootCAs: roots}},
	}
	app := laraveltest.New(t, opts, laraveltest.Env(map[string]string{
		"APP_ENV": "testing", "DATABASE_URL": "sqlite::memory:", "APP_KEY": crypt.GenerateKey(crypt.AES256CBC),
		"CACHE_STORE": "memory", "SESSION_DRIVER": "memory", "QUEUE_CONNECTION": "sync", "BROADCAST_CONNECTION": "discard",
		"MAIL_MAILER": "log", "MAIL_FROM_NAME": "Example", "ADMIN_USERNAME": "owner", "ADMIN_PASSWORD": "temporary-password", "BCRYPT_ROUNDS": "4",
	}), laraveltest.RefreshDatabase).Seed("admin:defaults")
	type payload = map[string]any
	auth := app.PostJSON("/admin/login", payload{"username": "owner", "password": "temporary-password"}).AssertOK().JSON[struct {
		Data struct {
			Token string `json:"token"`
		} `json:"data"`
	}]()
	client := app.WithToken(auth.Data.Token)
	const options = "/admin/settings/options"
	const path = "/admin/settings/test-mail"
	const secret = "smtp-test-password"
	recipient := payload{"email": "reader@example.org"}
	client.PutJSON(options, payload{"values": payload{"mail.driver": "log"}}).AssertOK()
	client.PostJSON(path, recipient).AssertOK().AssertJSONPath("data", "log")
	app.AssertDatabaseHas("admin_mail_logs", db.Values{"mailer": "log", "message": "仅写入本地日志"})

	client.PutJSON(options, payload{"values": payload{"smtp.host": "one.example.org", "smtp.from": "sender@example.org"}}).AssertOK()
	client.PutJSON(options, payload{"values": payload{"smtp.host": "two.example.org"}}).AssertOK()
	for _, mode := range []string{"starttls", "tls"} {
		listener, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		defer listener.Close()
		name := ""
		if mode == "tls" {
			name = "Sender"
		}
		draft := payload{
			"mail.driver": "smtp", "smtp.security": mode, "smtp.host": "127.0.0.1",
			"smtp.port": strconv.Itoa(listener.Addr().(*net.TCPAddr).Port), "smtp.from": "sender@example.org",
			"smtp.username": "sender", "smtp.password": secret, "smtp.name": name,
		}
		result := make(chan error, 1)
		go func() { result <- receiveSMTP(listener, cert.TLS, mode, secret, false) }()
		client.PostJSON(path, payload{"email": recipient["email"], "values": draft}).AssertOK().AssertJSONPath("data", "smtp").AssertDontSee(secret)
		client.GetJSON(options).AssertOK().AssertDontSee(draft["smtp.port"].(string))
		client.PutJSON(options, payload{"values": draft}).AssertOK().AssertDontSee(secret)
		if err := <-result; err != nil {
			t.Fatal(err)
		}
		app.AssertDatabaseHas("admin_mail_logs", db.Values{"sender": "sender@example.org", "gateway": "127.0.0.1"})
		if mode == "tls" {
			go func() { result <- receiveSMTP(listener, cert.TLS, mode, secret, true) }()
			client.Travel(2*time.Minute).PostJSON(path, recipient).AssertStatus(502).AssertDontSee(secret)
			if err := <-result; err != nil {
				t.Fatal(err)
			}
		}
	}
	client.PutJSON(options, payload{"values": payload{"smtp.host": "new.example.org"}}).AssertStatus(422).AssertDontSee(secret)
	client.GetJSON("/admin/mail-logs?status=2&keyword=smtp").AssertOK().AssertJSONPath("data.total", 1).AssertDontSee(secret)
	client.GetJSON("/admin/mail-logs?status=1&keyword=smtp").AssertOK().AssertJSONPath("data.total", 2).AssertDontSee(secret)
	pattern := "%" + secret + "%"
	if leaked, err := db.Table("admin_operation_logs").WhereLike("before", pattern, true).OrWhereLike("after", pattern, true).Exists(app.Context()); err != nil || leaked {
		t.Fatalf("sensitive data in audit snapshots or query failed: %v", err)
	}
}

// 只使用本机临时监听器，检验 SMTP 信封、加密升级、认证和实际 MIME 正文。
func receiveSMTP(listener net.Listener, cfg *tls.Config, mode, password string, reject bool) error {
	conn, err := listener.Accept()
	if err != nil {
		return err
	}
	defer conn.Close()
	conn.SetDeadline(time.Now().Add(5 * time.Second))
	if mode == "tls" {
		conn = tls.Server(conn, cfg)
	}
	c := textproto.NewConn(conn)
	c.PrintfLine("220 localhost")
	expect := func(command, reply string) error {
		line, err := c.ReadLine()
		if err != nil {
			return err
		}
		if !strings.HasPrefix(line, command) {
			return fmt.Errorf("unexpected SMTP command before %s", strings.Fields(command)[0])
		}
		return c.PrintfLine("%s", reply)
	}
	if mode == "starttls" {
		if err := expect("EHLO ", "250-localhost\r\n250 STARTTLS"); err != nil {
			return err
		}
		if err := expect("STARTTLS", "220 Ready"); err != nil {
			return err
		}
		c = textproto.NewConn(tls.Server(conn, cfg))
	}
	auth := base64.StdEncoding.EncodeToString([]byte("\x00sender\x00" + password))
	if err := expect("EHLO ", "250-localhost\r\n250 AUTH PLAIN"); err != nil {
		return err
	}
	if reject {
		return expect("AUTH PLAIN "+auth, "535 Rejected "+password)
	}
	for _, pair := range [][2]string{
		{"AUTH PLAIN " + auth, "235 OK"},
		{"MAIL FROM:<sender@example.org>", "250 OK"},
		{"RCPT TO:<reader@example.org>", "250 OK"},
		{"DATA", "354 Ready"},
	} {
		if err := expect(pair[0], pair[1]); err != nil {
			return err
		}
	}
	raw, err := c.ReadDotBytes()
	if err != nil {
		return err
	}
	name := "Example"
	if mode == "tls" {
		name = "Sender"
	}
	if !strings.Contains(string(raw), "From: \""+name+"\" <sender@example.org>") || !strings.Contains(string(raw), "Subject: ") || strings.Contains(string(raw), password) {
		return fmt.Errorf("invalid MIME message for %s", mode)
	}
	c.PrintfLine("250 Received")
	return expect("QUIT", "221 Bye")
}
