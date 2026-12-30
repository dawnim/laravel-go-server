package generator

import (
	"archive/zip"
	"encoding/json"
	"io"
	"path"
	"strings"

	laravel "go.laravel.com"
	"go.laravel.com/web"

	"github.com/dawnim/laravel-go-server/handlers"
	"github.com/dawnim/laravel-go-server/models"
	"github.com/dawnim/laravel-go-server/services"
)

func Index(r *web.Request) *web.Response { return handlers.Result(services.BusinessTables(r)) }

func Show(r *web.Request) *web.Response {
	d, err := services.Describe(r, r.PathValue("table"))
	if err != nil {
		return handlers.Error(422, err.Error())
	}
	for _, menu := range laravel.ServicesOf[*services.Navigation](r).Business {
		if menu.Key == "app."+d.Table {
			d.Title = menu.Title
			d.ParentKey = menu.ParentKey
			d.Directory = strings.Trim(path.Dir(menu.Path), "/")
			d.Transfers = menu.Transfers
			break
		}
	}
	return handlers.OK(d)
}

func Store(r *web.Request) *web.Response {
	d, err := r.Bind[services.Definition]()
	if err != nil {
		return web.Fail(err)
	}
	files, err := services.Generate(r, d)
	if err != nil {
		return handlers.Error(422, err.Error())
	}
	if r.URL.Query().Get("download") != "1" {
		if !models.CurrentUser(r).SuperAdmin {
			for i := range files {
				files[i].Diff = ""
			}
		}
		return handlers.OK(files)
	}
	return web.Stream(func(w io.Writer) error {
		out := zip.NewWriter(w)
		for _, f := range files {
			file, err := out.Create(f.Path)
			if err != nil {
				return err
			}
			if _, err = io.WriteString(file, f.Code); err != nil {
				return err
			}
		}
		meta, err := out.Create(d.Table + ".json")
		if err != nil {
			return err
		}
		if err = json.NewEncoder(meta).Encode(d); err != nil {
			return err
		}
		return out.Close()
	}).WithHeader("Content-Type", "application/zip").WithHeader("Content-Disposition", "attachment; filename="+d.Table+".zip").WithHeader("Cache-Control", "private, no-store")
}

// Write accepts a definition only. Paths and source text are rendered locally.
func Write(r *web.Request) *web.Response {
	if !models.CurrentUser(r).SuperAdmin {
		return handlers.Error(403, "只有超级管理员可以写入项目")
	}
	d, err := r.Bind[services.Definition]()
	if err != nil {
		return web.Fail(err)
	}
	files, err := services.Generate(r, d)
	if err != nil {
		return handlers.Error(422, err.Error())
	}
	if err := services.WriteSources(files); err != nil {
		return handlers.Error(409, err.Error())
	}
	var paths []string
	for _, f := range files {
		if f.State != "same" {
			paths = append(paths, f.Path)
		}
	}
	if len(paths) > 0 {
		if err := services.Audit(r, r, "generator", "write", 0, nil, map[string]any{"table": d.Table, "files": paths}); err != nil {
			return web.Fail(err)
		}
	}
	return handlers.OK(map[string]any{"files": paths})
}
