# Forge：Go Application Framework 设计规范

- 文档版本：1.0
- 对应总体设计：`DESIGN.md`
- 对应基础组件：`TOOLKIT_DESIGN.md`
- 定位：基于 Gin 的应用框架，装配 Toolkit 并管理业务应用生命周期


## Go 版本基线

Forge Framework 与 Toolkit 统一使用 Go 1.26：

- `go.mod` 的最低版本声明必须为 `go 1.26.0`。
- 仓库开发、发布构建和主 CI 使用 Go `1.26.11`。
- 根模块建议设置 `toolchain go1.26.11`。若未来拆分多个 Module，各模块必须分别声明 `go 1.26.0`。
- 新增依赖必须兼容 Go 1.26；不得引入要求 Go 1.27 或更高版本的依赖。
- 不使用 Go 1.27+ 才提供的 API；Go 1.26 新特性只有在确实改善实现且不降低可维护性时才采用。
- CI 显式安装并输出 `go version`。主 CI 使用 Go 1.26.11 执行格式化、测试、Race Detector 和构建，最低版本任务使用 Go 1.26.0 执行默认和 `dev` 的构建、测试与 `go vet`。

推荐 `go.mod`：

```go
module github.com/RongStudy/forgeGo

go 1.26.0

toolchain go1.26.11
```

Module Path 与 GitHub 仓库一致，保留 `RongStudy/forgeGo` 的大小写。

## 1. Forge 的职责

Forge 是一个 Go Library，不是可执行 CLI。业务项目通过 Go Module 引入 Forge，在自己的 `main.go` 中创建 App、注册模块、注册路由并运行应用。

Forge 的核心价值：

- 统一应用入口和 Bootstrap。
- 统一 TOML 配置加载及模块配置注入。
- 统一模块注册、依赖检查和启动顺序。
- 统一 HTTP Server、后台任务和外部资源生命周期。
- 统一 Logger、Database、Redis 等依赖访问方式。
- 开发构建中提供可选配置 watcher；生产构建中剔除开发专用实现。
- 让业务开发者直接编写 Handler、Service、Repository，不重复写基础设施装配代码。

Forge 不隐藏 Gin、GORM、go-redis 的原生能力。业务项目可通过 `app.Gin()`、`app.DB()`、`app.Redis()` 等入口取得原生对象，但必须明确处理组件未启用的错误。

实现采用各 Adapter 包的类型化 `Get(app)`（以及 `gorm.SQLDB(app)`）或 Core 的
`forge.Get[T]`，而非让 Core 直接依赖第三方组件。可编译的实际 API 见 [快速开始](QUICKSTART.md)。

---


---

## 2. 公共 API 设计原则

- 所有 App 都是独立实例；默认不提供全局 Default App。
- 所有选项都通过构造参数显式传入。
- `New` 只负责解析选项、加载/验证配置和组装模块，不应该偷偷启动服务。
- `Run` 才负责启动并阻塞等待退出。
- 模块不在 `init()` 中注册。
- 不使用反射扫描结构体或目录来自动注入依赖。
- 模块间依赖显式声明。
- 对底层原生对象提供只读获取入口；生命周期由 App 所有。
- 启动失败必须返回 error，不在库内部 `os.Exit`。

## 3. 期望使用体验

以下是目标 API 示例，用于指导实现，不要求第一版逐字符照搬；实现者可以做 idiomatic 调整，但要保持“简单、显式、可测试”原则。

### 3.1 main.go

