package transfers

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/queue"
	"go.laravel.com/web"

	"github.com/dawnim/laravel-go-server/handlers"
	"github.com/dawnim/laravel-go-server/jobs"
	"github.com/dawnim/laravel-go-server/models"
	"github.com/dawnim/laravel-go-server/services"
)

type Resource struct{ Sheet services.TransferResource }

func receive(r *web.Request, file, name string) *web.Response {
	r.AfterResponse(func() { _ = os.Remove(file) })
	return web.Download(file, name).WithHeader("Cache-Control", "private, no-store")
}

func (s Resource) Template(r *web.Request) *web.Response {
	format := r.URL.Query().Get("format")
	if format == "" {
		format = "xlsx"
	}
	path, err := services.MakeSheet(format, s.Sheet.Columns, func(func([]string) error) error { return nil })
	if err != nil {
		return web.Fail(err)
	}
	return receive(r, path, s.Sheet.Label+"导入模板."+format)
}

type ImportInput struct {
	File    *web.Upload `json:"file"`
	Confirm bool        `json:"confirm"`
	Async   bool        `json:"async"`
}

func (s Resource) Import(r *web.Request) *web.Response {
	in, err := r.Bind[ImportInput]()
	if err != nil {
		return web.Fail(err)
	}
	if in.File == nil || !services.ValidFileName(in.File.Name) {
		return handlers.Error(422, "请选择文件")
	}
	format := strings.ToLower(strings.TrimPrefix(filepath.Ext(in.File.Name), "."))
	if !services.SheetFormat(format) {
		return handlers.Error(422, "仅支持 CSV 和 XLSX")
	}
	file, err := in.File.Open()
	if err != nil {
		return web.Fail(err)
	}
	defer file.Close()
	user := models.CurrentUser(r)
	t := models.AdminTransfer{UserID: user.ID, Kind: "import", Name: in.File.Name, Format: format, Resource: s.Sheet.Name}
	if !in.Confirm {
		var preview [][]string
		_, err := services.ReadSheet(r, file, format, s.Sheet.Columns, 10, func(_ int, row []string) error { preview = append(preview, row); return nil })
		return handlers.Result(map[string]any{"columns": s.Sheet.Columns, "rows": preview}, err)
	}
	if !in.Async && in.File.Size <= services.SyncImportBytes {
		rows, err := services.ReadSheet(r, file, format, s.Sheet.Columns, services.SyncImportRows+1, func(int, []string) error { return nil })
		if err != nil {
			return web.Fail(err)
		}
		if rows <= services.SyncImportRows {
			if _, err = file.Seek(0, 0); err != nil {
				return web.Fail(err)
			}
			n, err := s.Sheet.Import(r, *user, t, file, func(context.Context, int) error { return nil })
			return handlers.Result(map[string]int{"count": n}, err)
		}
	}
	if err = services.CreateTransfer(r, &t, in.File); err != nil {
		return web.Fail(err)
	}
	return enqueue(r, t)
}

type ExportInput struct {
	Format  string `json:"format"`
	Keyword string `json:"keyword"`
	Name    string `json:"name"`
	Code    string `json:"code"`
	Status  int    `json:"status"`
	Async   bool   `json:"async"`
}

func (s Resource) Export(r *web.Request) *web.Response {
	f, err := r.Bind[ExportInput]()
	if err != nil {
		return web.Fail(err)
	}
	if f.Format == "" {
		f.Format = "xlsx"
	}
	if !services.SheetFormat(f.Format) {
		return handlers.Error(422, "仅支持 CSV 和 XLSX")
	}
	filters := models.TransferFilters{Keyword: f.Keyword, Name: f.Name, Code: f.Code, Status: f.Status}
	me := models.CurrentUser(r)
	t := models.AdminTransfer{UserID: me.ID, Kind: "export", Resource: s.Sheet.Name, Format: f.Format, Filters: db.NewJSON(filters)}
	if _, err := services.TransferFor(r, me, t); err != nil {
		return web.Fail(err)
	}
	count, err := s.Sheet.Count(r, filters)
	if err != nil {
		return web.Fail(err)
	}
	if err := services.Audit(r, r, s.Sheet.Name, "export", 0, nil, map[string]any{"count": count, "format": f.Format}); err != nil {
		return web.Fail(err)
	}
	name := s.Sheet.Label + "-" + date.Now(r).Format("20060102-150405") + "." + f.Format
	t.Count, t.Name = count, name
	if !f.Async && count <= services.SyncExportRows {
		path, _, err := s.Sheet.Export(r, t)
		if err != nil {
			return web.Fail(err)
		}
		return receive(r, path, name)
	}
	if err = services.CreateTransfer(r, &t, nil); err != nil {
		return web.Fail(err)
	}
	return enqueue(r, t)
}

