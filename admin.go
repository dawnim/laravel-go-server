// Package admin adds the Laravel Go admin API and its console commands.
package admin

import (
	"context"
	"errors"
	"html/template"
	"slices"

	laravel "go.laravel.com"

	"github.com/dawnim/laravel-go-server/commands"
	"github.com/dawnim/laravel-go-server/database/migrations"
	"github.com/dawnim/laravel-go-server/database/seeders"
	"github.com/dawnim/laravel-go-server/jobs"
	"github.com/dawnim/laravel-go-server/models"
	"github.com/dawnim/laravel-go-server/routes"
	"github.com/dawnim/laravel-go-server/services"
	"github.com/dawnim/laravel-go-server/support/clientip"
	"github.com/dawnim/laravel-go-server/support/telegram"
)

type Admin struct {
	Application    func() laravel.Options
	Catalog        *routes.Catalog
	Menus          []models.AdminMenu
	Resources      []routes.Resource
	Options        []services.OptionGroup
	Queues         commands.Queues
	Telegram       telegram.Handlers
	TelegramGroups []services.TelegramGroup
	FileResources  services.FileResources
	DeviceUsers    services.DeviceUsers
	UserSession    func(ctx context.Context, channel, memberID string) bool
	// PrivateChannel grants additional signed subscriptions to an authenticated personal socket.
	PrivateChannel func(ctx context.Context, channel, personal, memberID string) bool
}

func New(configure ...func(*Admin)) *Admin {
	a := &Admin{}
	for _, apply := range configure {
		apply(a)
	}
	return a
}

func (a *Admin) Register(r *laravel.Registrar) error {
	env := r.Env()
	if err := services.RegisterOptions(r, a.Options, a.TelegramGroups...); err != nil {
		return err
	}
	menus := append([]models.AdminMenu{}, a.Menus...)
	for _, resource := range a.Resources {
		menus = append(menus, resource.Menu())
		if resource.Transfer != nil {
			spec := *resource.Transfer
			spec.Fields = resource.Fields
			spec.Search = resource.Search
			services.RegisterTransferResource(r, spec)
		}
	}
	// 角色授权和分配都需要检查依赖查看权的字段操作。
	nav := &services.Navigation{Business: menus, FieldReads: map[string]string{}}
	for _, menu := range menus {
		for _, field := range menu.FieldGrants(nil) {
			for action, key := range field.Actions {
				if action != "read" && action != "write" {
					nav.FieldReads[key] = field.Actions["read"]
				}
			}
		}
	}
	r.Services(nav)
	r.Services(&a.DeviceUsers)
	if err := clientip.Register(r); err != nil {
		return err
	}
	commands.RegisterGeoIP(r)
	services.RegisterStorage(r, a.FileResources)
	services.RegisterNotifications(r)
	r.Mailer(services.SMTPMailer, services.SMTPTransport{})
	r.Schedule(services.ScheduleSessions)
	r.Migrations(migrations.All...)
	r.Seeders(seeders.Defaults(env))
	r.Services(&services.Defaults{Captcha: env.Bool("ADMIN_CAPTCHA")})
	jobs.RegisterTransfers(r)
	catalog := a.Catalog
	if catalog == nil {
		catalog = &routes.Catalog{}
	}
	r.Bare(catalog.Admin(a.Resources, menus...))
	commands.RegisterContract(r, catalog)
	r.Commands(&commands.Generate{}, &commands.Rename{}, &commands.Install{})
	publicURL := env.String("REVERB_PUBLIC_URL", r.Config().Broadcasting.Connections["reverb"].URL)
	r.ViewFuncs(func(context.Context) template.FuncMap {
		return template.FuncMap{"reverbURL": func() string { return publicURL }}
	})
	r.Commands(&commands.WebSocket{
		Channel:        env.String("REVERB_SCALING_CHANNEL"),
		UserSession:    a.UserSession,
		PrivateChannel: a.PrivateChannel,
	})
	commands.RegisterOperations(r)
	r.Commands(&commands.Telegram{Handlers: a.Telegram})
	queues := a.Queues
	enabled, err := telegram.Register(r)
	if err != nil {
		return err
	}
	if enabled {
		if slices.Contains(queues.Parallel, telegram.Queue) {
			return errors.New("telegram 不能配置为并发队列")
		}
		if !slices.Contains(queues.Serial, telegram.Queue) {
			queues.Serial = append(slices.Clip(queues.Serial), telegram.Queue)
		}
	}
	commands.RegisterProcesses(r, queues)
	commands.RegisterSchema(r, a.Application)
	return env.Err()
}
