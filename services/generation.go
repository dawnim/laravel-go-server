package services

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"go/ast"
	"go/format"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/pmezard/go-difflib/difflib"
	"go.laravel.com/date"
	"golang.org/x/tools/go/ast/astutil"

	"github.com/dawnim/laravel-go-server/resources"
)

type Source struct {
	Path     string `json:"path"`
	Code     string `json:"code"`
	State    string `json:"state"`
	Diff     string `json:"diff,omitempty"`
	original string
}

type project struct {
	Definition
	Module         string
	SheetFields    []Field
	TypedCells     bool
	Status         bool
	WritableStatus bool
	JSTitle        string
}

func Generate(ctx context.Context, d Definition) ([]Source, error) {
	if err := d.Validate(ctx); err != nil {
		return nil, err
	}
	root, err := os.OpenRoot(".")
	if err != nil {
		return nil, err
	}
	defer root.Close()
	mod, err := root.ReadFile("go.mod")
	if err != nil {
		return nil, err
	}
	parts := strings.Fields(string(mod))
	if len(parts) < 2 || parts[0] != "module" {
		return nil, errors.New("请在 Go 应用根目录执行")
	}
	// Keep the full menu title, but use the resource name for edit dialogs.
	label := strings.TrimSuffix(d.Title, "管理")
	if label == "" {
		label = d.Title
	}
	title, _ := json.Marshal(label)
	p := project{Definition: d, Module: parts[1], JSTitle: string(title)}
	for _, f := range d.Fields {
		if d.Transfers && !f.Readonly {
			p.SheetFields = append(p.SheetFields, f)
			p.TypedCells = p.TypedCells || f.GoType() != "string"
		}
		if f.Name == "status" && f.Type == "number" {
			p.Status = true
			p.WritableStatus = !f.Readonly
		}
	}
	page := "page"
	if d.Mode == "full" {
		page = "full"
	}
	var files []Source
	add := func(path, stub string) error {
		var b bytes.Buffer
		if err := resources.Generator.ExecuteTemplate(&b, stub+".stub", p); err != nil {
			return err
		}
		raw := b.Bytes()
		if strings.HasSuffix(path, ".go") {
			var err error
			raw, err = format.Source(raw)
			if err != nil {
				return fmt.Errorf("%s: %w", path, err)
			}
		}
		file := Source{Path: path, Code: string(raw), State: "create"}
		current, err := root.ReadFile(path)
		if err == nil {
			if err := file.compare(current); err != nil {
				return err
			}
		} else if !os.IsNotExist(err) {
			return err
		}
		files = append(files, file)
		return nil
	}
	for _, item := range [][2]string{
		{"models/" + d.Singular() + ".go", "model"},
		{"handlers/" + p.Package() + "/" + p.Package() + ".go", "handlers"},
		{path.Join("admin/src/views", d.Directory, d.Table+".vue"), page},
		{"tests/feature/" + d.Table + "_test.go", "test"},
	} {
		if err := add(item[0], item[1]); err != nil {
			return nil, err
		}
	}
	if d.Transfers {
		if err := add("handlers/"+p.Package()+"/transfers.go", "transfers"); err != nil {
			return nil, err
		}
	}
	if d.New {
		name := date.Now(ctx).UTC().Format("2006_01_02_150405") + "_create_" + d.Table + "_table"
		if matches, err := fs.Glob(root.FS(), "database/migrations/*_create_"+d.Table+"_table.go"); err != nil || len(matches) > 0 {
			return nil, errors.New("已有同名迁移，请先执行 migrate")
		}
		if err := add("database/migrations/"+name+".go", "migration"); err != nil {
			return nil, err
		}
		entry := fmt.Sprintf("{Name:%q,Run:create%sTable}", name, d.Resource())
		registry, err := appendEntry(root, "database/migrations/migrations.go", "All", name, entry)
		if err != nil {
			return nil, err
		}
		files = append(files, registry)
	}
	var entry bytes.Buffer
	if err := resources.Generator.ExecuteTemplate(&entry, "routes.stub", p); err != nil {
		return nil, err
	}
	registry, err := appendEntry(root, "routes/admin.go", "Resources", d.Table, strings.TrimSpace(entry.String()),
		p.Module+"/models", p.Module+"/handlers/"+p.Package())
	if err != nil {
		return nil, err
	}
	return append(files, registry), nil
}

func (f *Source) compare(current []byte) error {
	if string(current) == f.Code {
		f.State = "same"
		return nil
	}
	f.State = "conflict"
	var err error
	f.Diff, err = difflib.GetUnifiedDiffString(difflib.UnifiedDiff{
		A: difflib.SplitLines(string(current)), B: difflib.SplitLines(f.Code),
		FromFile: f.Path, ToFile: f.Path, Context: 2,
	})
	return err
}

