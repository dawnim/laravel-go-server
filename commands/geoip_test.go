package commands

import (
	"context"
	"net/netip"
	"os"
	"path/filepath"
	"testing"

	laravel "go.laravel.com"
	"go.laravel.com/config"
	"go.laravel.com/laraveltest"

	"github.com/dawnim/laravel-go-server/support/geoip"
)

type geoIPPackage struct{}

func (geoIPPackage) Register(r *laravel.Registrar) error {
	RegisterGeoIP(r)
	return nil
}

func TestGeoIPCommandAndRegion(t *testing.T) {
	dir := t.TempDir()
	c := laraveltest.New(t, laravel.Options{
		Env:      config.NewEnv(map[string]string{"APP_BASE_PATH": dir, "GEOIP_DIRECTORY": "ip", "GEOIP_AUTO_UPDATE": "true"}),
		Packages: []laravel.Package{geoIPPackage{}},
	})
	ctx := c.Context()
	m := laravel.ServicesOf[*geoip.Manager](ctx)
	defer m.Close()
	data, err := os.ReadFile("../support/geoip/testdata/GeoIP2-City-Test.mmdb")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(dir, "ip"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "ip", "GeoLite2-City.mmdb"), data, 0600); err != nil {
		t.Fatal(err)
	}
	c.Command("admin:geoip lookup 81.2.69.142").AssertSuccessful().AssertOutputContains(`"country_code":"GB"`)
	c.Command("admin:geoip lookup").AssertFailed()
	c.Command("admin:geoip status").AssertSuccessful().AssertOutputContains(`"ready":true`)
	m.Extend(func(_ context.Context, ip netip.Addr, r *geoip.Result) error {
		if ip.Is6() {
			r.CountryCode = "CN"
			r.Province = "浙江省"
			r.City = "杭州市"
		}
		return nil
	})
	for ip, want := range map[string]string{"240c::6666": "浙江省", "81.2.69.142": "英国", "127.0.0.1": "", "10.2.3.4": "", "::1": "", "invalid": ""} {
		if got := geoip.Region(ctx, ip); got != want {
			t.Errorf("Region(%s) = %q, want %q", ip, got, want)
		}
	}
}