```go
package main

import (
    "log"

    "github.com/RongStudy/forgeGo/forge"
    ginmodule "github.com/RongStudy/forgeGo/forge/modules/gin"
    logmodule "github.com/RongStudy/forgeGo/forge/modules/logger"
    mysqlmodule "github.com/RongStudy/forgeGo/forge/modules/gorm/mysql"
    redismodule "github.com/RongStudy/forgeGo/forge/modules/redis"

    "my-service/internal/router"
)

func main() {
    app, err := forge.New(
        forge.WithConfigDir("./configs"),
        forge.WithEnvironmentFromEnv("FORGE_ENV"),
        forge.WithModules(
            logmodule.New(),
            mysqlmodule.New(), // 示例选择 MySQL；Forge 不指定数据库
            redismodule.New(),
            ginmodule.New(),
        ),
    )
    if err != nil {
        log.Fatalf("create application: %v", err)
    }

    router.Register(app)

    if err := app.Run(); err != nil {
        log.Fatalf("run application: %v", err)
    }
}
```

业务项目没有 Redis 时，不 import `forge/modules/redis`，也不注册 Redis Module。

### 3.2 路由注册

```go
package router

func Register(app *forge.App) {
    engine, err := app.Gin()
    if err != nil {
        panic(err) // 示例简化；真实业务代码应将错误向上返回
    }

    api := engine.Group("/api/v1")
    api.GET("/health", handler.Health)
    api.GET("/users", handler.ListUsers)
}
```

更推荐的最终接口是让 `app.ConfigureHTTP(func(engine *gin.Engine) error { ... })` 在启动前完成路由注册并返回错误，避免在业务 router 内 panic。具体 API 由 Agent 结合 Module 生命周期设计确定。

### 3.3 访问依赖

目标 API：

```go
engine, err := app.Gin()
db, err := app.GORM()
redisClient, err := app.Redis()
logger := app.Logger()
cfg := app.Config()
```

约束：

- 对未注册或 disabled 的组件返回 `ErrModuleNotRegistered` / `ErrModuleDisabled`。
- 不返回无意义 nil 让业务代码发生 panic。
- `Logger()` 可提供必备默认 Logger；若 Logger Module 未注册，则使用明确的安全 fallback logger。
- GORM 和 Redis 返回原生对象或保留原生对象的 wrapper，不能复制完整 API。
- 文档说明返回对象由 App 管理，业务代码不得自行 Close App 所拥有的底层 Client。

---

## 4. 推荐目录结构

```text
forge/
├── app.go
├── options.go
├── errors.go
├── config.go
├── module.go
├── registry.go
├── dependency.go
├── lifecycle.go
├── container.go
├── shutdown.go
├── health.go
├── module/                      # 模块公共类型/辅助接口
├── modules/
│   ├── gin/
│   │   ├── module.go
│   │   ├── config.go
│   │   ├── server.go
│   │   └── middleware/
│   ├── logger/
│   │   └── module.go
│   ├── database/                  # 不依赖驱动和 ORM
│   ├── gorm/
│   │   └── mysql/                 # 可选的 MySQL 适配器
│   ├── redis/
│   │   └── module.go
│   ├── cron/
│   │   └── module.go
│   └── observability/
│       └── module.go
└── dev/
    ├── watcher.go                # //go:build dev
    ├── watcher_stub.go           # //go:build !dev
    ├── config_watch.go           # //go:build dev
    └── config_watch_stub.go      # //go:build !dev
```

Forge Core 必须保持精简。每个外部能力都由 `modules/*` Adapter 负责，Core 不直接依赖所有第三方库。

---

## 5. Module 接口与依赖管理

### 5.1 Module 设计

推荐基础契约：

```go
type Module interface {
    Name() string
    DependsOn() []string
    Init(ctx context.Context, app *App) error
    Start(ctx context.Context) error
    Stop(ctx context.Context) error
}
```

可以根据实现需要将 `Init` 细化成 `Configure` / `Prepare`，但不要把资源创建、服务启动、资源关闭混在一个方法中。

职责约定：

- `Name`：全局唯一模块名称，例如 `logger`、`database`、`redis`、`gin`。
- `DependsOn`：明确声明硬依赖模块。
- `Init`：读取模块配置、校验配置、创建资源、准备路由，不启动长期运行的 Listener/Worker。
- `Start`：启动 HTTP Server、Cron、Worker 等服务。
- `Stop`：停止并释放模块自己拥有的资源。

