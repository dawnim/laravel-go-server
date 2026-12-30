package services

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"slices"
	"strconv"
	"time"

	"go.laravel.com/storage"
	"go.laravel.com/web"

	"github.com/dawnim/laravel-go-server/models"
)

const partsRoot = "admin/parts"

type UploadProgress struct {
	PartSize int64 `json:"part_size"`
	Parts    int   `json:"parts"`
	Uploaded []int `json:"uploaded"`
}

func uploadDisk(ctx context.Context) (*storage.Disk, error) {
	name, err := DefaultDisk(ctx)
	if err != nil {
		return nil, err
	}
	return PrivateDisk(ctx, name)
}

func (o Owner) parts(ctx context.Context, checksum string, size int64) (*storage.Disk, string, error) {
	if !o.valid() || !sha256Pattern.MatchString(checksum) || !o.permitsSize(size) {
		return nil, "", web.Errorf(422, "无效的分片上传信息")
	}
	disk, err := uploadDisk(ctx)
	return disk, fmt.Sprintf("%s/%s/%d/%s/%d", partsRoot, o.Type, o.ID, checksum, size), err
}

func (in FileInfo) partCount() int { return int((in.Size + UploadPartSize - 1) / UploadPartSize) }

func (o Owner) Progress(ctx context.Context, in FileInfo) (UploadProgress, error) {
	var progress UploadProgress
	if err := o.checkUpload(ctx, in); err != nil {
		return progress, err
	}
	if !o.permits(in) {
		return progress, web.Errorf(422, "无效的上传信息")
	}
	disk, dir, err := o.parts(ctx, in.SHA256, in.Size)
	if err != nil {
		return progress, err
	}
	progress.PartSize = UploadPartSize
	progress.Parts = in.partCount()
	progress.Uploaded = []int{}
	for key, err := range disk.Files(ctx, dir) {
		if errors.Is(err, fs.ErrNotExist) {
			break
		}
		if err != nil {
			return progress, err
		}
		index, err := strconv.Atoi(path.Base(key))
		if err == nil && index >= 0 && index < progress.Parts {
			progress.Uploaded = append(progress.Uploaded, index)
		}
	}
	slices.Sort(progress.Uploaded)
	return progress, nil
}

func (o Owner) UploadPart(ctx context.Context, checksum string, size int64, index int, file *web.Upload) error {
	disk, dir, err := o.parts(ctx, checksum, size)
	if err != nil {
		return err
	}
	if index < 0 || index >= (FileInfo{Size: size}).partCount() || file == nil || file.Size != min(int64(UploadPartSize), size-int64(index)*UploadPartSize) {
		return web.Errorf(422, "分片序号或大小不正确")
	}
	_, err = file.StoreAs(ctx, disk, dir, strconv.Itoa(index))
	return err
}

func (o Owner) CompleteUpload(ctx context.Context, in FileInfo) (*models.AdminAttachment, error) {
	if err := o.checkUpload(ctx, in); err != nil {
		return nil, err
	}
	if !o.permits(in) {
		return nil, web.Errorf(422, "无效的附件信息")
	}
	disk, dir, err := o.parts(ctx, in.SHA256, in.Size)
	if err != nil {
		return nil, err
	}
	merged, err := os.CreateTemp("", "admin-upload-*")
	if err != nil {
		return nil, err
	}
	defer os.Remove(merged.Name())
	defer merged.Close()
	sum := sha256.New()
	dst := io.MultiWriter(merged, sum)
	for index := range in.partCount() {
		file, err := disk.ReadStream(ctx, path.Join(dir, strconv.Itoa(index)))
		if errors.Is(err, fs.ErrNotExist) {
			return nil, web.Errorf(422, "分片 %d 尚未上传", index)
		}
		if err != nil {
			return nil, err
		}
		n, err := io.Copy(dst, io.LimitReader(file, UploadPartSize+1))
		file.Close()
		if err != nil {
			return nil, err
		}
		if n != min(int64(UploadPartSize), in.Size-int64(index)*UploadPartSize) {
			return nil, web.Errorf(422, "分片 %d 大小不正确", index)
		}
	}
	// Discard corrupt parts, but leave verified parts available on storage failures.
	if hex.EncodeToString(sum.Sum(nil)) != in.SHA256 {
		_ = disk.DeleteDirectory(ctx, dir)
		return nil, errSHA256Mismatch
	}
	result, err := o.reference(ctx, in, merged)
	if err == nil {
		_ = disk.DeleteDirectory(ctx, dir)
	}
	return result, err
}

func pruneUploadParts(ctx context.Context, cutoff time.Time) error {
	disk, err := uploadDisk(ctx)
	if err != nil {
		return err
	}
	for key, err := range disk.AllFiles(ctx, partsRoot) {
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return err
		}
		modified, err := disk.LastModified(ctx, key)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return err
		}
		if modified.Before(cutoff) {
			if err := disk.Delete(ctx, key); err != nil && !errors.Is(err, fs.ErrNotExist) {
				return err
			}
		}
	}
	return nil
}
