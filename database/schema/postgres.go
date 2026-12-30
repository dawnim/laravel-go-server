package schema

import (
	"context"
	"strings"

	"go.laravel.com/db"
)

func (t *Table) postgres(ctx context.Context, table string) error {
	quote := db.Postgres.Quote
	name := quote(table)
	var err error
	t.Comment, err = db.SelectOne[string](ctx, "SELECT coalesce(obj_description(to_regclass(?), 'pg_class'),'')", name)
	if err != nil {
		return err
	}
	if t.Comment != "" {
		t.Comments = append(t.Comments, tableComment(db.Postgres, table, t.Comment))
	}
	type constraint struct{ Name, Kind, Expression string }
	constraints, err := db.Select[constraint](ctx, "SELECT conname AS name,contype AS kind,pg_get_constraintdef(oid) AS expression FROM pg_constraint WHERE conrelid=to_regclass(?) AND contype IN ('p','f','u','c') ORDER BY conname", name)
	if err != nil {
		return err
	}
	t.Constraints = map[string]string{}
	var definitions []string
	for _, col := range t.Columns {
		if col.AutoIncrement {
			switch col.Type {
			case "bigint":
				col.Type = "bigserial"
			case "integer":
				col.Type = "serial"
			default:
				return nil
			}
			col.Default = nil
		}
		definitions = append(definitions, columnSQL(db.Postgres, col))
		if col.Comment != "" {
			t.Comments = append(t.Comments, columnComment(name, col))
		}
	}
	for _, c := range constraints {
		clause := "CONSTRAINT " + quote(c.Name) + " " + c.Expression
		definitions = append(definitions, clause)
		t.Constraints[c.Name] = clause
		if c.Kind == "c" {
			t.Checks = append(t.Checks, Constraint{Name: c.Name, Expression: c.Expression})
		}
	}
	type index struct{ Name, SQL string }
	indexes, err := db.Select[index](ctx, "SELECT c.relname AS name,pg_get_indexdef(c.oid) AS sql FROM pg_index i JOIN pg_class c ON i.indexrelid=c.oid WHERE i.indrelid=to_regclass(?)", name)
	if err != nil {
		return err
	}
	t.IndexSQL = map[string]string{}
	for _, idx := range indexes {
		if t.Constraints[idx.Name] == "" {
			t.IndexSQL[idx.Name] = idx.SQL
		}
	}
	unsupported, err := db.SelectOne[bool](ctx, "SELECT c.relkind<>'r' OR c.relispartition OR EXISTS (SELECT 1 FROM pg_attribute a WHERE a.attrelid=c.oid AND (a.attgenerated<>'' OR a.attidentity<>'')) FROM pg_class c WHERE c.oid=to_regclass(?)", name)
	if err != nil || unsupported {
		return err
	}
	t.Create = "CREATE TABLE " + name + " (" + strings.Join(definitions, ", ") + ")"
	return nil
}

func columnComment(table string, c db.ColumnInfo) string {
	return "COMMENT ON COLUMN " + table + "." + db.Postgres.Quote(c.Name) + " IS " + literal(c.Comment)
}

func postgresColumn(table string, col db.ColumnInfo, before any) []string {
	name := db.Postgres.Quote(table)
	alter := "ALTER TABLE " + name + " "
	var statements []string
	prior, exists := before.(db.ColumnInfo)
	if !exists {
		statements = append(statements, alter+"ADD COLUMN "+columnSQL(db.Postgres, col))
	} else {
		if col.AutoIncrement || prior.AutoIncrement {
			return nil
		}
		prefix := alter + "ALTER COLUMN " + db.Postgres.Quote(col.Name) + " "
		if prior.Type != col.Type {
			statements = append(statements, prefix+"TYPE "+col.Type)
		}
		if prior.Nullable != col.Nullable {
			if col.Nullable {
				statements = append(statements, prefix+"DROP NOT NULL")
			} else {
				statements = append(statements, prefix+"SET NOT NULL")
			}
		}
		if col.Default != nil {
			statements = append(statements, prefix+"SET DEFAULT "+*col.Default)
		} else if prior.Default != nil {
			statements = append(statements, prefix+"DROP DEFAULT")
		}
	}
	if prior.Comment != col.Comment {
		statements = append(statements, columnComment(name, col))
	}
	return statements
}
