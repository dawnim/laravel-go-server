package commands

import (
	"context"
	neturl "net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	laravel "go.laravel.com"
	"go.laravel.com/config"
	"go.laravel.com/db"
	"go.laravel.com/db/mysql"
	"go.laravel.com/db/postgres"
	"go.laravel.com/db/sqlite"
	"go.laravel.com/laraveltest"
	"go.laravel.com/schema"

	"github.com/dawnim/laravel-go-server/database/migrations"
)

type schemaPackage struct {
	options func() laravel.Options
}

func (p schemaPackage) Register(r *laravel.Registrar) error {
	r.Migrations(migrations.All...)
	RegisterSchema(r, p.options)

	return nil
}

func TestSchemaRepairsHostAndPackageWithoutChangingMigrationHistory(t *testing.T) {
	base := t.TempDir()
	url := "sqlite::memory:"
	if testURL := os.Getenv("ADMIN_SCHEMA_TEST_URL"); testURL != "" {
		u, err := neturl.Parse(testURL)
		if err != nil || u.Hostname() != "127.0.0.1" || !strings.HasPrefix(u.Path, "/schema_test_") {
			t.Fatal("dedicated localhost schema_test_* database required")
		}
		url = testURL
	}
	opts := laravel.Options{
		Env: config.NewEnv(map[string]string{
			"APP_BASE_PATH": base, "APP_ENV": "testing", "DATABASE_URL": url, "ADMIN_SCHEMA_KEEP": "partner_events",
		}),
		Drivers: []db.Driver{sqlite.Driver, mysql.Driver, postgres.Driver},
		// Emulate a binary that embedded the previous version before snapshot ran.
		Schema: fstest.MapFS{"default-sqlite.json": {Data: []byte("{}")}},
		Migrations: []db.Migration{{Name: "2026_01_01_000000_create_orders", Run: func(ctx context.Context) error {
			return schema.Create(ctx, "orders", func(table *schema.Blueprint) {
				table.ID()
				table.String("reference")
				table.String("note").Nullable().Comment("备注")
				table.Index("reference").Name("orders_reference")
			})
		}}},
	}
	opts.Packages = []laravel.Package{schemaPackage{options: func() laravel.Options { return opts }}}
	client := laraveltest.New(t, opts)
	ctx := client.Context()
	if prior, err := schema.Tables(ctx); err != nil || len(prior) > 0 {
		t.Fatalf("expected a dedicated empty database, got %+v %v", prior, err)
	}

	client.Command("admin:schema check --strict").AssertFailed()
	client.Command("admin:schema snapshot").AssertSuccessful()
	if objects, err := schema.Tables(ctx); err != nil || len(objects) > 0 {
		t.Fatalf("snapshot wrote to live connection: %+v %v", objects, err)
	}
	client.Command("migrate --force").AssertSuccessful()
	client.Command("admin:schema check --strict --json").AssertSuccessful().AssertOutputContains(`"count":0`)
	if err := db.Table("migrations").Insert(ctx, db.Values{"migration": "unknown_version", "batch": 1}); err != nil {
		t.Fatal(err)
	}
	client.Command("admin:schema check --strict").AssertExitCode(3).AssertOutputContains("migrations")
	if _, err := db.Table("migrations").WhereEq("migration", "unknown_version").Delete(ctx); err != nil {
		t.Fatal(err)
	}
	before, err := db.Table("migrations").Count(ctx)
	if err != nil {
		t.Fatal(err)
	}

	if err := db.Table("orders").Insert(ctx, db.Values{"reference": "live"}); err != nil {
		t.Fatal(err)
	}
	if err := schema.Create(ctx, "partner_events", func(b *schema.Blueprint) { b.ID() }); err != nil {
		t.Fatal(err)
	}
	if err := schema.Alter(ctx, "orders", func(b *schema.Blueprint) { b.DropIndex("orders_reference") }); err != nil {
		t.Fatal(err)
	}
	if err := schema.Alter(ctx, "orders", func(b *schema.Blueprint) { b.DropColumn("note") }); err != nil {
		t.Fatal(err)
	}
	if err := schema.Drop(ctx, "admin_roles"); err != nil {
		t.Fatal(err)
	}

	client.Command("admin:schema check --json --strict").AssertExitCode(3).AssertOutputContains("orders.note").AssertOutputContains("admin_roles").AssertOutputContains("orders_reference").AssertOutputMissing("partner_events")
	if found, err := schema.HasTable(ctx, "admin_roles"); found || err != nil {
		t.Fatalf("check changed live state: %v", err)
	}
	client.Command("admin:schema sync --tables=orders --json").AssertSuccessful().AssertOutputContains(`"count":0`)
	if found, _ := schema.HasTable(ctx, "admin_roles"); found {
		t.Fatal("table filter was ignored")
	}
	client.Command("admin:schema sync --json").AssertSuccessful().AssertOutputContains(`"count":0`)
	client.Command("admin:schema check --strict").AssertSuccessful()
	after, err := db.Table("migrations").Count(ctx)
	if err != nil || before != after {
		t.Fatalf("history %d→%d: %v", before, after, err)
	}
	client.AssertDatabaseHas("orders", db.Values{"reference": "live"})
	if found, _ := schema.HasTable(ctx, "partner_events"); !found {
		t.Fatal("preserved table was removed")
	}

	if err := schema.Create(ctx, "unregistered", func(b *schema.Blueprint) { b.ID() }); err != nil {
		t.Fatal(err)
	}
	client.Command("admin:schema sync").AssertExitCode(3).AssertOutputContains("[destructive] drop_table unregistered")
	if found, _ := schema.HasTable(ctx, "unregistered"); !found {
		t.Fatal("destructive change ran without an explicit migration")
	}

	if err := schema.Alter(ctx, "orders", func(b *schema.Blueprint) { b.String("old_code").Nullable(); b.Index("old_code").Name("orders_old") }); err != nil {
		t.Fatal(err)
	}
	exec := func(statement string) {
		t.Helper()
		if _, err := db.Exec(ctx, statement); err != nil {
			t.Fatal(err)
		}
	}
	switch db.From(ctx).Dialect() {
	case db.MySQL, db.MariaDB:
		exec("ALTER TABLE orders MODIFY COLUMN note VARCHAR(50) NULL COMMENT '旧备注', COMMENT='错误的表注释'")
		exec("ALTER TABLE orders ADD CONSTRAINT old_check CHECK (char_length(reference)>0)")
	case db.Postgres:
		exec("ALTER TABLE orders ALTER COLUMN note TYPE varchar(50)")
		exec("COMMENT ON TABLE orders IS '旧备注'")
		exec("ALTER TABLE orders ADD CONSTRAINT old_check CHECK (char_length(reference)>0)")
	}
	client.Command("admin:schema check --json --strict").AssertExitCode(3).AssertOutputContains("orders.old_code").AssertOutputContains("orders.orders_old").AssertOutputContains("DROP TABLE")
	client.Command("admin:schema sync --prune --tables=orders --json").AssertSuccessful().AssertOutputContains(`"count":0`)
	if found, _ := schema.HasTable(ctx, "unregistered"); !found {
		t.Fatal("prune ignored its table filter")
	}
	client.Command("admin:schema sync --force --json").AssertExitCode(3)
	if found, _ := schema.HasTable(ctx, "unregistered"); !found {
		t.Fatal("force alone allowed removal")
	}
	client.Command("admin:schema sync --prune --json").AssertSuccessful().AssertOutputContains(`"count":0`)
	if found, _ := schema.HasTable(ctx, "unregistered"); found {
		t.Fatal("prune did not remove obsolete table")
	}
	if found, _ := schema.HasTable(ctx, "partner_events"); !found {
		t.Fatal("prune removed preserved table")
	}
	client.AssertDatabaseHas("orders", db.Values{"reference": "live"})
	client.Command("admin:schema check --strict").AssertSuccessful()
	file := filepath.Join(base, "database", "schema", "default-"+db.From(ctx).Dialect().String()+".json")
	if err := os.WriteFile(file, []byte("{}"), 0600); err != nil {
		t.Fatal(err)
	}
	client.Command("admin:schema sync --force --prune").AssertFailed()
}
