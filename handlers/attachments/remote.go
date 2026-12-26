package attachments

import (
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"net/http"
	"os"
	"path"
	"strings"
	"time"

	"go.laravel.com/web"

	"github.com/dawnim/laravel-go-server/handlers"
	"github.com/dawnim/laravel-go-server/services"
)

type RemoteInput struct {
	URL        string `json:"url"`
	CategoryID *int64 `json:"category_id"`
}

func Remote(r *web.Request, owner services.Owner) *web.Response {
	return remote(r, owner, services.PublicClient(10*time.Second))
}

func remote(r *web.Request, owner services.Owner, client *http.Client) *web.Response {
	in, err := r.Bind[RemoteInput]()
	if err != nil {
		return web.Fail(err)
	}
	target, err := services.PublicURL(strings.TrimSpace(in.URL))
	if err != nil {
		return web.Fail(err)
	}
	if in.CategoryID != nil && *in.CategoryID < 0 {
		return handlers.Error(422, "附件分类无效")
	}
	req, err := http.NewRequestWithContext(r, http.MethodGet, target.String(), nil)
	if err != nil {
		return handlers.Error(422, "图片地址无效")
	}
	response, err := client.Do(req)
	if err != nil {
		return handlers.Error(422, "无法访问图片，请检查公网地址和网络")
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return handlers.Error(422, "图片地址需直接返回图片，不支持重定向")
	}
	limit := int64(services.DirectUploadSize)
	if owner.MaxSize > 0 {
		limit = min(limit, owner.MaxSize)
	}
	if response.ContentLength > limit {
		return handlers.Error(413, "网络图片超过上传大小限制")
	}
	file, err := os.CreateTemp("", "admin-image-*")
	if err != nil {
		return web.Fail(err)
	}
	defer os.Remove(file.Name())
	defer file.Close()
	size, err := io.Copy(file, io.LimitReader(response.Body, limit+1))
	if err != nil {
		return handlers.Error(422, "图片下载失败")
	}
	if size > limit {
		return handlers.Error(413, "网络图片超过上传大小限制")
	}
	ext, err := imageExtension(file, size)
	if err != nil {
		return web.Fail(err)
	}
	name := path.Base(target.Path)
	name = strings.TrimSuffix(name, path.Ext(name))
	if !services.ValidFileName(name) || !services.ValidFileName(name+"."+ext) {
		name = "image"
	}
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		return web.Fail(err)
	}
	return handlers.Result(owner.StoreUpload(r, services.FileInfo{Name: name + "." + ext, Size: size, CategoryID: in.CategoryID}, file))
}

func imageExtension(file *os.File, size int64) (string, error) {
	cfg, format, err := image.DecodeConfig(io.NewSectionReader(file, 0, size))
	if err != nil || format != "png" && format != "jpeg" && format != "gif" {
		return "", web.Errorf(422, "仅支持 PNG、JPEG 和 GIF 图片")
	}
	// Limit decoded memory before attempting full validation of the bitmap.
	if cfg.Width <= 0 || cfg.Height <= 0 || cfg.Width > 16_000_000/cfg.Height {
		return "", web.Errorf(422, "图片最多 1600 万像素")
	}
	if _, _, err := image.Decode(io.NewSectionReader(file, 0, size)); err != nil {
		return "", web.Errorf(422, "图片内容损坏")
	}
	if format == "jpeg" {
		return "jpg", nil
	}
	return format, nil
}
