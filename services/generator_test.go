package services_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	laravel "go.laravel.com"
	"go.laravel.com/db"
	"go.laravel.com/db/sqlite"
	"go.laravel.com/laraveltest"
	"go.laravel.com/model"
	"go.laravel.com/schema"

	admin "github.com/dawnim/laravel-go-server"
	"github.com/dawnim/laravel-go-server/models"
	"github.com/dawnim/laravel-go-server/routes"
	"github.com/dawnim/laravel-go-server/services"
)

func generatorApp(t *testing.T) (*laraveltest.Client, func(string, string)) {
	t.Helper()
	client := laraveltest.New(t, laravel.Options{Drivers: []db.Driver{sqlite.Driver}}, laraveltest.Env(map[string]string{"APP_ENV": "testing", "DATABASE_URL": "sqlite::memory:"}))
	return client, generatorHost(t)
}

func generatorHost(t *testing.T) func(string, string) {
	t.Helper()
	t.Chdir(t.TempDir())
	write := func(path, content string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0644); err != nil {
			t.Fatal(err)
		}
	}
	write("go.mod", "module example.org/shop\n")
	write("routes/admin.go", `package routes

import adminroutes "github.com/dawnim/laravel-go-server/routes"

// Custom registration
var Resources = []adminroutes.Resource{
	{Name: "orders"}, // keep
}

func Admin() {}
`)
	write("database/migrations/migrations.go", "package migrations\nvar All=[]db.Migration{}\n")
	return write
}

func TestGeneratorRespectsProjectAndHandEdits(t *testing.T) {
	client, write := generatorApp(t)
	ctx := client.Context()
	def := services.Definition{Table: "blog_posts", Title: "示例</script>", New: true, Fields: []services.Field{{Name: "title", Label: "标题", Type: "text", Required: true, List: true, Search: true}, {Name: "price", Type: "decimal", Label: "价格"}}}
	files, err := services.Generate(ctx, def)
	if err != nil {
		t.Fatal(err)
	}
	if len(files) != 7 || files[0].Path != "models/blog_post.go" || !strings.Contains(files[1].Code, "example.org/shop/models") || strings.Count(files[2].Code, "</script>") != 1 {
		t.Fatal("unexpected output")
	}
	if files[2].Path != "admin/src/views/blog_posts.vue" {
		t.Fatalf("unexpected admin page path: %s", files[2].Path)
	}
	if _, err := os.Stat(files[0].Path); !os.IsNotExist(err) {
		t.Fatal("preview created source files")
	}
	if err := services.WriteSources(files); err != nil {
		t.Fatal(err)
	}
	if exists, err := schema.HasTable(ctx, def.Table); err != nil || exists {
		t.Fatalf("generation changed the database: %v", err)
	}
	entries, _ := os.ReadFile("routes/admin.go")
	for _, want := range []string{`"example.org/shop/models"`, `"example.org/shop/handlers/blogposts"`, "Custom registration", `{Name: "orders"}, // keep`, `Name: "blog_posts"`, "blogposts.Store", "func Admin()"} {
		if strings.Count(string(entries), want) != 1 {
			t.Fatalf("expected one %q in %s", want, entries)
		}
	}
	if _, err := os.Stat("routes/blog_posts.go"); !os.IsNotExist(err) {
		t.Fatal("generated a separate route file")
	}
	if err := schema.Create(ctx, "blog_posts", func(b *schema.Blueprint) {
		b.ID()
		b.String("title")
		b.Decimal("price", 18, 4)
		b.BigInteger("created_at")
		b.BigInteger("updated_at")
	}); err != nil {
		t.Fatal(err)
	}
	write(files[1].Path, "// hand written")
	live, err := services.Describe(ctx, def.Table)
	if err != nil {
		t.Fatal(err)
	}
	live.Mode, live.Title = "full", def.Title
	next, err := services.Generate(ctx, live)
	if err != nil {
		t.Fatal(err)
	}
	if next[1].State != "conflict" || !strings.Contains(next[1].Diff, "-// hand written") || !strings.Contains(next[2].Code, "DataTable") || next[len(next)-1].State != "same" {
		t.Fatal("lost conflict or duplicate registration")
	}
	if services.WriteSources(next) == nil {
		t.Fatal("overwrote source")
	}
	for _, name := range []string{"../outside", "users", "admin_sessions", "for", "access_tokens"} {
		def.Table = name
		if _, err := services.Generate(ctx, def); err == nil {
			t.Fatalf("accepted %q", name)
		}
	}
}

