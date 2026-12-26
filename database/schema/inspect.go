package schema

import (
	"context"
	"errors"
	"strings"

	"go.laravel.com/db"
	"go.laravel.com/schema"
)

type Constraint struct {
	Name       string `json:"name"`
	Expression string `json:"expression"`
}

type Table struct {
	Comments    []string            `json:"comments,omitempty"`
	Constraints map[string]string   `json:"constraints,omitempty"`
	Comment     string              `json:"comment,omitzero"`
	Columns     []db.ColumnInfo     `json:"columns"`
	Indexes     []db.IndexInfo      `json:"indexes"`
	ForeignKeys []db.ForeignKeyInfo `json:"foreign_keys,omitempty"`
	Checks      []Constraint        `json:"checks,omitempty"`
	Create      string              `json:"create,omitzero"`
	IndexSQL    map[string]string   `json:"index_sql,omitempty"`
}

func Inspect(ctx context.Context) (Snapshot, error) {
	tables, err := schema.Tables(ctx)
	if err != nil {
		return Snapshot{}, err
	}

	snapshot := Snapshot{Version: 1, Dialect: db.From(ctx).Dialect().String(), Tables: map[string]Table{}}
	for _, table := range tables {
		if table.Name == "migrations" {
			snapshot.Migrations, err = db.Table("migrations").OrderBy("migration").Pluck[string](ctx, "migration")
			if err != nil {
				return Snapshot{}, err
			}
			continue
		}
		if _, exists := snapshot.Tables[table.Name]; exists {
			return Snapshot{}, errors.New("不同 schema 存在同名表，请限定当前连接的搜索路径")
		}
		info, err := inspectTable(ctx, table)
		if err != nil {
			return Snapshot{}, err
		}
		snapshot.Tables[table.Name] = info
	}

	return snapshot, nil
}

func inspectTable(ctx context.Context, table db.TableInfo) (Table, error) {
	var info Table
	name := table.Name
	columns, err := schema.Columns(ctx, name)
	if err != nil {
		return Table{}, err
	}
	info.Columns = columns
	info.Indexes, err = schema.Indexes(ctx, name)
	if err != nil {
		return Table{}, err
	}
	info.ForeignKeys, err = schema.ForeignKeys(ctx, name)
	if err != nil {
		return Table{}, err
	}
	for i, key := range info.ForeignKeys {
		if key.ForeignSchema == table.Schema {
			info.ForeignKeys[i].ForeignSchema = ""
		}
	}

	dialect := db.From(ctx).Dialect()
	switch dialect {
	case db.MySQL, db.MariaDB:
		row := db.From(ctx).QueryRowContext(ctx, "SHOW CREATE TABLE "+dialect.Quote(name))
		var original string
		if err := row.Scan(&original, &info.Create); err != nil {
			return Table{}, err
		}
		info.Comment, err = db.SelectOne[string](ctx, "SELECT table_comment FROM information_schema.tables WHERE table_schema=database() AND table_name=?", name)
		if err != nil {
			return Table{}, err
		}
		query := "SELECT constraint_name AS name, check_clause AS expression FROM information_schema.check_constraints WHERE constraint_schema=database() AND table_name=? ORDER BY constraint_name"
		if dialect == db.MySQL {
			query = "SELECT c.constraint_name AS name,check_clause AS expression FROM information_schema.check_constraints c JOIN information_schema.table_constraints t USING (constraint_schema,constraint_name) WHERE t.constraint_schema=database() AND t.table_name=? ORDER BY c.constraint_name"
		}
		info.Checks, err = db.Select[Constraint](ctx, query, name)
	case db.SQLite:
		info.Create, err = db.SelectOne[string](ctx, "SELECT sql FROM sqlite_schema WHERE type='table' AND name=?", name)
		if err != nil {
			return Table{}, err
		}
		type index struct{ Name, SQL string }
		indexes, err := db.Select[index](ctx, "SELECT name,sql FROM sqlite_schema WHERE type='index' AND tbl_name=? AND sql IS NOT NULL", name)
		if err != nil {
			return Table{}, err
		}
		info.IndexSQL = map[string]string{}
		for _, index := range indexes {
			info.IndexSQL[index.Name] = index.SQL
		}
	case db.Postgres:
		err = info.postgres(ctx, name)
	default:
		return Table{}, errors.New("不支持该数据库方言")
	}

	return info, err
}

func (t Table) clause(prefix string) string {
	for line := range strings.SplitSeq(t.Create, "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, prefix) {
			return strings.TrimSuffix(line, ",")
		}
	}

	return ""
}
