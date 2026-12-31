# 青屿Admin · 服务端扩展

[Laravel Go](https://laravel.com/go/docs/main) 的管理后台扩展。通过 `/admin/` 提供管理接口，业务模型、路由和菜单留在你的项目里。

[青屿文档](https://docs.tealisle.com/) · [GitHub Pages](https://dawnim.github.io/laravel-simple/) · [后台界面](https://github.com/dawnim/laravel-admin) · [完整示例](https://github.com/dawnim/laravel-simple)

## 内置功能

| 功能 | 说明 |
| --- | --- |
| 权限与审计 | 角色控制菜单、按钮、字段和数据范围。登录和操作日志显示 IP 所在地区，操作日志可对比修改前后的值。 |
| 附件管理 | 支持秒传、分片续传和 HTTPS 图片导入。相同文件只存一份，删除图库图片不影响已发布内容。 |
| 原始资源 | 查看文件占用和引用位置。定时扫描未使用的文件，由管理员保留或删除，保留的文件可继续复用。 |
| 文件存储 | 支持本地磁盘、S3、阿里云 OSS、腾讯云 COS、七牛云和又拍云。 |
| 导入导出 | 支持 CSV 和 XLSX。小任务直接完成，大任务自动排队，完成后可下载结果。 |
| 消息队列 | 各串行队列互不阻塞，并发队列按积压量增减进程。 |
| [Telegram 机器人](https://docs.tealisle.com/guide/telegram.html) | 用 `/my` 查看本人和所在群组的 ID，用 `/start` 查询个人、群组和频道。支持自定义命令、按钮回调和分群订阅，消息由独立串行队列投递。 |
| 定时任务 | 后台可查看代码中定义的任务，也可添加定时 HTTP 请求。 |
| 实时消息 | 后台和业务应用共用 WebSocket 网关，分别授权。多台服务器通过 Redis 分发消息。 |
| 数据库维护 | 根据迁移生成结构快照，检查并同步全库差异。 |

业务代码可按需接入[用户编号](support/identity)、[客户端 IP](support/clientip) 和[离线定位](support/geoip)。

## 创建项目

准备 Git、Go 1.27+ 和 Node.js 22.12 或更高版本。开发 [iOS 和 Android 应用](https://docs.tealisle.com/guide/mobile.html#build)需要 Node.js 24+。选择一个模板，在新目录中创建项目。

```sh
# 管理后台
go run docs.tealisle.com/create@latest my-admin

# 管理后台、青屿社区、Capacitor 应用和微信小程序
go run docs.tealisle.com/create@latest my-app --template=bbs
```

`@latest` 选择最新版 CLI。CLI 默认从 [Laravel Simple 最新正式版](https://github.com/dawnim/laravel-simple/releases/latest)下载 `admin.zip` 或 `bbs.zip`，按目录名设置 Go 模块并启动开发服务。

要固定模板版本，在命令末尾加 `--version=vX.Y.Z`，将 `vX.Y.Z` 换成含对应 ZIP 的 [Simple 发布标签](https://github.com/dawnim/laravel-simple/releases)。需要完整源码时，也可以[从 GitHub 克隆项目](https://dawnim.github.io/laravel-simple/guide/quickstart.html#github)。

## 接入已有的 Laravel Go 应用

新建项目可按[快速开始](https://docs.tealisle.com/guide/quickstart.html)安装 Laravel Simple。下文介绍如何在已有应用中单独接入扩展。

使用 Go 1.27+ 和 Laravel Go v0.7.0，在应用根目录安装。

```sh
go get github.com/dawnim/laravel-go-server@v1.0.0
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

在「系统管理 → 系统设置 → Telegram」启用机器人后，`admin:start` 自动接收命令和按钮回调。私聊发送 `/my` 即可验证。停用机器人或更换 Token 无需重启应用。[多机部署](https://docs.tealisle.com/guide/operations.html#multiple-hosts)时，`serial` 负责消息投递和接收器管理，可用 `--only=telegram` 增设备用接收节点。

开发环境下打开「开发工具 → 接口文档」，按后台、前台和业务模块查找接口，导出所选分类的 OpenAPI 文档。用 `go run . admin:check` 核对权限，`go run . admin:openapi` 导出全部接口。

## 修改项目名称

克隆 [Laravel Simple](https://github.com/dawnim/laravel-simple) 后，在执行 `admin:install` 前运行以下命令。

```sh
go run . admin:rename example.com/my-app
```

命令将 Go 模块和本地导入改为 `example.com/my-app`，把前端包名改为 `my-app`，同步更新锁文件、应用名、默认缓存前缀、Reverb 标识和 systemd 服务说明。项目目录、数据库连接、密钥与移动应用标识保持原样。

## 添加业务菜单

在 Simple 的 [routes/admin.go](https://github.com/dawnim/laravel-simple/blob/main/routes/admin.go) 中，通用增删改查由 `Resources` 注册。置顶、锁定、移版等操作在 `Menus` 声明权限，在 `Admin` 中逐条绑定接口。[应用入口](https://github.com/dawnim/laravel-simple/blob/main/bootstrap/app.go)负责加载这些定义。

## 接入移动应用

[青屿社区](https://docs.tealisle.com/guide/forum.html)将网站、PWA、iOS、Android 和[微信小程序](https://docs.tealisle.com/guide/frontend.html)的业务接口集中在 [routes/api.go](https://github.com/dawnim/laravel-simple/blob/main/routes/api.go)。后台与社区共用扩展提供的 [WebSocket 网关](https://docs.tealisle.com/guide/realtime.html)，各自校验账号和频道权限。移动端的[系统推送](https://docs.tealisle.com/guide/mobile.html#push)由示例应用处理。