func TestGeneratorRouteRegistration(t *testing.T) {
	write := generatorHost(t)
	c := laraveltest.New(t, laravel.Options{Packages: []laravel.Package{admin.New()}, Drivers: []db.Driver{sqlite.Driver}},
		laraveltest.Env(map[string]string{"APP_ENV": "testing", "DATABASE_URL": "sqlite::memory:"}))
	d := services.Definition{Table: "products", ParentKey: "admin.system", Title: "商品", New: true, Fields: []services.Field{{Name: "name", Label: "名称", Type: "text"}}}
	preview := func() []services.Source {
		t.Helper()
		files, err := services.Generate(c.Context(), d)
		if err != nil {
			t.Fatal(err)
		}
		return files
	}
	// Code-defined parents are available before the first migration.
	files := preview()
	registry := files[len(files)-1]
	write(registry.Path, registry.Code)
	d.Table = "brands"
	files = preview()
	updated := files[len(files)-1]
	for _, want := range []string{`"example.org/shop/models"`, "products.Index", "brands.Index", "// keep"} {
		if strings.Count(updated.Code, want) != 1 {
			t.Fatalf("expected one %q in %s", want, updated.Code)
		}
	}
	write(registry.Path, strings.Replace(updated.Code, "products.Store", "products.CustomStore", 1))
	d.Table = "products"
	files = preview()
	if f := files[len(files)-1]; f.State != "conflict" || !strings.Contains(f.Diff, "CustomStore") || services.WriteSources(files) == nil {
		t.Fatal("overwrote a custom handler")
	}
	d.ParentKey = "admin.roles"
	if _, err := services.Generate(c.Context(), d); err == nil {
		t.Fatal("accepted a page as the parent directory")
	}
}

func TestGeneratorTransfers(t *testing.T) {
	client, _ := generatorApp(t)
	def := services.Definition{Table: "products", Title: "商品", New: true, Fields: []services.Field{
		{Name: "name", Type: "text", Label: "商品名称", Search: true, Required: true, List: true},
		{Name: "owner_id", Type: "number", Label: "归属人", List: true},
		{Name: "internal_note", Type: "text", Label: "内部备注", Readonly: true},
		{Name: "enabled", Type: "boolean", Label: "已上架"},
		{Name: "status", Type: "number", Label: "状态"},
	}}
	render := func() map[string]string {
		t.Helper()
		files, err := services.Generate(client.Context(), def)
		if err != nil {
			t.Fatal(err)
		}
		out := map[string]string{}
		for _, f := range files {
			out[f.Path] = f.Code
		}
		return out
	}
	const sheet = "handlers/products/transfers.go"
	if files := render(); files[sheet] != "" || strings.Contains(files["routes/admin.go"], "Transfer") || strings.Contains(files["admin/src/views/products.vue"], "TransferActions") {
		t.Fatal("generated transfers without opt-in")
	}
	def.Transfers = true
	for _, mode := range []string{"simple", "full"} {
		def.Mode = mode
		files := render()
		for path, want := range map[string][]string{
			sheet:                            {`services.AllowTransfer("app.products")`, `[]string{"商品名称", "已上架", "状态"}`, "handlers.Filter(", "SearchColumns...", "f.apply(", "item.Creating(ctx)", "strconv.ParseBool(cols[1])", "strconv.ParseInt(cols[2]"},
			"handlers/products/products.go":  {`SearchColumns = []string{"name"}`, "f.apply("},
			"routes/admin.go":                {"&products.Transfers"},
			"admin/src/views/products.vue":   {"<TransferActions", `:filters="filters"`, `can('import')`, `can('export')`},
			"tests/feature/products_test.go": {`"/admin/products"`, "/import-template", "/imports", "/exports"},
		} {
			for _, v := range want {
				if !strings.Contains(files[path], v) {
					t.Fatalf("%s: missing %q in %s:\n%s", mode, v, path, files[path])
				}
			}
		}
		if strings.Contains(files[sheet], "OwnerID") || strings.Contains(files[sheet], "InternalNote") {
			t.Fatal("exported protected fields")
		}
	}
	def.Fields = def.Fields[:1]
	if code := render()[sheet]; strings.Contains(code, "strconv") || strings.Contains(code, "filters.Status") {
		t.Fatal("unnecessary imports or status filters")
	}
}

