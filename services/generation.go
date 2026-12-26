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
	"strings"

	"github.com/pmezard/go-difflib/difflib"
	"go.laravel.com/date"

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
			file.State = "conflict"
			if bytes.Equal(raw, current) {
				file.State = "same"
			} else {
				file.Diff, err = difflib.GetUnifiedDiffString(difflib.UnifiedDiff{
					A: difflib.SplitLines(string(current)), B: difflib.SplitLines(file.Code),
					FromFile: path, ToFile: path, Context: 2,
				})
				if err != nil {
					return err
				}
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
		{"routes/" + d.Table + ".go", "routes"},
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
		registry, err := appendEntry(root, "database/migrations/migrations.go", "All", entry)
		if err != nil {
			return nil, err
		}
		files = append(files, registry)
	}
	registry, err := appendEntry(root, "routes/admin.go", "Admin", d.Resource())
	if err != nil {
		return nil, err
	}
	return append(files, registry), nil
}

// Locate the registry in Go syntax so comments and hand-written routes are preserved.
func appendEntry(root *os.Root, path, variable, entry string) (Source, error) {
	source, err := root.ReadFile(path)
	if err != nil {
		return Source{}, err
	}
	file := Source{Path: path, Code: string(source), original: string(source), State: "same"}
	set := token.NewFileSet()
	parsed, err := parser.ParseFile(set, path, source, parser.SkipObjectResolution)
	if err != nil {
		return file, err
	}
	var list *ast.CompositeLit
	ast.Inspect(parsed, func(n ast.Node) bool {
		if spec, ok := n.(*ast.ValueSpec); ok && len(spec.Names) == 1 && spec.Names[0].Name == variable && len(spec.Values) == 1 {
			list, _ = spec.Values[0].(*ast.CompositeLit)
		}
		return true
	})
	if list == nil {
		return file, fmt.Errorf("%s 中未找到 %s 注册列表", path, variable)
	}
	for _, item := range list.Elts {
		if id, ok := item.(*ast.Ident); ok && id.Name == entry {
			return file, nil
		}
	}
	at := set.Position(list.Rbrace).Offset
	content := string(source[:at])
	if len(list.Elts) > 0 && !strings.HasSuffix(strings.TrimSpace(content), ",") && !strings.HasSuffix(content, "\n") {
		content += ","
	}
	code, err := format.Source([]byte(content + entry + "," + string(source[at:])))
	if err != nil {
		return file, err
	}
	file.Code = string(code)
	file.State = "append"
	return file, nil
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
