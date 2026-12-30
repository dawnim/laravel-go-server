package settings

import (
	"context"
	"crypto/rand"
	"time"

	"go.laravel.com/web"

	"github.com/dawnim/laravel-go-server/handlers"
	"github.com/dawnim/laravel-go-server/services"
)

func TestStorage(r *web.Request) *web.Response {
	f, err := r.Bind[struct {
		Values map[string]any `json:"values"`
	}]()
	if err != nil {
		return web.Fail(err)
	}
	ctx, err := services.TestOptions(r, "storage", f.Values)
	if err != nil {
		return web.Fail(err)
	}
	name, err := services.DefaultDisk(ctx)
	if err != nil {
		return web.Fail(err)
	}
	disk, err := services.PrivateDisk(ctx, name)
	if err != nil {
		return handlers.Error(422, "磁盘不可用，请检查存储配置")
	}
	start := time.Now()
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	key := "admin/probes/" + rand.Text()
	var failure string
	if err := disk.Put(ctx, key, []byte(key)); err != nil {
		failure = "写入失败，请检查存储配置和写入权限"
	} else {
		data, err := disk.GetWithLimit(ctx, key, 128)
		cleanup, done := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer done()
		if disk.Delete(cleanup, key) != nil {
			failure = "测试文件清理失败，请检查删除权限"
		} else if err != nil || string(data) != key {
			failure = "读取校验失败，请检查读取权限"
		}
	}
	result := map[string]any{"disk": name, "duration": time.Since(start).Milliseconds(), "success": failure == ""}
	if err := services.Audit(r, r, "settings", "test-storage", 0, nil, result); err != nil {
		return web.Fail(err)
	}
	if failure != "" {
		return handlers.Error(502, failure)
	}
	return handlers.OK(result)
}