### 5.2 依赖规则

例如：

```text
logger  → 无硬依赖
 database → logger（如果 DB 内部日志必须使用 App Logger）
 redis    → logger（如果 Redis Hook 使用 App Logger）
 gin      → logger
 cron     → logger
```

不要让 Gin 强制依赖 Database 或 Redis；HTTP 服务可以在不连接数据库的情况下启动。

依赖解析要求：

- 校验重复模块名。
- 校验依赖模块是否注册。
- 检测循环依赖并输出依赖环路径。
- 使用稳定的拓扑排序；相同依赖层级保持注册顺序，保证可预测。
- 依赖模块先 Init/Start。
- Stop 顺序与成功 Start 顺序相反。

### 5.3 模块启用规则

模块状态有：

- `NotRegistered`：业务项目没有导入/注册模块。
- `RegisteredDisabled`：已注册，但 TOML enabled=false。
- `Enabled`：已注册且配置启用。
- `Ready`：Init/Start 成功。
- `Failed`：初始化/启动失败。
- `Stopped`：关闭完成。

如果配置显示组件 enabled=true 但没有注册对应 Module，必须启动失败并提示：`module redis is enabled in configuration but is not registered`。

如果 Module 已注册但 enabled=false，则跳过资源创建。模块的依赖检查要基于最终启用模块集合；若已启用模块硬依赖一个 disabled 模块，应报错。

### 5.4 生命周期状态机

```text
New
 ↓
ConfigLoaded
 ↓
ModulesRegistered
 ↓
DependenciesResolved
 ↓
Initialized
 ↓
Running
 ↓
Stopping
 ↓
Stopped
```

任何中途失败进入 Failed，然后对已成功初始化的模块执行逆序回滚。状态迁移要加锁或保证只由单个生命周期 Goroutine 操作，避免 Start/Stop 并发调用导致竞态。

### 5.5 回滚与关闭

- 每个模块 Init 成功后登记资源所有权和回滚回调。
- 后续模块 Init 失败时，已成功模块按逆序 Stop/Close。
- Stop 幂等。
- Shutdown 有总超时，单个模块关闭也受 context 约束。
- 关闭阶段错误使用 `errors.Join` 或等效机制聚合，不能覆盖第一个错误后忽略其他错误。
- 不允许模块在 Stop 中无限等待后台 Goroutine。

---

## 6. Config 集成

### 6.1 配置职责

Forge 负责：

- 确定配置根目录和 environment。
- 调用 Toolkit Config Loader。
- 将加载结果提供给各 Module。
- 在启动时做全量验证。
- 在开发模式下将配置 watcher 接到 Config Reload 流程。

每个 Module 只读取自己的配置段/文件，不自行遍历文件系统或重复解析 TOML。

### 6.2 配置文件布局

```text
configs/
├── base/
│   ├── app.toml
│   ├── server.toml
│   ├── logger.toml
│   ├── database.toml
│   └── redis.toml
├── development/...
├── test/...
└── production/...
```

### 6.3 模块配置接口

模块应通过统一 Config Snapshot 读取强类型配置，例如：

```go
var cfg database.Config
if err := app.Config().Decode("database", &cfg); err != nil {
    return fmt.Errorf("decode database config: %w", err)
}
```

### 6.4 配置校验

- 配置加载和环境解析发生在 Module Init 之前。无 `dev` 标签的构建拒绝 `development`，包括通过选项或环境变量显式选择时；配置预检使用相同的规则。
- 启用模块必须有足够配置。
- 未知字段严格报错。
- Config Snapshot 发布后按不可变对象处理。
- 密码等敏感值在错误与日志中脱敏。

---

## 7. Gin Module

### 7.1 职责

Gin Module 负责创建 Gin Engine、配置 Gin Mode、中间件、HTTP Server、监听和优雅关闭。它必须将 Gin 包装为标准 `net/http` Server，并允许业务项目取得 `*gin.Engine`。

