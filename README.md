# Laravel Go Server

[Laravel Go](https://laravel.com/go/docs/main) 的管理后台扩展。通过 `/admin/` 提供管理接口，业务模型、路由和菜单留在你的项目里。

[后台界面](https://github.com/dawnim/laravel-admin) · [完整示例](https://github.com/dawnim/laravel-simple)

## 内置功能

| 功能 | 说明 |
| --- | --- |
| 权限与审计 | 管理员和业务用户独立登录。角色控制菜单、按钮和数据范围，操作日志可对比修改前后的值。 |
| 附件管理 | 相同文件只存一份，支持秒传和分片续传。后台共享附件，前台按用户隔离。 |
| 文件存储 | 支持本地磁盘、S3、阿里云 OSS、腾讯云 COS、七牛云和又拍云。 |
| 导入导出 | 支持 CSV 和 XLSX。小任务直接完成，大任务自动排队，完成后可下载结果。 |
| 消息队列 | 各串行队列互不阻塞，并发队列按积压量增减进程。 |
| 定时任务 | 后台可查看代码中定义的任务，也可添加定时 HTTP 请求。 |
| 实时消息 | 后台和业务应用共用 WebSocket 网关，分别授权。多台服务器通过 Redis 分发消息。 |
| 数据库维护 | 根据迁移生成结构快照，检查并同步全库差异。支持定时备份和恢复。 |

业务代码可按需接入[用户编号](support/identity)、[客户端 IP](support/clientip) 和[离线定位](support/geoip)。

## 接入

适用于 Go 1.27 和 Laravel Go v0.5.0。在应用根目录安装扩展。

```sh
go get github.com/dawnim/laravel-go-server@v0.1.3
```

在 `bootstrap/app.go` 中导入 `admin "github.com/dawnim/laravel-go-server"`，将扩展加入 `Options()` 的 `Packages`。

```go
Packages: []laravel.Package{
    admin.New(func(a *admin.Admin) {
        a.Application = Options
    }),
},
```

参考 [Laravel Simple 的环境配置](https://github.com/dawnim/laravel-simple/blob/main/.env.example) 设置数据库、Redis、管理员账号和实时服务。新项目首次运行时，若 `APP_KEY` 为空，先执行 `go run . key:generate`。

```sh
go run . migrate --seeder admin:defaults
go run . admin:start
```

`admin:start` 一次启动 HTTP、队列、任务调度和已启用的实时服务。分开部署时，用 `--only=http` 或 `--only=parallel` 指定进程。

## 添加业务菜单

青屿社区在[应用入口](https://github.com/dawnim/laravel-simple/blob/main/bootstrap/app.go)通过 `a.Menus` 注册菜单，在[社区路由](https://github.com/dawnim/laravel-simple/blob/main/routes/community.go)里为置顶、锁定、移版分别授权。
