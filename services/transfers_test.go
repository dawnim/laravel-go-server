package services_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"go.laravel.com/db"
	"go.laravel.com/laraveltest"
	"go.laravel.com/model"
	"go.laravel.com/queuetest"
	"go.laravel.com/webtest"

	"github.com/dawnim/laravel-go-server/jobs"
	"github.com/dawnim/laravel-go-server/models"
	"github.com/dawnim/laravel-go-server/services"
)

func transferAdmin(t *testing.T, c *laraveltest.Client) (*laraveltest.Client, int64) {
	t.Helper()
	a, id := signedIn(t, c, "admin")
	setSuper(t, c.Context(), id, true)
	return a, id
}

func setSuper(t *testing.T, ctx context.Context, id int64, super bool) {
	t.Helper()
	if _, err := model.Query[models.AdminUser]().WhereEq("id", id).Update(ctx, db.Values{"super_admin": super}); err != nil {
		t.Fatal(err)
	}
}

func TestPositionSheetPreviewAtomicityAndFormats(t *testing.T) {
	c := inboxApp(t)
	a, _ := transferAdmin(t, c)
	b, _ := signedIn(t, c, "guest")
	b.GetJSON("/admin/positions/import-template").AssertStatus(403)
	header := a.Get("/admin/positions/import-template?format=csv").AssertOK().Body
	file := webtest.File{Field: "file", Name: "岗位.csv", Content: []byte(header + "研发,dev,1,1,说明\n运维,ops,2,2,=1+2\n")}
	const endpoint = "/admin/positions/imports"
	a.Upload(endpoint, nil, file).AssertOK().AssertJSONPath("data.rows.0.0", "研发")
	c.AssertDatabaseCount("admin_positions", 0)
	form := url.Values{"confirm": {"1"}}
	a.Upload(endpoint, form, webtest.File{Field: "file", Name: "bad.csv", Content: []byte(header + "合法,valid,1,1,\n错误,invalid,a,2,\n")}).AssertStatus(422).AssertSee("第 3 行")
	c.AssertDatabaseCount("admin_positions", 0)
	a.Upload(endpoint, form, file).AssertOK().AssertJSONPath("data.count", 2)
	a.Upload(endpoint, form, file).AssertStatus(422)
	c.AssertDatabaseCount("admin_positions", 2).AssertDatabaseCount("admin_operation_logs", 1)
	csv := a.PostJSON("/admin/positions/exports", payload{"format": "csv", "keyword": "ops"}).AssertOK().Body
	if !strings.Contains(csv, "'=1+2") || strings.Contains(csv, "dev") {
		t.Fatal(csv)
	}
	fileX, err := services.MakeSheet("xlsx", services.PositionsSheet.Columns, func(emit func([]string) error) error { return emit([]string{"测试", "qa", "0", "1", ""}) })
	if err != nil {
		t.Fatal(err)
	}
	defer os.Remove(fileX)
	data, err := os.ReadFile(fileX)
	if err != nil {
		t.Fatal(err)
	}
	a.Upload(endpoint, form, webtest.File{Field: "file", Name: "岗位.xlsx", Content: data}).AssertOK().AssertJSONPath("data.count", 1)
	xlsx := a.PostJSON("/admin/positions/exports", payload{"format": "xlsx"}).AssertOK().Body
	count, err := services.ReadSheet(c.Context(), strings.NewReader(xlsx), "xlsx", services.PositionsSheet.Columns, 0, func(int, []string) error { return nil })
	if count != 3 || err != nil {
		t.Fatal(count, err)
	}
}

func transferID(res *webtest.Response) int64 {
	return res.AssertStatus(202).JSON[struct {
		Data struct {
			ID int64 `json:"id"`
		} `json:"data"`
	}]().Data.ID
}

func TestLargeImportQueuesAndCommitsOnce(t *testing.T) {
	c := inboxApp(t)
	a, _ := transferAdmin(t, c)
	pushed := queuetest.New(c)
	var data bytes.Buffer
	data.WriteString(a.Get("/admin/positions/import-template?format=csv").AssertOK().Body)
	for i := range services.SyncImportRows + 1 {
		fmt.Fprintf(&data, "名称%d,c%d,0,1,\n", i, i)
	}
	id := transferID(a.Upload("/admin/positions/imports", url.Values{"confirm": {"1"}}, webtest.File{Field: "file", Name: "岗位.csv", Content: data.Bytes()}))
	pushed.AssertPushed(func(j queuetest.Job[jobs.ProcessTransfer]) bool { return j.Job.ID == id && j.Queue == "parallel" })
	c.AssertDatabaseCount("admin_positions", 0)
	job := jobs.ProcessTransfer{ID: id}
	for range 2 {
		if err := job.Handle(c.Context()); err != nil {
			t.Fatal(err)
		}
	}
	c.AssertDatabaseCount("admin_positions", services.SyncImportRows+1)
	a.GetJSON("/admin/positions/imports").AssertOK().AssertJSONPath("data.items.0.status", "success")
	a.GetJSON("/admin/exports").AssertOK().AssertJSONPath("data.total", 0)
	a.Get(fmt.Sprintf("/admin/exports/%d/download", id)).AssertStatus(404)
}

