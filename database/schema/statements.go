package schema

import (
	"maps"
	"slices"
	"strings"

	"go.laravel.com/db"
)

func literal(s string) string { return "'" + strings.ReplaceAll(s, "'", "''") + "'" }

func tableComment(d db.Dialect, name, comment string) string {
	switch d {
	case db.Postgres:
		return "COMMENT ON TABLE " + d.Quote(name) + " IS " + literal(comment)
	case db.MySQL, db.MariaDB:
		if !strings.Contains(comment, "\\") {
			return "ALTER TABLE " + d.Quote(name) + " COMMENT=" + literal(comment)
		}
	}
	return ""
}

func (t Table) createTable() []string {
	if t.Create == "" || len(t.ForeignKeys) > 0 {
		return nil
	}
	ddl := []string{t.Create}
	for _, name := range slices.Sorted(maps.Keys(t.IndexSQL)) {
		ddl = append(ddl, t.IndexSQL[name])
	}
	return append(ddl, t.Comments...)
}

func (t Table) statements(d db.Dialect, table string, item Change) []string {
	alter := "ALTER TABLE " + d.Quote(table) + " "
	var sql string
	switch item.Action {
	case "add_column", "alter_column":
		col := item.Target.(db.ColumnInfo)
		if item.Action == "add_column" {
			if col.AutoIncrement || !col.Nullable && col.Default == nil {
				return nil
			}
			for _, fk := range t.ForeignKeys {
				if slices.Contains(fk.Columns, col.Name) {
					return nil
				}
			}
		}
		switch d {
		case db.MySQL, db.MariaDB:
			clause := t.clause(d.Quote(col.Name) + " ")
			if clause == "" {
				return nil
			}
			sql = alter + "ADD COLUMN " + clause
			if item.Action == "alter_column" {
				sql = alter + "MODIFY COLUMN " + clause
			}
		case db.Postgres:
			return postgresColumn(table, col, item.Current)
		case db.SQLite:
			ddl := strings.ToUpper(t.Create)
			if item.Action == "alter_column" || strings.Contains(ddl, "CHECK") || strings.Contains(ddl, "GENERATED") || strings.Contains(ddl, "COLLATE") {
				return nil
			}
			sql = alter + "ADD COLUMN " + columnSQL(d, col)
		}
	case "drop_column":
		col := item.Current.(db.ColumnInfo)
		if col.AutoIncrement {
			return nil
		}
		sql = alter + "DROP COLUMN " + d.Quote(col.Name)
	case "add_index", "alter_index", "drop_index":
		return t.indexStatements(d, table, item)
	case "add_foreign_key", "drop_foreign_key", "alter_foreign_key", "add_check", "drop_check", "alter_check":
		return t.constraintStatements(d, table, item)
	}
	if sql == "" {
		return nil
	}
	return []string{sql}
}

func columnSQL(d db.Dialect, col db.ColumnInfo) string {
	definition := d.Quote(col.Name) + " " + col.Type
	if !col.Nullable {
		definition += " NOT NULL"
	}
	if col.Default != nil {
		definition += " DEFAULT " + *col.Default
	}
	return definition
}

func (t Table) indexStatements(d db.Dialect, table string, item Change) []string {
	before, drop := item.Current.(db.IndexInfo)
	after, add := item.Target.(db.IndexInfo)
	if drop && before.Primary || add && after.Primary {
		return nil
	}
	alter := "ALTER TABLE " + d.Quote(table) + " "
	var remove, create string
	if drop {
		if strings.HasPrefix(before.Name, "sqlite_autoindex_") {
			return nil
		}
		remove = "DROP INDEX " + d.Quote(before.Name)
	}
	if add {
		if d == db.MySQL || d == db.MariaDB {
			for _, prefix := range []string{"KEY ", "UNIQUE KEY ", "FULLTEXT KEY ", "SPATIAL KEY "} {
				if clause := t.clause(prefix + d.Quote(after.Name) + " "); clause != "" {
					create = "ADD " + clause
					break
				}
			}
		} else {
			create = t.IndexSQL[after.Name]
		}
		if create == "" {
			return nil
		}
	}
	parts := []string{}
	if remove != "" {
		parts = append(parts, remove)
	}
	if create != "" {
		parts = append(parts, create)
	}
	if d == db.MySQL || d == db.MariaDB {
		return []string{alter + strings.Join(parts, ", ")}
	}
	return parts
}

func (t Table) constraintStatements(d db.Dialect, table string, item Change) []string {
	if d == db.SQLite {
		return nil
	}
	var parts []string
	alter := "ALTER TABLE " + d.Quote(table) + " "
	switch existing := item.Current.(type) {
	case db.ForeignKeyInfo:
		prefix := "DROP FOREIGN KEY "
		if d == db.Postgres {
			prefix = "DROP CONSTRAINT "
		}
		parts = append(parts, prefix+d.Quote(existing.Name))
	case Constraint:
		prefix := "DROP CONSTRAINT "
		if d == db.MySQL {
			prefix = "DROP CHECK "
		}
		parts = append(parts, prefix+d.Quote(existing.Name))
	}
	switch desired := item.Target.(type) {
	case db.ForeignKeyInfo:
		clause := t.clause("CONSTRAINT " + d.Quote(desired.Name) + " FOREIGN KEY ")
		if d == db.Postgres {
			clause = t.Constraints[desired.Name]
		}
		if clause == "" {
			return nil
		}
		parts = append(parts, "ADD "+clause)
	case Constraint:
		clause := "CONSTRAINT " + d.Quote(desired.Name) + " CHECK (" + desired.Expression + ")"
		if d == db.Postgres {
			clause = t.Constraints[desired.Name]
		}
		if clause == "" {
			return nil
		}
		parts = append(parts, "ADD "+clause)
	}
	return []string{alter + strings.Join(parts, ", ")}
}
