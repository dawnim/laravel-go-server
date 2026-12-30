package schema

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"

	"go.laravel.com/db"
)

type Change struct {
	Object     string   `json:"object"`
	Action     string   `json:"action"`
	Risk       string   `json:"risk"`
	Current    any      `json:"current"`
	Target     any      `json:"target"`
	Statements []string `json:"statements,omitempty"`
}

type Scope struct {
	Tables   []string
	Preserve []string
}

func (s Scope) Compare(ctx context.Context, target Snapshot) ([]Change, error) {
	live, err := Inspect(ctx)
	if err != nil {
		return nil, err
	}
	if live.Dialect != target.Dialect || len(target.Tables) == 0 {
		return nil, errors.New("目标快照缺失或数据库方言不一致")
	}
	d := db.From(ctx).Dialect()
	var changes []Change
	if !slices.Equal(live.Migrations, target.Migrations) {
		changes = append(changes, change("migrations", "migrate", live.Migrations, target.Migrations))
	}
	for _, name := range slices.Sorted(maps.Keys(target.Tables)) {
		if s.skips(name) {
			continue
		}
		expected := target.Tables[name]
		current, exists := live.Tables[name]
		if !exists {
			changes = append(changes, change(name, "create_table", nil, name, expected.createTable()...))
			continue
		}
		changes = append(changes, compareTable(d, name, current, expected)...)
	}
	// Never implicitly cascade into retained or filtered tables on SQLite.
	referenced := map[string]bool{}
	for _, table := range live.Tables {
		for _, key := range table.ForeignKeys {
			referenced[key.ForeignTable] = true
		}
	}
	for _, name := range slices.Sorted(maps.Keys(live.Tables)) {
		if _, exists := target.Tables[name]; exists || s.skips(name) {
			continue
		}
		var statement string
		if !referenced[name] && !strings.HasPrefix(strings.ToUpper(live.Tables[name].Create), "CREATE VIRTUAL TABLE") {
			statement = "DROP TABLE " + d.Quote(name)
		}
		changes = append(changes, change(name, "drop_table", name, nil, statement))
	}
	slices.SortStableFunc(changes, func(a, b Change) int { return priority(a.Action) - priority(b.Action) })
	return changes, nil
}

func (s Scope) skips(table string) bool {
	return slices.Contains(s.Preserve, table) || len(s.Tables) > 0 && !slices.Contains(s.Tables, table)
}

func compareTable(d db.Dialect, name string, current, target Table) []Change {
	var changes []Change
	if target.Comment != current.Comment {
		changes = append(changes, change(name, "table_comment", current.Comment, target.Comment, tableComment(d, name, target.Comment)))
	}
	changes = append(changes, compareItems(name, "column", current.Columns, target.Columns, func(c db.ColumnInfo) string { return c.Name })...)
	changes = append(changes, compareItems(name, "index", current.Indexes, target.Indexes, func(i db.IndexInfo) string { return i.Name })...)
	if d == db.SQLite {
		if !slices.EqualFunc(current.ForeignKeys, target.ForeignKeys, func(a, b db.ForeignKeyInfo) bool { return reflect.DeepEqual(a, b) }) {
			changes = append(changes, change(name, "foreign_keys", current.ForeignKeys, target.ForeignKeys))
		}
	} else {
		changes = append(changes, compareItems(name, "foreign_key", current.ForeignKeys, target.ForeignKeys, func(k db.ForeignKeyInfo) string { return k.Name })...)
	}
	changes = append(changes, compareItems(name, "check", current.Checks, target.Checks, func(k Constraint) string { return k.Name })...)
	for i := range changes {
		item := &changes[i]
		if item.Action != "table_comment" {
			item.Statements = target.statements(d, name, *item)
		}
		if len(item.Statements) > 0 {
			item.Risk = "destructive"
			if item.Action == "add_column" || item.Action == "add_index" && !item.Target.(db.IndexInfo).Unique {
				item.Risk = "additive"
			}
		}
	}
	return changes
}

func compareItems[T any](table, kind string, current, target []T, name func(T) string) []Change {
	existing := make(map[string]T, len(current))
	for _, item := range current {
		existing[name(item)] = item
	}
	var changes []Change
	for _, expected := range target {
		key := name(expected)
		object := table + "." + key
		before, ok := existing[key]
		delete(existing, key)
		if !ok {
			changes = append(changes, change(object, "add_"+kind, nil, expected))
		} else if !reflect.DeepEqual(before, expected) {
			changes = append(changes, change(object, "alter_"+kind, before, expected))
		}
	}
	for _, key := range slices.Sorted(maps.Keys(existing)) {
		changes = append(changes, change(table+"."+key, "drop_"+kind, existing[key], nil))
	}
	return changes
}

func change(object, action string, current, target any, statements ...string) Change {
	risk := "manual"
	if len(statements) > 0 && statements[0] != "" {
		risk = "destructive"
		if action == "create_table" {
			risk = "additive"
		}
	} else {
		statements = nil
	}
	return Change{Object: object, Action: action, Risk: risk, Current: current, Target: target, Statements: statements}
}

func priority(action string) int {
	switch action {
	case "drop_foreign_key", "drop_check":
		return 1
	case "drop_index":
		return 2
	case "create_table":
		return 3
	case "add_column", "alter_column":
		return 4
	case "add_index", "alter_index":
		return 5
	case "drop_column":
		return 6
	case "drop_table":
		return 7
	default:
		return 8
	}
}

func Apply(ctx context.Context, changes []Change, prune bool) ([]string, error) {
	for _, item := range changes {
		if item.Action == "migrate" {
			return nil, errors.New("迁移账本与快照不一致，请先核对 migrate:status 并执行正式迁移")
		}
	}
	var applied []string
	run := func(ctx context.Context) error {
		for _, item := range changes {
			if item.Risk == "destructive" && !prune {
				continue
			}
			for _, statement := range item.Statements {
				if _, err := db.Exec(ctx, statement); err != nil {
					return fmt.Errorf("%s %s: %w", item.Action, item.Object, err)
				}
				applied = append(applied, statement)
			}
		}
		return nil
	}
	switch db.From(ctx).Dialect() {
	case db.SQLite, db.Postgres:
		if err := db.Transaction(ctx, run); err != nil {
			return nil, err
		}
	default:
		if err := run(ctx); err != nil {
			return applied, err
		}
	}
	return applied, nil
}
