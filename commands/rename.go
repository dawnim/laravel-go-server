package commands

import (
	"context"
	"encoding/json"
	"errors"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path"
	"regexp"
	"strconv"
	"strings"

	laravel "go.laravel.com"
	"go.laravel.com/console"
	"golang.org/x/mod/modfile"
	"golang.org/x/mod/module"
)

// Rename sets the module and project names before a new application is installed.
type Rename struct{}

func (*Rename) Name() string        { return "admin:rename" }
func (*Rename) Description() string { return "修改项目名和 Go 模块路径" }
func (*Rename) Arguments() []laravel.Argument {
	return []laravel.Argument{{Name: "MODULE", Required: true, Description: "新模块路径，如 example.com/my-app"}}
}

func (*Rename) Run(_ context.Context, c *console.Console) error {
	target := c.Args[0]
	if err := module.CheckImportPath(target); err != nil {
		return err
	}
	data, err := os.ReadFile("go.mod")
	if err != nil {
		return err
	}
	mod, err := modfile.Parse("go.mod", data, nil)
	if err != nil {
		return err
	}
	if mod.Module == nil {
		return errors.New("go.mod 缺少模块路径")
	}
	old := mod.Module.Mod.Path
	if old == target {
		c.Success("模块名未变")
		return nil
	}
	if err = mod.AddModuleStmt(target); err != nil {
		return err
	}
	data, err = mod.Format()
	if err != nil {
		return err
	}

	// A Laravel skeleton uses "app" for Go, independently of its npm workspace name.
	var pkg struct{ Name string }
	if body, err := os.ReadFile("package.json"); err == nil {
		if err = json.Unmarshal(body, &pkg); err != nil {
			return err
		}
	} else if !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if pkg.Name == "" {
		pkg.Name = path.Base(old)
	}
	name := strings.ToLower(path.Base(target))
	if !regexp.MustCompile(`^[a-z0-9][a-z0-9._-]*$`).MatchString(name) {
		return errors.New("项目名须以字母或数字开头，只能包含字母、数字、点、下划线和连字符")
	}
	slug := strings.NewReplacer("-", "_", ".", "_")
	oldPrefix, prefix := slug.Replace(pkg.Name), slug.Replace(name)
	const start = `(?m)^([ \t]*(?:#[ \t]*)?`
	const value = `[ \t]*=[ \t]*)`
	appName := regexp.MustCompile(start + `APP_NAME` + value + `(?:"[^"\r\n]*"|'[^'\r\n]*'|[^#\s]*)`)
	oldID := strings.ReplaceAll(pkg.Name, ".", "-")
	reverbID := regexp.MustCompile(start + `REVERB_APP_ID` + value + `["']?` + regexp.QuoteMeta(oldID) + `["']?([ \t]*(?:#.*)?\r?)$`)
	cacheKey := regexp.MustCompile(start + `(?:CACHE_PREFIX|REVERB_SCALING_CHANNEL)[ \t]*=[ \t]*["']?)` + regexp.QuoteMeta(oldPrefix) + `([_:])`)
	packageName := regexp.MustCompile(`("name"\s*:\s*")` + regexp.QuoteMeta(pkg.Name) + `(-admin)?(")`)

	// Finish parsing every source before writing any changes.
	changes := map[string]string{}
	root := os.DirFS(".")
	err = fs.WalkDir(root, ".", func(file string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() {
			if file == "." {
				return nil
			}
			switch entry.Name() {
			case "node_modules", "vendor", "storage", "public", "docs", "dist":
				return fs.SkipDir
			}
			if strings.HasPrefix(entry.Name(), ".") {
				return fs.SkipDir
			}
			if _, err := fs.Stat(root, file+"/go.mod"); err == nil {
				return fs.SkipDir
			}
			return nil
		}
		if !entry.Type().IsRegular() {
			return nil
		}
		switch file {
		case ".env", ".env.example", "package.json", "admin/package.json", "package-lock.json", "deploy/laravel-app.service":
		default:
			if path.Ext(file) != ".go" {
				return nil
			}
		}
		raw, err := fs.ReadFile(root, file)
		if err != nil {
			return err
		}
		before := string(raw)
		after := before
		switch file {
		case ".env", ".env.example":
			after = appName.ReplaceAllString(before, "${1}"+name)
			after = reverbID.ReplaceAllString(after, "${1}"+strings.ReplaceAll(name, ".", "-")+"$2")
			after = cacheKey.ReplaceAllString(after, "${1}"+prefix+"$2")
		case "package.json", "admin/package.json", "package-lock.json":
			after = packageName.ReplaceAllString(before, "${1}"+name+"$2$3")
			after = strings.ReplaceAll(after, `"node_modules/`+pkg.Name+`-admin"`, `"node_modules/`+name+`-admin"`)
		case "deploy/laravel-app.service":
			after = regexp.MustCompile(`(?m)^Description=[^\r\n]*`).ReplaceAllString(before, "Description="+name)
		default:
			fset := token.NewFileSet()
			src, err := parser.ParseFile(fset, file, raw, parser.ImportsOnly)
			if err != nil {
				return err
			}
			for i := len(src.Imports) - 1; i >= 0; i-- {
				imp := src.Imports[i].Path
				value, err := strconv.Unquote(imp.Value)
				if err != nil {
					return err
				}
				if value == old || strings.HasPrefix(value, old+"/") {
					start := fset.File(imp.Pos()).Offset(imp.Pos())
					after = after[:start] + strconv.Quote(target+value[len(old):]) + after[start+len(imp.Value):]
				}
			}
		}
		if after != before {
			changes[file] = after
		}
		return nil
	})
	if err != nil {
		return err
	}
	for file, body := range changes {
		if err := os.WriteFile(file, []byte(body), 0644); err != nil {
			return err
		}
	}
	if err := os.WriteFile("go.mod", data, 0644); err != nil {
		return err
	}
	c.Success("项目已改名为 " + target)
	return nil
}
