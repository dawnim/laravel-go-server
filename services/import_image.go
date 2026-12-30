package services

import (
	"context"
	"image"
	"io"
	"net/http"
	"net/url"
	"os"
	"path"
	"strings"
	"time"

	"go.laravel.com/config"
	"go.laravel.com/web"

	"github.com/dawnim/laravel-go-server/models"
)

// ImportImage shares the upload pipeline with local files. Resolve public
// links in-process so revoking the link cannot break a saved image.
func (o Owner) ImportImage(ctx context.Context, raw string, in FileInfo) (*models.AdminAttachment, error) {
	return o.importImage(ctx, strings.TrimSpace(raw), in, PublicClient(10*time.Second))
}

func (o Owner) importImage(ctx context.Context, raw string, in FileInfo, client *http.Client) (*models.AdminAttachment, error) {
	if err := o.checkUpload(ctx, in); err != nil {
		return nil, err
	}
	u, err := url.Parse(raw)
	if err != nil || u.User != nil {
		return nil, web.Errorf(422, "图片地址无效")
	}
	if strings.HasPrefix(u.Path, "/media/") && (strings.HasPrefix(raw, "/media/") || strings.EqualFold(u.Scheme+"://"+u.Host, config.From(ctx).App.URL)) {
		if in.Scope == "" {
			in.Scope = "library"
		}
		if len(o.MimeTypes) == 0 {
			o.MimeTypes = ImageTypes
		}
		return o.ResolveShare(ctx, u.Path, in)
	}
	target, err := PublicURL(raw)
	if err != nil || target.Scheme != "https" {
		return nil, web.Errorf(422, "请输入公网 HTTPS 图片地址")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target.String(), nil)
	if err != nil {
		return nil, web.Errorf(422, "图片地址无效")
	}
	response, err := client.Do(req)
	if err != nil {
		return nil, web.Errorf(422, "无法访问图片，请检查公网地址和网络")
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return nil, web.Errorf(422, "图片地址需直接返回图片，不支持重定向")
	}
	limit := int64(DirectUploadSize)
	if o.MaxSize > 0 {
		limit = min(limit, o.MaxSize)
	}
	if response.ContentLength > limit {
		return nil, web.Errorf(413, "网络图片超过上传大小限制")
	}
	file, err := os.CreateTemp("", "admin-image-*")
	if err != nil {
		return nil, err
	}
	defer os.Remove(file.Name())
	defer file.Close()
	in.Size, err = io.Copy(file, io.LimitReader(response.Body, limit+1))
	if err != nil {
		return nil, web.Errorf(422, "图片下载失败")
	}
	if in.Size > limit {
		return nil, web.Errorf(413, "网络图片超过上传大小限制")
	}
	cfg, ext, err := image.DecodeConfig(io.NewSectionReader(file, 0, in.Size))
	if err != nil || ext != "png" && ext != "jpeg" && ext != "gif" && ext != "webp" {
		return nil, web.Errorf(422, "仅支持 PNG、JPEG、GIF 和 WebP 图片")
	}
	if cfg.Width <= 0 || cfg.Height <= 0 || cfg.Width > 16_000_000/cfg.Height {
		return nil, web.Errorf(422, "图片最多 1600 万像素")
	}
	if _, _, err := image.Decode(io.NewSectionReader(file, 0, in.Size)); err != nil {
		return nil, web.Errorf(422, "图片内容损坏")
	}
	if ext == "jpeg" {
		ext = "jpg"
	}
	name := path.Base(target.Path)
	name = strings.TrimSuffix(name, path.Ext(name))
	if !ValidFileName(name) || !ValidFileName(name+"."+ext) {
		name = "image"
	}
	in.Name = name + "." + ext
	return o.StoreUpload(ctx, in, file)
}
