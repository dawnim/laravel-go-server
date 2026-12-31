package services

import (
	"bytes"
	"context"
	"image"
	_ "image/gif"
	"image/jpeg"
	_ "image/png"
	"io"
	"os"

	"go.laravel.com/storage"
	"golang.org/x/image/draw"
	_ "golang.org/x/image/webp"

	"github.com/dawnim/laravel-go-server/models"
)

var ImageTypes = []string{"image/png", "image/jpeg", "image/webp", "image/gif", "image/avif"}

// Go decodes JPEGs at full size. Process only one large photo at a time.
var largePhoto = make(chan struct{}, 1)

// Each physical image has at most one preview. Never decode an unbounded raster.
func prepareImage(ctx context.Context, disk *storage.Disk, f *models.AdminFile, file *os.File) error {
	cfg, format, err := image.DecodeConfig(io.NewSectionReader(file, 0, f.Size))
	if err != nil {
		return nil
	}
	f.Width, f.Height = cfg.Width, cfg.Height
	side := max(f.Width, f.Height)
	if side <= 640 || f.Height <= 0 || f.Width > 25_000_000/f.Height {
		return nil
	}
	if f.Width > 16_000_000/f.Height {
		if format != "jpeg" {
			return nil
		}
		select {
		case largePhoto <- struct{}{}:
			defer func() { <-largePhoto }()
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	src, _, err := image.Decode(io.NewSectionReader(file, 0, f.Size))
	if err != nil {
		return nil
	}
	dst := image.NewRGBA(image.Rect(0, 0, max(1, f.Width*640/side), max(1, f.Height*640/side)))
	draw.Draw(dst, dst.Bounds(), image.White, image.Point{}, draw.Src)
	draw.ApproxBiLinear.Scale(dst, dst.Bounds(), src, src.Bounds(), draw.Over, nil)
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, dst, &jpeg.Options{Quality: 84}); err != nil {
		return err
	}
	f.Thumbnail = f.Path + ".thumb.jpg"
	return disk.WriteStream(ctx, f.Thumbnail, &buf)
}