### 7.2 Server 配置

Gin Mode 为上游进程全局设置。Forge 不在每个 App 中修改它；非空 `server.mode` 必须与
`GIN_MODE` 或业务进程初始化时明确设置的 Gin Mode 相符。

```toml
[server]
enabled = true
network = "tcp"
addr = ":8080"
mode = "debug"                 # debug | release | test
read_timeout = "10s"
read_header_timeout = "5s"
write_timeout = "30s"
idle_timeout = "60s"
max_header_bytes = 1048576
shutdown_timeout = "15s"
trusted_proxies = []
```

如支持 TLS，证书和密钥路径属于部署配置；生产密钥由挂载文件/密钥服务提供，不进 Git。

### 7.3 内置 Middleware

第一版至少提供：

1. Recovery：panic 恢复和 stack 记录。
2. Request ID：接收可信请求 ID 或生成新的 ID，并写入响应 Header。
3. Access Log：method、path、status、latency、request_id；敏感 Header/Query 需屏蔽。
4. CORS：可配置，默认不使用 `*` + credentials 的危险组合。
5. Real IP：只信任配置的代理网段，不直接信任任意 `X-Forwarded-For`。
6. Timeout（可选）：明确区分 HTTP Server timeout 与 Handler context timeout。

中间件应允许业务项目调整顺序、追加和禁用，不允许把所有中间件固定死。

### 7.4 Server 生命周期

- `Init`：创建 Engine、注册 Forge 中间件和业务路由。
- `Start`：创建 Listener 并启动 `http.Server.Serve` Goroutine。
- `Stop`：先停止接收新请求，再在 `server.shutdown_timeout` 内调用 `http.Server.Shutdown(ctx)`。超时后调用 `Close` 取消剩余连接，并在 `app.shutdown_timeout` 的剩余预算内等待已接纳的 handler 返回；总预算耗尽时记录等待错误，再继续逆序清理其他模块。
- 将 `http.ErrServerClosed` 视为正常退出。
- WebSocket/hijacked connections 如有使用，必须通过业务注册的 shutdown hooks 单独通知和清理。
- `WithoutListener()` 只装配 HTTP Handler。外部 Server 由调用方先排空普通请求并清理被劫持的连接，再关闭 App。`WithShutdownHook` 仅用于 Forge 托管监听。

---

## 8. Logger Module

Logger Module 负责读取 `logger.toml`，创建 Toolkit Logger 并在 Stop 阶段关闭。业务在入口调用 `app.Context(parent)` 后，可以使用 `ctx.Debug`、`ctx.Trace` 等方法，原生数据库和 HTTP API 也接受该 Context。文件输出同步执行大小或日历轮转，关闭时聚合尚未报告的维护错误。

要求：

- Logger 应在其他会输出日志的 Module 之前初始化。
- Logger 为默认必需基础设施；如果未注册，Core 可以使用标准库 fallback，但必须在启动 banner 中明确提示。
- 运行期读取 `min_level` 并实现 TRACE 阈值。
- 开发配置可用 console；生产默认 JSON。
- 配置热加载默认只热更新 `min_level`。其他变更若不支持，应报告需要重启。
- 日志关闭必须在 HTTP Server、Cron、Database、Redis 等依赖 Logger 的模块关闭之后执行。

---

## 9. Database / GORM Module

职责：

- `forge/modules/database` 接收业务提供的 opener，管理底层 `*sql.DB`。`forge/modules/gorm` 可再接收显式方言，并绑定到同一个池，暴露 `*gorm.DB` 和 `*sql.DB`。
- 两种默认选项使用 `[database]`。同一 App 可以通过 `NewNamed` 注册多个独立的 `[database_<name>]` 连接。`enabled=false` 时跳过 opener。具体驱动和方言由程序装配决定。
- 两种选项都支持启动 Ping、readiness、失败回滚和 Stop 时关闭池。MySQL 通过独立包 `forge/modules/gorm/mysql` 选择；Forge Core 不导入其中任何适配器。
- 不用 `database/sql` 的客户端可通过业务自定义 Module 接入。

