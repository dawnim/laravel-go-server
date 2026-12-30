package services

import (
	"context"
	"log/slog"
	"net/mail"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"go.laravel.com/config"
	"go.laravel.com/db"
	"go.laravel.com/storage"
	"go.laravel.com/web"

	"github.com/dawnim/laravel-go-server/support/telegram"
)

var cloudDrivers = []string{"s3", "oss", "cos", "qiniu", "upyun"}

func builtinOptions(bot OptionGroup) []OptionGroup {
	groups := []OptionGroup{
		{Kind: "storage", Name: "文件存储", Options: []Option{{"storage.driver", "默认磁盘", "text", "default"}}},
		{Kind: "mail", Name: "邮件设置", Options: []Option{{"mail.driver", "发送方式", "text", "default"}}},
		{Kind: "smtp", Name: "SMTP", Options: []Option{
			{"smtp.host", "SMTP 服务器", "text", nil},
			{"smtp.port", "端口", "text", "587"},
			{"smtp.security", "加密方式", "text", "starttls"},
			{"smtp.username", "用户名", "text", nil},
			{"smtp.password", "密码", "secret", nil},
			{"smtp.from", "发件邮箱", "text", nil},
			{"smtp.name", "发件名称", "text", nil},
		}},
		bot,
	}
	for _, d := range cloudDrivers {
		groups = append(groups, OptionGroup{Name: d, Kind: d, Options: []Option{
			{d + ".bucket", "存储桶", "text", nil},
			{d + ".region", "区域", "text", nil},
			{d + ".endpoint", "服务地址", "text", nil},
			{d + ".access_key", "Access Key ID", "secret", nil},
			{d + ".secret_key", "Secret Access Key", "secret", nil},
			{d + ".path_style", "路径式访问", "boolean", nil},
		}})
	}
	return groups
}

func validateOptions(ctx context.Context, data optionValues, changed map[string]bool, before map[string]any, testing bool) error {
	if changed["telegram"] {
		group := data["telegram"]
		token, _ := group["token"].(string)
		if group["enabled"] == true && !telegram.Supported(config.From(ctx)) {
			return web.Errorf(422, "Telegram 需要使用 Redis 或数据库队列和共享缓存")
		}
		if (group["enabled"] == true || token != "") && !telegram.ValidToken(token) {
			return web.Errorf(422, "请填写有效的机器人 Token")
		}
	}
	if changed["storage"] {
		driver, _ := data["storage"]["driver"].(string)
		if driver != "default" && driver != "local" && !slices.Contains(cloudDrivers, driver) {
			return web.Errorf(422, "请选择存储方式")
		}
	}
	for _, d := range cloudDrivers {
		if !changed[d] && !(changed["storage"] && data["storage"]["driver"] == d) {
			continue
		}
		group := data[d]
		bucket, _ := group["bucket"].(string)
		endpoint, _ := group["endpoint"].(string)
		u, err := url.Parse(endpoint)
		if bucket == "" || strings.ContainsAny(bucket, " /?#@") || group["access_key"] == nil || group["secret_key"] == nil || group["access_key"] == "" || group["secret_key"] == "" {
			return web.Errorf(422, "请填写存储桶和访问密钥")
		}
		if (d != "s3" || endpoint != "") && (err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "") {
			return web.Errorf(422, "请填写有效的 HTTPS 服务地址")
		}
		// 存储桶仍有引用时不能更换目标，否则旧地址将失效。
		if before[d+".bucket"] != nil || before[d+".endpoint"] != nil || before[d+".region"] != nil || before[d+".path_style"] != nil {
			if before[d+".access_key"] == nil || before[d+".secret_key"] == nil {
				return web.Errorf(422, "更换存储目标后请重新输入访问密钥")
			}
			if testing {
				continue
			}
			for _, table := range []string{"admin_files", "admin_transfers"} {
				used, err := db.Table(table).WhereEq("disk", "admin-"+d).Exists(ctx)
				if err != nil {
					return err
				}
				if used {
					return web.Errorf(422, "该磁盘仍有文件，请先迁移文件再更换存储目标")
				}
			}
		}
	}
	if changed["mail"] && !slices.Contains([]string{"default", "log", "smtp"}, data["mail"]["driver"].(string)) {
		return web.Errorf(422, "请选择发送方式")
	}
	if changed["smtp"] || changed["mail"] && data["mail"]["driver"] == "smtp" {
		smtp := data["smtp"]
		host, _ := smtp["host"].(string)
		if host == "" || strings.ContainsAny(host, " /:@?#\\\r\n") {
			return web.Errorf(422, "请填写 SMTP 服务器域名")
		}
		port := 587
		if raw, ok := smtp["port"].(string); ok {
			port, _ = strconv.Atoi(raw)
		}
		if port <= 0 || port > 65535 {
			return web.Errorf(422, "端口应在 1 至 65535 之间")
		}
		if mode := smtp["security"]; mode != nil && mode != "starttls" && mode != "tls" {
			return web.Errorf(422, "请选择加密方式")
		}
		from, _ := smtp["from"].(string)
		if a, err := mail.ParseAddress(from); err != nil || a.Address != from {
			return web.Errorf(422, "请填写发件邮箱")
		}
		password, _ := smtp["password"].(string)
		if user, _ := smtp["username"].(string); user != "" && password == "" {
			return web.Errorf(422, "请填写 SMTP 密码")
		}
		if password != "" && before["smtp.password"] == nil && (before["smtp.host"] != nil || before["smtp.port"] != nil || before["smtp.security"] != nil || before["smtp.username"] != nil) {
			return web.Errorf(422, "更换 SMTP 服务器后请重新输入密码")
		}
	}
	return nil
}

func DefaultDisk(ctx context.Context) (string, error) {
	data, err := readOptions(ctx, "storage")
	if err != nil {
		return "", err
	}
	d, _ := data["storage"]["driver"].(string)
	if d == "" || d == "default" {
		return config.From(ctx).Filesystems.Default, nil
	}
	if d == "local" {
		return d, nil
	}
	return "admin-" + d, nil
}

func configuredDisk(ctx context.Context, name string) (*storage.Disk, error) {
	key := strings.TrimPrefix(name, "admin-")
	values, err := readOptions(ctx, key)
	if err != nil {
		return nil, err
	}
	group := values[key]
	id, _ := group["access_key"].(string)
	secret, _ := group["secret_key"].(string)
	if id == "" || secret == "" {
		return nil, web.Errorf(422, "未配置存储密钥")
	}
	bucket, _ := group["bucket"].(string)
	region, _ := group["region"].(string)
	endpoint, _ := group["endpoint"].(string)
	cfg := config.S3Disk{Bucket: bucket, Region: region, Endpoint: endpoint, PathStyle: group["path_style"] == true,
		Credentials: config.AWSCredentials{AccessKeyID: id, SecretAccessKey: secret}, ConnectTimeout: 10 * time.Second}
	return storage.New(config.Filesystems{Default: name, Disks: map[string]config.Disk{name: cfg}}, config.From(ctx).App.BasePath, slog.Default())
}
