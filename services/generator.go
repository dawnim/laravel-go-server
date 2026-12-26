package services

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"go/token"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"go.laravel.com/schema"
)

type Field struct {
	Name     string `json:"name"`
	Label    string `json:"label"`
	Type     string `json:"type"`
	List     bool   `json:"list"`
	Search   bool   `json:"search"`
	Required bool   `json:"required"`
	Readonly bool   `json:"readonly"`
}

type Definition struct {
	Mode      string  `json:"mode"`
	Directory string  `json:"directory,omitempty"`
	ParentKey string  `json:"parent_key,omitempty"`
	Table     string  `json:"table"`
	Title     string  `json:"title"`
	New       bool    `json:"new"`
	Transfers bool    `json:"transfers"`
	Fields    []Field `json:"fields"`
}

var identifier = regexp.MustCompile("^[a-z][a-z0-9]*(_[a-z][a-z0-9]*)*$")
var privateName = regexp.MustCompile("password|passwd|secret|token|private_key|api_key|credential|digest|sha256|salt")
var reserved = strings.Fields("web api channels admin auth profile conversations unread transfers users roles menus permissions departments positions messages attachments tasks dashboard notifications site login captcha me logout password service settings cache database queues backups exports generator migrations sessions jobs job_batches job_batch_jobs failed_jobs cache_locks sqlite_sequence user_tokens")

func businessTable(table string) bool {
	if len(table) < 2 || len(table) > 48 || !identifier.MatchString(table) {
		return false
	}
	name := strings.ReplaceAll(table, "_", "")
	return !token.IsKeyword(name) && name != "admin" && !strings.HasPrefix(table, "admin_") &&
		!slices.Contains(reserved, table) && !privateName.MatchString(table)
}

func BusinessTables(ctx context.Context) ([]string, error) {
	tables, err := schema.Tables(ctx)
	if err != nil {
		return nil, err
	}
	names := []string{}
	for _, table := range tables {
		if businessTable(table.Name) {
			names = append(names, table.Name)
		}
	}
	slices.Sort(names)
	return names, nil
}

func Describe(ctx context.Context, table string) (Definition, error) {
	d := Definition{Table: table, Title: table}

	if !businessTable(table) {
		return d, errors.New("请选择合法的业务表")
	}
	columns, err := schema.Columns(ctx, table)
	if err != nil {
		return d, err
	}
	var id bool
	for _, column := range columns {
		name := column.Name
		if privateName.MatchString(name) {
			return d, errors.New("含敏感字段的表需手写授权与表单")
		}
		kind := strings.ToLower(column.Type)
		if name == "id" {
			id = strings.Contains(kind, "int")
			continue
		}
		typ := "text"
		switch {
		case strings.Contains(kind, "bool") || kind == "tinyint(1)":
			typ = "boolean"
		case strings.Contains(kind, "int"):
			typ = "number"
		case strings.Contains(kind, "text"):
			typ = "textarea"
		case strings.Contains(kind, "decimal") || strings.Contains(kind, "numeric"):
			typ = "decimal"
		case strings.Contains(kind, "char"):
		default:
			return d, fmt.Errorf("%s 的字段类型 %s 需要自定义映射", name, kind)
		}
		label := column.Comment
		if label == "" {
			label = name
		}
		readOnly := protected(name)
		d.Fields = append(d.Fields, Field{Name: name, Label: label, Type: typ, List: typ != "textarea", Search: typ == "text" && !readOnly, Required: !column.Nullable && column.Default == nil && !readOnly, Readonly: readOnly})
	}
	if !id {
		return d, errors.New("业务表需要整数 id 主键")
	}
	return d, nil
}

func protected(s string) bool {
	return strings.HasSuffix(s, "_at") || s == "owner_id" || s == "user_id" || s == "admin_id" || s == "department_id" || s == "created_by" || s == "updated_by"
}

