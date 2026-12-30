package captcha

import (
	"bytes"
	"crypto/rand"
	"encoding/base64"
	"time"

	image "github.com/dchest/captcha"
	"go.laravel.com/cache"
	"go.laravel.com/web"

	"github.com/dawnim/laravel-go-server/handlers"
	"github.com/dawnim/laravel-go-server/services"
)

func Show(r *web.Request) *web.Response {
	settings, err := services.Settings(r)
	if err != nil {
		return web.Fail(err)
	}
	if !settings.Captcha {
		return handlers.OK(map[string]bool{"enabled": false})
	}
	id := rand.Text()
	digits := image.RandomDigits(4)
	var buf bytes.Buffer
	if _, err := image.NewImage(id, digits, 124, 42).WriteTo(&buf); err != nil {
		return web.Fail(err)
	}
	for i := range digits {
		digits[i] += '0'
	}
	if err := cache.Put(r, services.TempCaptcha+id, string(digits), 2*time.Minute); err != nil {
		return web.Fail(err)
	}
	return handlers.OK(map[string]any{"enabled": true, "id": id, "image": "data:image/png;base64," + base64.StdEncoding.EncodeToString(buf.Bytes())})
}
