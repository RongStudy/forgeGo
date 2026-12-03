# Forge App 快速开始

各模块的完整用法、配置默认值和常见错误见[使用指南](guides/README.md)。

第一次创建业务应用时，按仓库首页的步骤复制 `web-only`，建立独立 Go Module，注册 `/hello` 路由，准备 TOML 并启动服务。该示例只依赖 Gin 和 Logger，适合先跑通配置预检、健康探针和关停流程。 [可复制的入门命令](../README.md#首次运行-http-应用)

## 应用装配

模板中的 `bootstrap.go` 装配模块，`main.go` 负责启动和配置预检，`router.go` 注册路由，`controller.go` 处理接口请求。保留两个 `watch_*.go` 构建文件。模板导入根模块的 `forge`、`forge/modules/gin` 与 `forge/modules/logger`。 [模板源码](../examples/web-only/cmd/server)
业务项目不需要导入数据库和 Redis 适配器，除非它确实使用它们。

1. 在 `appOptions` 中创建新的 Logger 和 Gin 模块，通过 `WithRoutes(registerRoutes)` 装配业务路由。回调接收 `*forge.App` 与 `*gin.Engine`。
2. `forge.Preflight(ctx, keys, opts...)` 与 `forge.NewContext(ctx, opts...)` 使用同一个工厂提供的选项。两者都加载并校验配置，且**不创建连接、不绑定 listener**。
3. `app.RunContext(ctx)` 执行 Init → Start 并等待 SIGINT/SIGTERM、取消或关键服务失败。
   Init/Start 失败会逆序回滚；正常退出先停止 watcher/HTTP，再关闭连接和日志。
4. 在业务 main 检查返回错误并决定退出码，不在库回调里调用 `os.Exit`。

启动诊断在生命周期锁外同步输出。日志输出阻塞时，`Shutdown` 仍可开始关停；
`RunContext` 收到取消、退出信号或关键服务失败后也会清理资源并关闭 `app.Done()`，
但调用本身要等当前启动通知返回。

`router_test.go` 也调用 `appOptions`，使用模板的 `configs` 和 `test` 环境，并传入 `WithoutListener()`。测试启动 App 后直接通过 `http.Handler` 发请求，覆盖真实路由和中间件。 [模板 HTTP 测试](../examples/web-only/cmd/server/router_test.go)

使用 `forge.WithEnvironment(config.Test)` 可在测试中显式固定环境。未指定时读取 `FORGE_ENV`。
仅 `dev` 构建允许 `development`，且环境变量未设置时默认选择它。无 `dev` 标签的构建必须选 `test` 或 `production`；启动和配置预检都会拒绝 `development`。

## 配置示例和原生对象

`configs/base/` 内可分别编写 `[app]`、`[logger]`、`[server]`、`[database]`、`[redis]` 的一域一文件配置；
同名 `development/`、`test/` 或 `production/` 只覆盖需要改变的键。
[web-only 配置](../examples/web-only/configs) 展示开发和生产隔离。
未注册模块不要放入对应领域配置；若保留禁用占位，只写 `enabled=false`。

| 包 | 原生访问 | 常用环境覆盖 |
|---|---|---|
| `forge/modules/logger` | `logger.Get(app)`，随后 `.Raw()` 获取 Zap | `FORGE_LOGGER_MIN_LEVEL`、`FORGE_LOGGER_OUTPUT`、`FORGE_LOGGER_FILENAME` |
| `forge/modules/gin` | `gin.Get(app)` 返回 `*gin.Engine` | `FORGE_SERVER_ADDR`；进程级 `GIN_MODE` 与显式 `server.mode` 匹配 |
| `forge/modules/database` | `database.Get(app)` 返回 `*sql.DB` | `FORGE_DATABASE_DSN`、`FORGE_DATABASE_MAX_OPEN_CONNS` |
| `forge/modules/gorm` | `gorm.Get(app)` / `gorm.SQLDB(app)` | `FORGE_DATABASE_DSN`、`FORGE_DATABASE_MAX_OPEN_CONNS` |
| `forge/modules/redis` | `redis.Get(app)` 返回 `redis.UniversalClient` | `FORGE_REDIS_ADDR`、`FORGE_REDIS_USERNAME`、`FORGE_REDIS_PASSWORD` |

在 Init 或路由注册回调中取得已完成初始化的依赖；若是自定义模块，声明 `DependsOn`。
不要在 `New` 后、`Start` 前假设资源存在。遇到未注册/关闭的模块，处理明确的错误，
不要在应用中另设全局 App。原生资源由 App 管理，业务代码不得自行 Close。
GORM 请求使用 `db.WithContext(c.Request.Context())`，纯 SQL 用 `QueryContext` 等原生 API；Redis 使用同一请求 Context。

## 选择数据库

- **纯 SQL**：注册 `forge/modules/database.New(opener)`。opener 是 `func(context.Context, toolkitDB.Config) (*sql.DB, error)`，由业务决定如何创建池；例如显式导入 `toolkit/database/mysql` 后传入 `mysql.OpenPool`，不引入 GORM。
- **GORM**：注册 `forge/modules/gorm.New(opener, dialect)`。`dialect` 接收启动 context 和已经配置的 `*sql.DB`，例如 `func(_ context.Context, pool *sql.DB) gorm.Dialector { return gormlite.OpenDB(pool) }`。应绑定到这个池，不要再用 DSN 建第二个池；方言如果在初始化阶段做 I/O，须保证它有界。可运行代码见 [SQLite 示例](../examples/web-sqlite/cmd/server/main.go)。使用 MySQL 时，也可以直接注册 `forge/modules/gorm/mysql.New()`，访问器仍用 `forge/modules/gorm`。
- **其他原生客户端**：无需让 `pgxpool` 或非 SQL 数据库经过 `database/sql`。实现自己的 [`forge.Module`](../forge/module.go) 来初始化、发布和关闭原生资源即可，不必改 Forge 核心。

默认的纯 SQL 和 GORM 适配器使用同一个 `[database]` 配置段和 `database` 模块名。多个连接用 `NewNamed` 和独立配置段注册。驱动和方言在 Go 代码里选择。`dsn` 可由 `FORGE_DATABASE_DSN` 注入，是否必填取决于 opener。配置变更须重启，业务负责迁移表。[命名数据库配置](guides/database.md#同一-app-使用多个连接)

**从旧版迁移**：将 `forge/modules/gorm.New()` 改为导入 `forge/modules/gorm/mysql` 后调用 `mysql.New()`，并从 `database.toml`、环境覆盖文件或程序化覆盖中删除 `driver = "mysql"`。保留 DSN、池参数和 `gorm.Get` / `gorm.SQLDB` 用法；直接用 Toolkit 的调用改为 `database.Open(ctx, cfg, mysql.OpenPool)`，用 `SQLDB()` 取原生池。需要 GORM 原生句柄的 Forge 应用改用上述 GORM 适配器。

## HTTP、诊断和热加载

- `/health/live` 反映进程状态；`/health/ready` 汇总启用的必要依赖，关键服务报告失败或应用开始停机后立即取消就绪。可覆写路径或设为空禁用。
- 默认包含 Recovery、请求 ID 和安全访问日志；CORS 显式启用。只从配置的代理信任转发信息。
- 禁用 Gin 的自动尾斜杠重定向：未匹配路径走正常中间件，需要重定向时请显式注册路由。
- 使用 `WithMiddleware` 自定义顺序或替换链。由 Forge 托管监听时，`WithShutdownHook` 可处理 WebSocket 等被劫持连接。使用 `WithoutListener()` 自行托管时，调用方先排空外部 Server 并清理升级连接，再调用 `app.Shutdown()`。 [Gin 关停顺序](guides/gin.md#健康探针和关停)
- Gin Mode 是上游进程全局设置。配置值非空时必须与进程设置匹配；Forge 不会在每个 App 修改全局模式。
- 实验性的开发 watcher 通过 `dev.Enable(app, opts)` 在 `Start` 前注册，由 App 持有并关闭。默认监听初始配置文件所在目录。用 `Files`、`Dirs`、`Recursive`、`Debounce` 控制范围。 [开发与配置热加载](guides/development.md)
- 默认只允许 logger minimum level 热更新；明确注册为动态的业务 Section 可通过新快照读取。
  模块可以实现 `config.ReloadParticipant`。地址、数据库凭据、输出文件和模块启停需要重启。
- 不将数据库原始错误、请求内容、配置真实值或 panic 堆栈返回客户端。