func enqueue(r *web.Request, t models.AdminTransfer) *web.Response {
	if _, err := queue.Dispatch(r, jobs.ProcessTransfer{ID: t.ID}); err != nil {
		if e := services.FailTransfer(r, t.ID, err); e != nil {
			return web.Fail(e)
		}
		return web.Fail(err)
	}
	return handlers.OK(map[string]any{"id": t.ID, "url": fmt.Sprintf("/admin/transfers/%d", t.ID)}).WithStatus(202)
}

type Filters struct {
	Keyword string `json:"keyword"`
	Status  string `json:"status"`
	Page    int    `json:"page"`
	PerPage *int   `json:"per_page"`
	From    int64  `json:"from"`
	To      int64  `json:"to"`
}

func mine(r *web.Request) *model.Builder[models.AdminTransfer] {
	return model.Query[models.AdminTransfer]().WhereEq("user_id", models.CurrentUser(r).ID)
}

func index(r *web.Request, q *model.Builder[models.AdminTransfer]) *web.Response {
	f, err := r.Query[Filters]()
	if err != nil {
		return web.Fail(err)
	}
	if f.Status != "" {
		q = q.WhereEq("status", f.Status)
	}
	if f.From > 0 {
		q = q.Where("created_at", ">=", f.From)
	}
	if f.To > 0 {
		q = q.Where("created_at", "<=", f.To)
	}
	return handlers.Result(handlers.List(r, q.OrderByDesc("id"), handlers.Filters{Page: f.Page, PerPage: f.PerPage, Keyword: f.Keyword}, "name"))
}

func (s Resource) Imports(r *web.Request) *web.Response {
	return index(r, mine(r).WhereEq("kind", "import").WhereEq("resource", s.Sheet.Name))
}

func Index(r *web.Request) *web.Response {
	return index(r, mine(r).WhereEq("kind", "export"))
}

func find(r *web.Request) (models.AdminTransfer, error) {
	id, err := handlers.ID(r)
	if err != nil {
		return models.AdminTransfer{}, err
	}
	t, err := mine(r).Find(r, id)
	if err != nil {
		return t, err
	}
	_, err = services.TransferFor(r, models.CurrentUser(r), t)
	return t, err
}

func Show(r *web.Request) *web.Response { return handlers.Result(find(r)) }

func Download(r *web.Request) *web.Response {
	t, err := find(r)
	if err != nil {
		return web.Fail(err)
	}
	if t.Kind != "export" {
		return handlers.Error(404, "导出文件不存在")
	}
	if t.ExpiresAt <= date.Now(r).Unix() {
		return handlers.Error(410, "导出文件已过期")
	}
	if t.Status != "success" {
		return handlers.Error(409, "文件尚不可用")
	}
	disk, err := services.PrivateDisk(r, t.Disk)
	if err != nil {
		return web.Fail(err)
	}
	return web.DiskDownload(disk, t.Path, t.Name).WithHeader("Cache-Control", "private, no-store")
}

func Cancel(r *web.Request) *web.Response {
	t, err := find(r)
	if err != nil {
		return web.Fail(err)
	}
	n, err := mine(r).WhereEq("id", t.ID).WhereEq("status", "waiting").Update(r, db.Values{"status": "cancelled", "updated_at": date.Now(r).Unix()})
	if err != nil {
		return web.Fail(err)
	}
	if n != 1 {
		return handlers.Error(409, "仅等待中的任务可以取消")
	}
	return handlers.OK(nil)
}

func Retry(r *web.Request) *web.Response {
	t, err := find(r)
	if err != nil {
		return web.Fail(err)
	}
	now := date.Now(r).Unix()
	n, err := mine(r).WhereEq("id", t.ID).WhereEq("status", "failed").WhereGt("expires_at", now).Update(r, db.Values{"status": "waiting", "progress": 0, "error": "", "updated_at": now})
	if err != nil {
		return web.Fail(err)
	}
	if n != 1 {
		return handlers.Error(409, "仅未过期的失败任务可以重试")
	}
	return enqueue(r, t)
}