Forge 不负责自动迁移业务表。迁移脚本和执行策略由业务项目维护。

---

## 10. Redis Module

职责：

- 默认实例使用 `redis.toml` 的 `[redis]`，可借助 `NewNamed` 为每个业务实例注册独立的 `redis_<name>.toml` 和 `[redis_<name>]`。具名实例不依赖默认实例。
- disabled 时不创建 Client。
- enabled 时创建并按配置 Ping。
- 通过 `Get` 或 `GetNamed` 暴露 App 所有的原生 `redis.UniversalClient`。
- 每个启用实例单独参加 readiness，`health_required` 决定该实例是否阻断就绪。实例的配置变更需要重启。
- 按模块生命周期关闭各自的 Client。启动失败时回滚先前已创建的实例。

---

## 11. Dev Module：开发期专属能力

### 11.1 总原则

`forge/dev` 是可选开发辅助包，不是 Forge 默认运行时能力。业务项目只在开发环境构建中显式 import 并调用它。

`dev` Build Tag 用于选择开发实现：

- `//go:build dev`：包含 fsnotify watcher、配置重载连接和开发诊断。
- `//go:build !dev`：不包含 watcher 实现；API 可返回 `ErrDevelopmentFeatureUnavailable`。

Air 独立负责源码变更后重新编译和重启。Forge 不自己启动 `go build`，不在运行服务里实现一个“编译守护进程”。

### 11.2 配置 Watch API

实际实现入口是 `dev.Enable(app, dev.WatchOptions{...})`，在启动前显式接入 App。
以下为等价语义的初始 API 示意，可运行版本见 `examples/web-only/cmd/server/watch_dev.go`。

建议形态：

```go
type WatchOptions struct {
    Files     []string
    Dirs      []string
    Recursive bool
    Debounce  time.Duration
}

func (app *App) EnableDevConfigWatch(opts WatchOptions) error
```

业务可选择：

```go
app.EnableDevConfigWatch(forge.WatchOptions{
    Files: []string{
        "configs/development/logger.toml",
        "configs/development/server.toml",
    },
    Debounce: 300 * time.Millisecond,
})
```

或者：

```go
app.EnableDevConfigWatch(forge.WatchOptions{
    Dirs: []string{"configs/development"},
    Recursive: true,
    Debounce: 300 * time.Millisecond,
})
```

对目录监听只处理符合规则的 `.toml` 文件；监听某个文件时实际监控父目录，再按清洗后的绝对路径过滤目标文件。防止编辑器原子替换保存导致 watcher 丢失。

### 11.3 热加载边界

默认允许：

- Logger min_level。
- 明确声明动态的业务配置。
- 可安全重注册的 Cron 表达式（实现后才允许）。

默认不允许无缝热更新：

- HTTP Listen 地址/端口、TLS Listener。
- Gin Mode 和启动期 Middleware 拓扑。
- DB DSN/账号。
- Redis Endpoint/认证。
- Logger 文件路径/轮转 Writer。

不支持热加载的配置变化应给出“配置已检测到，但该字段需重启才能生效”的警告，不得悄悄假装成功。

---

## 12. 统一健康检查

App 提供：

- `/health/live`：进程是否存活。
- `/health/ready`：必要依赖是否已就绪。

要求：

- liveness 不应因为数据库短暂故障而导致无限重启，除非用户明确配置。
- readiness 汇总已启用且标记为 required 的 Module 健康状态。
- 组件健康检查同时受单项与总预算约束。先检查必需组件，再检查可选组件。报告提供检查状态与耗时。
- 健康接口不暴露 DSN、密码或内部拓扑细节。

端点路径允许业务覆盖。

---