// Both registries use named literals. Keep hand-written code and match only the top-level list.
func appendEntry(root *os.Root, filename, variable, name, entry string, imports ...string) (Source, error) {
	source, err := root.ReadFile(filename)
	if err != nil {
		return Source{}, err
	}
	file := Source{Path: filename, original: string(source), State: "append"}
	set := token.NewFileSet()
	parsed, err := parser.ParseFile(set, filename, source, parser.SkipObjectResolution)
	if err != nil {
		return file, err
	}
	var list *ast.CompositeLit
	for _, decl := range parsed.Decls {
		group, ok := decl.(*ast.GenDecl)
		if !ok || group.Tok != token.VAR {
			continue
		}
		for _, spec := range group.Specs {
			v := spec.(*ast.ValueSpec)
			if len(v.Names) == 1 && v.Names[0].Name == variable && len(v.Values) == 1 {
				list, _ = v.Values[0].(*ast.CompositeLit)
			}
		}
	}
	if list == nil {
		return file, fmt.Errorf("%s 中未找到 %s 注册列表", filename, variable)
	}
	start, end := list.Rbrace, list.Rbrace
	for _, item := range list.Elts {
		lit, ok := item.(*ast.CompositeLit)
		if !ok {
			continue
		}
		for _, field := range lit.Elts {
			kv, ok := field.(*ast.KeyValueExpr)
			if !ok {
				continue
			}
			key, _ := kv.Key.(*ast.Ident)
			value, _ := kv.Value.(*ast.BasicLit)
			if key == nil || key.Name != "Name" || value == nil {
				continue
			}
			if current, _ := strconv.Unquote(value.Value); current == name {
				start, end = lit.Pos(), lit.End()
				file.State = "same"
			}
			break
		}
	}
	before := file.original[:set.Position(start).Offset]
	if file.State == "append" {
		before = strings.TrimRight(before, " \t\n\r")
		if n := len(list.Elts); n > 0 && len(before) == set.Position(list.Elts[n-1].End()).Offset {
			before += ","
		}
		entry = "\n" + entry + ",\n"
	}
	body := before + entry + file.original[set.Position(end).Offset:]
	parsed, err = parser.ParseFile(set, filename, body, parser.SkipObjectResolution|parser.ParseComments)
	if err != nil {
		return file, err
	}
imports:
	for _, pkg := range imports {
		want := path.Base(pkg)
		for _, imp := range parsed.Imports {
			importPath, _ := strconv.Unquote(imp.Path.Value)
			alias := path.Base(importPath)
			if imp.Name != nil {
				alias = imp.Name.Name
			}
			if alias == want && importPath == pkg {
				continue imports
			}
			if alias == want || importPath == pkg {
				return file, fmt.Errorf("%s 的导入名称与 %s 冲突", filename, pkg)
			}
		}
		astutil.AddImport(set, parsed, pkg)
	}
	var out bytes.Buffer
	if err := format.Node(&out, set, parsed); err != nil {
		return file, err
	}
	file.Code = out.String()
	if file.State == "same" {
		err = file.compare(source)
	}
	return file, err
}

// Check the entire plan before creating the first file. Only the two Go
// registries may be updated, and only if their original contents still match.
func WriteSources(files []Source) error {
	root, err := os.OpenRoot(".")
	if err != nil {
		return err
	}
	defer root.Close()
	for _, f := range files {
		if !fs.ValidPath(f.Path) || !filepath.IsLocal(f.Path) {
			return fmt.Errorf("无效的项目路径 %s", f.Path)
		}
		switch f.State {
		case "same":
			continue
		case "create":
			if _, err := root.Lstat(f.Path); !os.IsNotExist(err) {
				return fmt.Errorf("目标文件已存在或路径不可写 %s", f.Path)
			}
		case "append":
			if (f.Path != "routes/admin.go" && f.Path != "database/migrations/migrations.go") || f.original == "" {
				return fmt.Errorf("无效的注册文件 %s", f.Path)
			}
			current, err := root.ReadFile(f.Path)
			if err != nil || string(current) != f.original {
				return fmt.Errorf("注册文件已变更，请重新预览 %s", f.Path)
			}
		default:
			return fmt.Errorf("已有手写代码，未写入任何文件: %s", f.Path)
		}
	}
	for _, f := range files {
		if f.State != "create" {
			continue
		}
		if err := root.MkdirAll(filepath.Dir(f.Path), 0755); err != nil {
			return err
		}
		if err := writeNew(root, f.Path, f.Code); err != nil {
			return err
		}
	}
	for _, f := range files {
		if f.State != "append" {
			continue
		}
		// Replace a complete registry atomically instead of truncating it in place.
		tmp := f.Path + ".tmp"
		if err := writeNew(root, tmp, f.Code); err != nil {
			return err
		}
		if err := root.Rename(tmp, f.Path); err != nil {
			_ = root.Remove(tmp)
			return err
		}
	}
	return nil
}

func writeNew(root *os.Root, name, code string) error {
	dst, err := root.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0644)
	if err != nil {
		return err
	}
	_, writeErr := dst.WriteString(code)
	if err := errors.Join(writeErr, dst.Close()); err != nil {
		_ = root.Remove(name)
		return err
	}
	return nil
}
