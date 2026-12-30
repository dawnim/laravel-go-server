package clientip

import (
	laravel "go.laravel.com"
	"go.laravel.com/web"
)

func Register(r *laravel.Registrar) error {
	env := r.Env()
	cfg := Config{
		Mode:           env.String("CLIENT_IP_MODE", "trusted"),
		Headers:        env.List("CLIENT_IP_HEADERS"),
		TrustedProxies: env.List("TRUSTED_PROXIES"),
		Cloudflare:     env.Bool("CLOUDFLARE_PROXIES"),
		CloudFront:     env.Bool("CLOUDFRONT_PROXIES"),
		Directory:      r.Config().App.StoragePath("app", "clientip"),
	}
	if cfg.Mode == "simple" {
		cfg.Headers = env.List("CLIENT_IP_SIMPLE_HEADERS")
	} else if len(cfg.Headers) == 0 {
		cfg.Headers = []string{"X-Forwarded-For", "X-Real-IP"}
	}
	resolver, err := New(cfg)
	if err != nil {
		return err
	}
	// Laravel 在进入中间件前会移除不受信来源的 X-Forwarded-*。
	r.Middleware(func(m *laravel.Middleware) {
		m.TrustedProxies = append(m.TrustedProxies, cfg.TrustedProxies...)
		ranges := resolver.snapshot.Load()
		if cfg.Cloudflare {
			for _, prefix := range ranges.cloudflare {
				m.TrustedProxies = append(m.TrustedProxies, prefix.String())
			}
		}
		if cfg.CloudFront {
			for _, prefix := range ranges.cloudfront {
				m.TrustedProxies = append(m.TrustedProxies, prefix.String())
			}
		}
	})
	r.Services(resolver)
	return nil
}

// IP 默认沿用 Laravel 的代理配置。启用自定义解析后从直连地址开始校验。
func IP(r *web.Request) string {
	resolver := laravel.ServicesOf[*Resolver](r)
	cfg := &resolver.config
	if cfg.Mode == "trusted" && len(cfg.TrustedProxies) == 0 && !cfg.Cloudflare && !cfg.CloudFront {
		return r.IP()
	}
	return resolver.IP(r.Request)
}