## 13. 错误处理与响应规范

Forge Core 定义基础错误类型，例如：

- `ErrModuleNotRegistered`
- `ErrModuleDisabled`
- `ErrModuleDependencyMissing`
- `ErrDevelopmentFeatureUnavailable`
- `ErrAppAlreadyRunning`
- `ErrAppNotRunning`

HTTP API Response Helper 可作为可选 Toolkit/Forge Extension，不强迫所有业务统一使用某一种响应 JSON。统一错误映射应允许业务注册 Error Handler。

不得把数据库原始错误、panic stack、文件路径和内部配置细节直接返回给外部客户端。

---

## 14. 开发与生产构建方式

### 14.1 `.air.toml`（业务项目）

```toml
root = "."
tmp_dir = "tmp"

[build]
cmd = "go build -tags=dev -o ./tmp/server-next ./cmd/server && mv ./tmp/server-next ./tmp/server"
entrypoint = ["./tmp/server"]
# Only Go source triggers a rebuild. TOML changes are handled by Forge dev watcher.
include_ext = ["go"]
exclude_dir = [".git", "tmp", "bin", "vendor", "logs", "coverage", "node_modules"]
exclude_regex = ["_test.go$", "\\.swp$", "~$"]
delay = 500
stop_on_error = false

[log]
time = true
```

字段应根据采用的 Air 版本核对；此处是示意模板，不应盲目复制旧版本配置字段。Air 官方 README：<https://github.com/air-verse/air>。

可复制模板以 `make dev` 使用 CompileDaemon 保证构建失败不打断当前进程；可选 `make dev-air`
可能重启最近一次成功构建的二进制。两者都不进入运行时依赖图，参见 [示例](../examples/README.md)。

### 14.2 Makefile（业务项目）

```makefile
.PHONY: dev run build test test-dev

dev:
	go tool air

run:
	go run ./cmd/server

build:
	go build -trimpath -ldflags="-s -w" -o ./bin/server ./cmd/server

test:
	go test ./...

test-dev:
	go test -tags=dev ./...
```

推荐在业务项目中将固定版本 Air 声明为 Go tool dependency（Go 1.25+ 可使用 `go get -tool github.com/air-verse/air@<pinned-version>`，之后执行 `go tool air`），也可在开发机全局安装 Air。Air 是外部开发工具，不是 Forge CLI；Forge 不提供安装器、不下载 Forge 自身二进制。

### 14.3 生产要求

- 生产构建不带 `dev` Build Tag。
- 生产运行环境只复制应用二进制和必要生产配置/证书，不复制 `.air.toml`、`tmp/`、`dev` 脚本。
- 生产构建不得调用 fsnotify watcher。
- 生产配置不允许启用 config watch；如果启用，应拒绝启动。
- 开发构建不能用于生产发布。

---

## 15. Forge 验收标准

- 最小 App 不注册 DB/Redis 也能启动 Gin Server。
- 配置 enabled 与模块注册状态冲突时给出明确错误。
- 模块依赖缺失、循环依赖可被检测。
- Init/Start 失败能够逆序回滚。
- Stop 逆序调用、幂等且有超时。
- Gin Server 收到 SIGTERM 后优雅关闭。
- Logger 最后关闭。
- 配置单文件/目录监听在 `-tags=dev` 下工作。
- 生产构建中 `forge/dev` watcher 使用 stub，不含 fsnotify 引用或 watcher 逻辑。
- 业务项目通过 Toolkit/Forge API 获得底层原生对象。
- 不要求 Forge CLI 或下载 Forge 二进制。

---

## 16. 参考资料

- Gin：<https://github.com/gin-gonic/gin>
- Go net/http Shutdown：<https://pkg.go.dev/net/http#Server.Shutdown>
- Air：<https://github.com/air-verse/air>
- fsnotify：<https://github.com/fsnotify/fsnotify>
- Go Build Constraints：<https://go.dev/src/go/build/doc.go>