// Verify all editable metadata against the live table before rendering source.
func (d *Definition) Validate(ctx context.Context) error {
	if d.Mode != "" && d.Mode != "simple" && d.Mode != "full" {
		return errors.New("生成方式应为 simple 或 full")
	}
	if d.Directory != "" {
		for part := range strings.SplitSeq(d.Directory, "/") {
			if !identifier.MatchString(part) || len(part) > 48 {
				return errors.New("页面目录请使用小写字母、数字和下划线，多级目录用 / 分隔")
			}
		}
	}
	if !businessTable(d.Table) || len(d.Fields) == 0 || len(d.Fields) > 128 {
		return errors.New("请使用小写下划线业务表名，并设置 1 至 128 个字段")
	}
	if strings.TrimSpace(d.Title) == "" || utf8.RuneCountInString(d.Title) > 60 {
		return errors.New("请填写菜单名称，最长 60 个字符")
	}
	if d.ParentKey != "" {
		menus, err := Menus(ctx)
		if err != nil {
			return err
		}
		ok := false
		for _, m := range menus {
			if m.Key == d.ParentKey && m.Type == "directory" && m.Source != "custom" {
				ok = true
				break
			}
		}
		if !ok {
			return errors.New("请选择有效的代码菜单目录")
		}
	}
	existing := map[string]Field{}
	if d.New {
		found, err := schema.HasTable(ctx, d.Table)
		if err != nil {
			return err
		}
		if found {
			return errors.New("同名数据表已存在，请选择现有表")
		}
	} else {
		current, err := Describe(ctx, d.Table)
		if err != nil {
			return err
		}
		for _, f := range current.Fields {
			existing[f.Name] = f
		}
	}
	seen := map[string]bool{}
	writable := false
	for i := range d.Fields {
		f := &d.Fields[i]
		if !identifier.MatchString(f.Name) || len(f.Name) > 60 || f.Name == "id" || seen[f.Name] || privateName.MatchString(f.Name) || f.Label == "" || utf8.RuneCountInString(f.Label) > 100 {
			return fmt.Errorf("请检查第 %d 行的字段名或标题", i+1)
		}
		seen[f.Name] = true
		if !slices.Contains([]string{"text", "textarea", "markdown", "richtext", "decimal", "number", "boolean"}, f.Type) {
			return errors.New("不支持的字段类型")
		}
		if !d.New {
			original, ok := existing[f.Name]
			if !ok || f.GoType() != original.GoType() {
				return fmt.Errorf("字段 %s 与数据库结构不符", f.Name)
			}
			delete(existing, f.Name)
		}
		if f.Timestamp() && d.New {
			return errors.New("创建与修改时间由迁移自动生成")
		}
		f.Readonly = f.Readonly || protected(f.Name)
		if f.Readonly {
			f.Required = false
		} else {
			writable = true
		}
		f.Search = f.Search && (f.Type == "text" || f.Type == "textarea")
	}
	if len(existing) > 0 || !writable {
		return errors.New("请保留表内字段，至少选择一个可编辑字段")
	}
	if !d.New && seen["created_at"] != seen["updated_at"] {
		return errors.New("创建与修改时间需要成对定义")
	}
	return nil
}

func camel(name string) string {
	var b strings.Builder
	for part := range strings.SplitSeq(name, "_") {
		if part == "id" {
			b.WriteString("ID")
		} else {
			b.WriteString(strings.ToUpper(part[:1]) + part[1:])
		}
	}
	return b.String()
}

func (d Definition) Singular() string {
	if strings.HasSuffix(d.Table, "ies") {
		return strings.TrimSuffix(d.Table, "ies") + "y"
	}
	if strings.HasSuffix(d.Table, "ss") || strings.HasSuffix(d.Table, "_s") {
		return d.Table
	}
	return strings.TrimSuffix(d.Table, "s")
}
func (d Definition) Model() string    { return camel(d.Singular()) }
func (d Definition) Resource() string { return camel(d.Table) }
func (d Definition) Package() string  { return strings.ReplaceAll(d.Table, "_", "") }
func (d Definition) Timed() bool      { return d.New || slices.ContainsFunc(d.Fields, Field.Timestamp) }
func (f Field) Timestamp() bool       { return f.Name == "created_at" || f.Name == "updated_at" }
func (f Field) DateTime() bool        { return f.Type == "number" && strings.HasSuffix(f.Name, "_at") }
func (f Field) GoName() string        { return camel(f.Name) }
func (f Field) GoType() string {
	switch f.Type {
	case "number":
		return "int64"
	case "boolean":
		return "bool"
	default:
		return "string"
	}
}
func (f Field) Column() string {
	switch f.Type {
	case "number":
		switch f.Name {
		case "status":
			return "TinyInteger"
		case "sort":
			return "Integer"
		}
		return "BigInteger"
	case "boolean":
		return "Boolean"
	case "textarea", "markdown", "richtext":
		return "Text"
	case "decimal":
		return "Decimal"
	default:
		return "String"
	}
}
func (d Definition) HasMarkdown() bool {
	return slices.ContainsFunc(d.Fields, func(f Field) bool { return !f.Readonly && f.Type == "markdown" })
}
func (d Definition) HasRichText() bool {
	return slices.ContainsFunc(d.Fields, func(f Field) bool { return !f.Readonly && f.Type == "richtext" })
}
func (d Definition) HasEditor() bool { return d.HasMarkdown() || d.HasRichText() }

func (d Definition) Labels() (string, error) {
	labels := map[string]string{}
	for _, f := range d.Fields {
		labels[f.Name] = f.Label
	}
	b, err := json.MarshalIndent(labels, "", "  ")
	return string(b), err
}

func (d Definition) Form() (string, error) {
	fields := []map[string]any{{"prop": "id", "label": "ID", "readonly": true}}
	for _, f := range d.Fields {
		field := map[string]any{"prop": f.Name, "label": f.Label}
		if f.Type != "decimal" {
			field["type"] = f.Type
		}
		if f.Required {
			field["required"] = true
		}
		if f.Readonly {
			field["readonly"] = true
		}
		if !f.List {
			field["list"] = false
		}
		if f.Name == "status" && f.Type == "number" {
			field["options"] = []map[string]any{{"label": "启用", "value": 1}, {"label": "停用", "value": 2}}
		}
		fields = append(fields, field)
	}
	b, err := json.MarshalIndent(fields, "", "  ")
	return string(b), err
}
