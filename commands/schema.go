package commands

import (
	"cmp"
	"context"
	"encoding/json/v2"
	"errors"
	"flag"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	laravel "go.laravel.com"
	"go.laravel.com/cache"
	"go.laravel.com/config"
	"go.laravel.com/console"
	"go.laravel.com/db"

	"github.com/dawnim/laravel-go-server/database/schema"
	"github.com/dawnim/laravel-go-server/services"
)

type Schema struct {
	application func() laravel.Options
	keep        []string
	database    string
	tables      string
	strict      bool
	asJSON      bool
	force       bool
	prune       bool
}

func RegisterSchema(r *laravel.Registrar, application func() laravel.Options) {
	r.Commands(&Schema{application: application, keep: r.Env().List("ADMIN_SCHEMA_KEEP")})
}

func (*Schema) Name() string { return "admin:schema" }
func (*Schema) Description() string {
	return "按宿主应用的官方迁移检查、同步数据库结构"
}

func (*Schema) Arguments() []laravel.Argument {
	return []laravel.Argument{{Name: "ACTION", Description: "snapshot、check 或 sync", Required: true}}
}

func (s *Schema) Flags(flags *flag.FlagSet) {
	flags.StringVar(&s.database, "database", "", "数据库连接名")
	flags.StringVar(&s.tables, "tables", "", "仅检查或同步指定表，多个用逗号分隔")
	flags.BoolVar(&s.strict, "strict", false, "发现差异时返回非零状态")
	flags.BoolVar(&s.asJSON, "json", false, "以 JSON 输出")
	flags.BoolVar(&s.force, "force", false, "允许在生产环境同步结构")
	flags.BoolVar(&s.prune, "prune", false, "确认执行已审阅的结构变更和删除，可能丢失数据")
}

func (s *Schema) Run(ctx context.Context, c *console.Console) error {
	action := c.Args[0]
	if action != "check" && action != "sync" && action != "snapshot" {
		return errors.New("请选择 snapshot、check 或 sync")
	}
	if s.prune && action != "sync" {
		return errors.New("--prune 仅用于 sync")
	}
	if s.application == nil {
		return errors.New("请在 bootstrap/app.go 注册扩展时指定 a.Application = Options")
	}
	cfg := config.From(ctx)
	if s.database != "" {
		if _, ok := cfg.Database.Connections[s.database]; !ok {
			return fmt.Errorf("未知连接 %q", s.database)
		}
		ctx = db.Connection(ctx, s.database)
	}
	ctx = db.From(ctx).Writer().Context(ctx)
	source, err := schema.Application(ctx, s.application(), s.database)
	if err != nil {
		return err
	}
	if action == "snapshot" {
		if cfg.App.Env == config.Production || s.tables != "" {
			return errors.New("请在开发或测试环境为完整迁移生成目标快照")
		}
		if err := source.Save(ctx); err != nil {
			return err
		}
		c.Success(filepath.Join(source.Directory, source.File))

		return nil
	}

	target, err := source.Load(ctx)
	if err != nil {
		return err
	}
	scope := schema.Scope{Preserve: s.keep}
	if s.tables != "" {
		for name := range strings.SplitSeq(s.tables, ",") {
			if strings.TrimSpace(name) == "" {
				return errors.New("--tables 不能为空")
			}
			scope.Tables = append(scope.Tables, strings.TrimSpace(name))
		}
	}
	if action == "sync" {
		lock := cache.Lock(fmt.Sprintf(services.LockDatabase, cmp.Or(s.database, cfg.Database.Default, "default")), 2*time.Hour)
		if err := lock.Block(ctx, 0); err != nil {
			return err
		}
		defer lock.Release(context.WithoutCancel(ctx))
	}
	changes, err := scope.Compare(ctx, target)
	if err != nil {
		return err
	}
	result := schemaReport{Dialect: target.Dialect, Changes: changes, Count: len(changes)}
	if action == "sync" && len(changes) > 0 {
		if cfg.App.Env == config.Production && !s.force {
			return errors.New("生产环境同步需先审阅 check 结果并指定 --force")
		}
		if !s.asJSON {
			if s.prune {
				c.Warnf("发现 %d 项差异，将执行已确认的结构变更和删除", len(changes))
				for _, change := range changes {
					if change.Risk == "destructive" {
						c.Linef("%s %s", change.Action, change.Object)
					}
				}
			} else {
				c.Infof("发现 %d 项差异，仅同步可安全新增的对象", len(changes))
			}
		}
		var applyErr error
		result.Applied, applyErr = schema.Apply(ctx, changes, s.prune)
		result.Changes, err = scope.Compare(ctx, target)
		if err != nil {
			return errors.Join(applyErr, err)
		}
		result.Count = len(result.Changes)
		err = applyErr
	}

	if s.asJSON {
		if writeErr := json.MarshalWrite(c.Stdout(), result); writeErr != nil {
			return writeErr
		}
		c.Line("")
	} else {
		for _, statement := range result.Applied {
			c.Linef("已执行 %s", statement)
		}
		for _, change := range result.Changes {
			before, _ := json.Marshal(change.Current)
			after, _ := json.Marshal(change.Target)
			c.Linef("[%s] %s %s %s → %s", change.Risk, change.Action, change.Object, before, after)
		}
		c.Linef("%s 共 %d 项差异", target.Dialect, result.Count)
	}
	if err != nil {
		return err
	}
	if result.Count > 0 && (s.strict || action == "sync") {
		return console.Exit(3)
	}

	return nil
}

type schemaReport struct {
	Dialect string          `json:"dialect"`
	Count   int             `json:"count"`
	Changes []schema.Change `json:"changes"`
	Applied []string        `json:"applied,omitempty"`
}
