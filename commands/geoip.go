package commands

import (
	"context"
	"encoding/json/v2"
	"errors"
	"path/filepath"

	laravel "go.laravel.com"
	"go.laravel.com/console"
	"go.laravel.com/schedule"

	"github.com/dawnim/laravel-go-server/support/geoip"
)

type GeoIP struct{}

func RegisterGeoIP(r *laravel.Registrar) {
	env := r.Env()
	sources := geoip.DefaultSources()
	for file, key := range map[string]string{
		"ip2region_v4.xdb": "IPV4", "ip2region_v6.xdb": "IPV6",
		"GeoLite2-City.mmdb": "CITY", "GeoLite2-Country.mmdb": "COUNTRY", "GeoLite2-ASN.mmdb": "ASN",
	} {
		sources[file] = env.String("GEOIP_"+key+"_URL", sources[file])
	}
	directory := env.String("GEOIP_DIRECTORY", "storage/app/geoip")
	if !filepath.IsAbs(directory) {
		directory = filepath.Join(r.Config().App.BasePath, directory)
	}
	manager := geoip.New(geoip.Config{
		Enabled:   env.Bool("GEOIP_ENABLED", true),
		Directory: directory,
		Sources:   sources,
	})
	r.Services(manager)
	r.Commands(&GeoIP{})
	if manager.Config.Enabled && env.Bool("GEOIP_AUTO_UPDATE") {
		r.Schedule(func(_ context.Context, s *schedule.Schedule) {
			s.Call("admin:geoip", manager.Update).DailyAt("03:30").WithoutOverlapping().OnOneRunner()
		})
	}
}

func (*GeoIP) Name() string        { return "admin:geoip" }
func (*GeoIP) Description() string { return "更新离线 IP 数据库、查看状态或查询属地" }
func (*GeoIP) Arguments() []laravel.Argument {
	return []laravel.Argument{{Name: "ACTION", Description: "update（默认）、status 或 lookup"}, {Name: "IP", Description: "要查询的 IPv4 或 IPv6 地址"}}
}

func (*GeoIP) Run(ctx context.Context, c *console.Console) error {
	manager := laravel.ServicesOf[*geoip.Manager](ctx)
	action := "update"
	if len(c.Args) > 0 {
		action = c.Args[0]
	}
	var result any
	var err error
	switch action {
	case "lookup":
		if len(c.Args) != 2 {
			return errors.New("请提供 IP 地址")
		}
		result, err = manager.Lookup(ctx, c.Args[1])
	case "update":
		if err := manager.Update(ctx); err != nil {
			return err
		}
		fallthrough
	case "status":
		result = manager.Status()
	default:
		return errors.New("请选择 update、status 或 lookup")
	}
	if err != nil {
		return err
	}
	data, err := json.Marshal(result)
	if err != nil {
		return err
	}
	c.Linef("%s", data)
	return nil
}