func TestExportDeliveryAuthorizationAndExpiry(t *testing.T) {
	c := inboxApp(t)
	a, id := transferAdmin(t, c)
	b, _ := signedIn(t, c, "Bob")
	pushed := queuetest.New(c)
	rows := make([]models.AdminPosition, services.SyncExportRows+1)
	for i := range rows {
		rows[i] = models.AdminPosition{Code: fmt.Sprintf("id-%d", i), Name: "岗位", Status: 1}
	}
	if err := model.InsertMany(c.Context(), rows); err != nil {
		t.Fatal(err)
	}
	taskID := transferID(a.PostJSON("/admin/positions/exports", payload{"format": "csv"}))
	pushed.AssertPushedTimes[jobs.ProcessTransfer](1)
	path := fmt.Sprintf("/admin/exports/%d/download", taskID)
	status := fmt.Sprintf("/admin/transfers/%d", taskID)
	a.Get(path).AssertStatus(409)
	b.Get(path).AssertStatus(404)
	job := jobs.ProcessTransfer{ID: taskID}
	for range 2 {
		if err := job.Handle(c.Context()); err != nil {
			t.Fatal(err)
		}
	}
	c.AssertDatabaseCount("admin_notifications", 1)
	res := a.Get(path).AssertOK()
	if len(strings.Split(strings.TrimSpace(res.Body), "\n")) != len(rows)+1 {
		t.Fatal("incomplete export")
	}
	a.GetJSON(status).AssertOK().AssertJSONPath("data.progress", 100).AssertJSONMissingPath("data.path")
	setSuper(t, c.Context(), id, false)
	a.Get(path).AssertStatus(403)
	setSuper(t, c.Context(), id, true)
	c.Travel(8 * 24 * time.Hour)
	if err := services.ExpireTransfers(c.Context()); err != nil {
		t.Fatal(err)
	}
	a.Get(path).AssertStatus(410)
}

func TestTransferCancelFailureRetryAndReauthorization(t *testing.T) {
	c := inboxApp(t)
	a, id := transferAdmin(t, c)
	pushed := queuetest.New(c)
	create := func() int64 {
		return transferID(a.PostJSON("/admin/positions/exports", payload{"format": "xlsx", "async": true}))
	}
	cancelled := create()
	a.PostJSON(fmt.Sprintf("/admin/transfers/%d/cancel", cancelled), payload{}).AssertOK()
	if err := (jobs.ProcessTransfer{ID: cancelled}).Handle(c.Context()); err != nil {
		t.Fatal(err)
	}
	c.AssertDatabaseCount("admin_notifications", 0)
	retry := create()
	job := jobs.ProcessTransfer{ID: retry}
	setSuper(t, c.Context(), id, false)
	if err := job.Handle(c.Context()); err == nil {
		t.Fatal("worker ignored revoked role")
	}
	if err := job.Failed(c.Context(), errors.New("secret storage error")); err != nil {
		t.Fatal(err)
	}
	setSuper(t, c.Context(), id, true)
	a.GetJSON("/admin/exports?status=failed").AssertOK().AssertJSONPath("data.total", 1).AssertDontSee("secret storage error")
	a.PostJSON(fmt.Sprintf("/admin/transfers/%d/retry", retry), payload{}).AssertStatus(202)
	pushed.AssertPushedTimes[jobs.ProcessTransfer](3)
	if err := job.Handle(c.Context()); err != nil {
		t.Fatal(err)
	}
	a.Get(fmt.Sprintf("/admin/exports/%d/download", retry)).AssertOK()
}

func TestSheetRefusesSilentTruncation(t *testing.T) {
	content := strings.Repeat("🌸", 16384)
	emit := func(write func([]string) error) error { return write([]string{content}) }
	if path, err := services.MakeSheet("xlsx", []string{"正文"}, emit); err == nil {
		_ = os.Remove(path)
		t.Fatal("XLSX export accepted an oversized cell")
	}
	path, err := services.MakeSheet("csv", []string{"正文"}, emit)
	if err != nil {
		t.Fatal(err)
	}
	defer os.Remove(path)
	b, err := os.ReadFile(path)
	if err != nil || !bytes.Contains(b, []byte(content)) {
		t.Fatal("CSV fallback lost text", err)
	}
}
