// Package admin adds the Laravel Go admin API and its console commands.
package admin

import (
	"context"

	laravel "go.laravel.com"

	"github.com/dawnim/laravel-go-server/commands"
	"github.com/dawnim/laravel-go-server/database/migrations"
	"github.com/dawnim/laravel-go-server/database/seeders"
	"github.com/dawnim/laravel-go-server/jobs"
	"github.com/dawnim/laravel-go-server/models"
	"github.com/dawnim/laravel-go-server/routes"
	"github.com/dawnim/laravel-go-server/services"
	"github.com/dawnim/laravel-go-server/support/clientip"
)

type Admin struct {
	Application func() laravel.Options
	Menus       []models.AdminMenu
	Resources   []routes.Resource
	Options     []services.OptionGroup
	Queues      commands.Queues
	UserSession func(ctx context.Context, channel, memberID string) bool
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
	if err := services.RegisterOptions(r, a.Options); err != nil {
		return err
	}
	menus := append([]models.AdminMenu{}, a.Menus...)
	for _, resource := range a.Resources {
		if !resource.NoMenu {
			menus = append(menus, resource.Menu())
		}
		if resource.Transfer != nil {
			services.RegisterTransferResource(r, *resource.Transfer)
		}
	}
	r.Services(&services.Navigation{Business: menus})
	if err := clientip.Register(r); err != nil {
		return err
	}
	commands.RegisterGeoIP(r)
	services.RegisterStorage(r)
	services.RegisterNotifications(r)
	r.Mailer(services.SMTPMailer, services.SMTPTransport{})
	r.Schedule(services.ScheduleSessions)
	r.Migrations(migrations.All...)
	r.Seeders(seeders.Defaults(env))
	r.Services(&services.Defaults{Captcha: env.Bool("ADMIN_CAPTCHA")})
	jobs.RegisterTransfers(r)
	r.Bare(routes.Admin(a.Resources))
	r.Commands(&commands.Generate{}, &commands.Rename{})
	r.Commands(&commands.WebSocket{
		Scaling:        env.Bool("REVERB_SCALING_ENABLED"),
		Channel:        env.String("REVERB_SCALING_CHANNEL"),
		UserSession:    a.UserSession,
		PrivateChannel: a.PrivateChannel,
	})
	commands.RegisterOperations(r, a.Application)
	commands.RegisterProcesses(r, a.Queues.WithDatabaseQueues(r.Config()))
	commands.RegisterSchema(r, a.Application)
	return env.Err()
}
