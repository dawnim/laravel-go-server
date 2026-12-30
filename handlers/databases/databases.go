package databases

import (
	"context"
	"slices"

	"go.laravel.com/db"
	"go.laravel.com/schema"
	"go.laravel.com/web"

	"github.com/dawnim/laravel-go-server/handlers"
)

func Index(r *web.Request) *web.Response {
	tables, err := schema.Tables(r)
	if err != nil {
		return web.Fail(err)
	}
	names := make([]string, 0, len(tables))
	for _, t := range tables {
		names = append(names, t.Name)
	}
	slices.Sort(names)
	stats, err := tableStats(r, "")
	return handlers.Result(map[string]any{"dialect": db.From(r).Dialect().String(), "tables": names, "stats": stats}, err)
}

func Show(r *web.Request) *web.Response {
	table := r.PathValue("table")
	exists, err := schema.HasTable(r, table)
	if err != nil {
		return web.Fail(err)
	}
	if !exists {
		return web.Abort(404)
	}
	columns, err := schema.Columns(r, table)
	if err != nil {
		return web.Fail(err)
	}
	indexes, err := schema.Indexes(r, table)
	if err != nil {
		return web.Fail(err)
	}
	keys, err := schema.ForeignKeys(r, table)
	if err != nil {
		return web.Fail(err)
	}
	result := map[string]any{"columns": columns, "indexes": indexes, "foreign_keys": keys}
	stats, err := tableStats(r, table)
	if err != nil {
		return web.Fail(err)
	}
	if len(stats) > 0 {
		result["stats"] = stats[0]
	}
	return handlers.OK(result)
}

type statistics struct {
	TableName      string `json:"name"`
	TableComment   string `json:"comment,omitzero"`
	Engine         string `json:"engine,omitzero"`
	TableCollation string `json:"collation,omitzero"`
	EstimatedRows  *int64 `json:"estimated_rows,omitzero"`
	DataBytes      *int64 `json:"data_bytes,omitzero"`
	IndexBytes     *int64 `json:"index_bytes,omitzero"`
	CreatedAt      *int64 `json:"created_at,omitzero"`
	UpdatedAt      *int64 `json:"updated_at,omitzero"`
}

// Use only catalog estimates. SQLite has no equivalent per-table statistics.
func tableStats(ctx context.Context, table string) ([]statistics, error) {
	var query, filter string
	switch db.From(ctx).Dialect() {
	case db.MariaDB, db.MySQL:
		query = `SELECT table_name AS table_name, table_comment AS table_comment, engine AS engine, table_collation AS table_collation,
			table_rows AS estimated_rows, data_length AS data_bytes, index_length AS index_bytes,
			CAST(UNIX_TIMESTAMP(create_time) AS SIGNED) AS created_at,
			CAST(UNIX_TIMESTAMP(update_time) AS SIGNED) AS updated_at
			FROM information_schema.tables WHERE table_schema = DATABASE() AND table_type = 'BASE TABLE'`
		filter = " AND table_name = ?"
	case db.Postgres:
		query = `SELECT c.relname AS table_name, COALESCE(obj_description(c.oid, 'pg_class'), '') AS table_comment,
			CASE WHEN c.reltuples >= 0 THEN c.reltuples::bigint END AS estimated_rows,
			CASE WHEN c.relkind = 'r' THEN pg_table_size(c.oid) END AS data_bytes,
			CASE WHEN c.relkind = 'r' THEN pg_indexes_size(c.oid) END AS index_bytes
			FROM pg_catalog.pg_class c WHERE pg_table_is_visible(c.oid) AND c.relkind IN ('r', 'p') AND c.relnamespace = current_schema()::regnamespace`
		filter = " AND c.relname = ?"
	default:
		return nil, nil
	}
	if table != "" {
		return db.Select[statistics](ctx, query+filter, table)
	}
	return db.Select[statistics](ctx, query)
}