func TestGeneratorPageDirectoryAndStatus(t *testing.T) {
	for field, typ := range map[string]string{"status": "TinyInteger", "sort": "Integer", "created_at": "BigInteger", "user_id": "BigInteger"} {
		if got := (services.Field{Name: field, Type: "number"}).Column(); got != typ {
			t.Errorf("column %s: got %s, want %s", field, got, typ)
		}
	}
	c, write := generatorApp(t)
	d := services.Definition{Table: "products", Directory: "shop/sale", Mode: "full", Title: "商品", New: true, Fields: []services.Field{
		{Name: "status", Label: "状态", Type: "number", List: true},
	}}
	files, err := services.Generate(c.Context(), d)
	if err != nil {
		t.Fatal(err)
	}
	if files[2].Path != "admin/src/views/shop/sale/products.vue" || !strings.Contains(files[len(files)-1].Code, `"shop/sale"`) || !strings.Contains(files[2].Code, `<StatusSwitch v-model="form.status"`) || !strings.Contains(files[2].Code, `setStatus(row.id, value)`) {
		t.Fatalf("incorrect page %s %s %s", files[2].Path, files[len(files)-1].Code, files[2].Code)
	}
	menu := routes.Resource{Name: d.Table, Directory: d.Directory}.Menu()
	if menu.Path != "/shop/sale/products" || menu.Key != "app.products" {
		t.Fatal(menu)
	}
	write("routes/admin.go", `package routes
var Resources=[]adminroutes.Resource{{Name:"other"}}
`)
	if services.WriteSources(files) == nil {
		t.Fatal("overwrote changed registry")
	}
	if _, err := os.Stat(files[0].Path); !os.IsNotExist(err) {
		t.Fatal("partly applied a stale generation plan")
	}
	for _, dir := range []string{"../escape", "/tmp", "shop/../admin", "x//y", `a\b`, "./x", "x/"} {
		d.Directory = dir
		if _, err := services.Generate(c.Context(), d); err == nil {
			t.Fatalf("accepted directory %s", dir)
		}
	}
}

func TestGeneratorCannotLeaveHost(t *testing.T) {
	c, _ := generatorApp(t)
	d := services.Definition{Table: "products", Title: "商品", New: true, Fields: []services.Field{{Name: "name", Label: "名称", Type: "text"}}}
	files, err := services.Generate(c.Context(), d)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(t.TempDir(), "models"); err != nil {
		t.Fatal(err)
	}
	if _, err := services.Generate(c.Context(), d); err == nil {
		t.Fatal("preview followed external symlink")
	}
	if err := services.WriteSources(files); err == nil {
		t.Fatal("write followed external symlink")
	}
	if err := services.WriteSources([]services.Source{{State: "create", Path: "../outside"}}); err == nil {
		t.Fatal("accepted nonlocal path")
	}
}

func TestGeneratorWebWrite(t *testing.T) {
	generatorHost(t)
	c := laraveltest.New(t, laravel.Options{Packages: []laravel.Package{admin.New()}, Drivers: []db.Driver{sqlite.Driver}},
		laraveltest.Env(map[string]string{"APP_ENV": "local", "DATABASE_URL": "sqlite::memory:", "CACHE_STORE": "memory", "SESSION_DRIVER": "memory", "QUEUE_CONNECTION": "sync", "BROADCAST_CONNECTION": "discard", "FILESYSTEM_DISK": "local"}), laraveltest.RefreshDatabase)
	d := services.Definition{Table: "products", Directory: "shop", Title: "商品", New: true, Fields: []services.Field{{Name: "name", Label: "名称", Type: "text"}}}
	const endpoint = "/admin/generator/write"
	c.PostJSON(endpoint, d).AssertStatus(401)
	a, id := signedIn(t, c, "Writer")
	role := models.AdminRole{Name: "生成", Code: "code", Scope: "self", Status: 1, Permissions: db.NewJSON([]string{"admin.generator.index", "admin.generator.write"}), DepartmentIDs: db.NewJSON([]int64{})}
	if err := model.Create(c.Context(), &role); err != nil {
		t.Fatal(err)
	}
	user := model.Query[models.AdminUser]().WhereEq("id", id)
	if _, err := user.Update(c.Context(), db.Values{"role_ids": db.NewJSON([]int64{role.ID})}); err != nil {
		t.Fatal(err)
	}
	const page = "admin/src/views/shop/products.vue"
	a.PostJSON("/admin/generator", d).AssertOK().AssertJSONPath("data.2.path", page)
	a.PostJSON("/admin/generator?download=1", d).AssertOK()
	a.PostJSON(endpoint, d).AssertStatus(403)
	if _, err := os.Stat(page); !os.IsNotExist(err) {
		t.Fatal("not a preview")
	}
	if _, err := user.Update(c.Context(), db.Values{"super_admin": true}); err != nil {
		t.Fatal(err)
	}
	a.PostJSON(endpoint, d).AssertOK().AssertJSONPath("data.files.2", page)
	if src, err := os.ReadFile(page); err != nil || !strings.Contains(string(src), "CrudPage") {
		t.Fatal(err, string(src))
	}
	c.AssertDatabaseHas("admin_operation_logs", db.Values{"resource": "generator", "action": "write"})
	if found, err := schema.HasTable(c.Context(), d.Table); err != nil || found {
		t.Fatalf("web write must leave migrations pending: %v", err)
	}
}
