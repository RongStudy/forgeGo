# Forge App 与生命周期

[返回使用指南](README.md)

`forge` 包负责装配和运行一个 App。每个 App 持有一组独立的模块实例。业务通常在 `main` 里选配置根、组装模块并调用 `RunContext`。测试和需要主动管理生命周期的程序可以分别调用 `Start`、`Wait` 和 `Shutdown`。

## 启动一个应用

从空目录开始，请先运行仓库首页的 `web-only` 入门命令。下面展示在已有业务模块里手写 `cmd/server/main.go` 的方式。准备实际存在的 `configs` 目录，并以 `FORGE_ENV=production GIN_MODE=release go run ./cmd/server` 启动。使用代码默认值时，配置目录可以为空。 [可复制的入门命令](../../README.md#首次运行-http-应用)

```go
package main

import (
	"context"
	"log"
	"net/http"

	"github.com/RongStudy/forgeGo/forge"
	ginmodule "github.com/RongStudy/forgeGo/forge/modules/gin"
	logmodule "github.com/RongStudy/forgeGo/forge/modules/logger"
	"github.com/gin-gonic/gin"
)

func main() {
	ctx := context.Background()
	server := ginmodule.New(ginmodule.WithRoutes(func(a *forge.App, e *gin.Engine) error {
		e.GET("/", func(c *gin.Context) {
			c.JSON(http.StatusOK, gin.H{"service": a.Settings().Name})
		})
		return nil
	}))
	app, err := forge.NewContext(ctx, forge.WithConfigDir("configs"),
		forge.WithModules(logmodule.New(), server))
	if err != nil {
		log.Fatal(err)
	}
	if err := app.RunContext(ctx); err != nil {
		log.Fatal(err)
	}
}
```

## 配置入口

- `WithConfigDir` 默认 `configs`，指向含 `base` 和环境子目录的**根目录**。普通配置文件按领域命名，例如 `base/server.toml` 存放 `[server]`。
- 环境选项按传入顺序应用。默认读取 `FORGE_ENV`；`WithEnvironment(config.Production)` 显式选环境，`WithEnvironmentFromEnv("APP_ENV")` 则清除先前的显式选择，改读 `APP_ENV`。两者一起使用时，把 `WithEnvironment` 放在后面可固定环境。`test` 和 `production` 在两种构建中均可用；`development` 仅限 `dev` 构建，且该构建在读取的变量未设置时默认选择它。读取到空变量值时报错。
- `WithOverrides` 接收嵌套 map。`WithBindings` 绑定指定环境变量到完整键路径。优先级是模块默认值 → `base` → 当前环境 → 已绑定环境变量 → 程序覆盖。
- `WithSchemas` 注册业务配置结构体，例如 `map[string]any{"billing": BillingConfig{}}` 对应 `billing.toml` 的 `[billing]`。`WithValidators` 添加跨段校验，`WithSensitiveKeys` 声明额外敏感字段，`WithDynamicSections` 选择可在开发时更新的业务段。[Schema 与快照](../../toolkit/config/README.md)
- `WithFallbackLogger` 指定当前 App 的 `*slog.Logger`。未提供时，Forge 在日志模块不可用期间使用 JSON/stderr。

| `[app]` 字段 | 默认值 | 用途 |
|---|---|---|
| `name` | `forge-app` | 服务名称，必填 |
| `version` | 空 | 业务版本字符串，由调用方设置 |
| `shutdown_timeout` | `15s` | 逆序关停的总预算 |
| `health_timeout` | `2s` | 每个模块的 readiness 探针预算，同时受调用方 Context 约束 |
| `health_total_timeout` | `5s` | 单次 readiness 的总预算。先检查必需模块，再用剩余预算检查可选模块 |
| `config_watch` | `false` | 实验性。设为 `true` 时要求在 development 的 `dev` 构建中显式注册 watcher。 |

`app.Settings()` 读取静态 App 设置。`app.Config()` 返回当前不可变快照。用 `Decode` 读业务配置，用 `Source` 查覆盖来源，用 `Redacted` 生成诊断视图。模块引入分为三个步骤。导入包决定构建依赖，`WithModules` 决定实例归属，配置的 `enabled` 决定是否初始化。未注册内置模块时可以省略其配置段，或只留 `enabled = false`。

### 配置预检

在 CI 或部署检查中用 `forge.Preflight(ctx, keys, opts...)`，传入与应用启动相同的 Forge Options。报告包括所选环境、已注册模块及启用状态、实际启动顺序、所查配置键是否存在和它的来源。报告只输出元数据。预检也会运行已启用模块的 `forge.PreflightModule` 检查，例如核对 `server.mode` 与 Gin 进程模式是否一致，或确认命名 HTTP 服务使用的凭据绑定已注册。无效配置可用 `errors.As` 读取 `*config.Error` 的来源与路径。连接、证书文件加载和端口占用由启动阶段验证。

在仓库根目录运行 Web 示例的预检，`-config-key` 可重复使用。

```sh
GIN_MODE=release FORGE_ENV=production FORGE_CONFIG_DIR=examples/web-only/configs \
  go run ./examples/web-only/cmd/server -check-config \
  -config-key server.addr -config-key logger.min_level
```

## 启动与关停

| 方法 | 何时使用 | 行为 |
|---|---|---|
| `New` / `NewContext` | 组合根或测试 setup | 读取严格配置、注册模块并解析依赖，返回 `StateNew` |
| `Run` / `RunContext` | 主程序 | 启动后等待 SIGINT、SIGTERM、根 Context 取消或关键服务失败，随后关停并返回错误结果 |
| `Start(ctx)` | 测试、嵌入或自行编排 | 先完成所有 `Init`，再按同顺序 `Start`。传入的 Context 也是服务的生命周期父 Context |
| `Wait(ctx)` | 手动管理生命周期 | 等关键错误、取消或停止。随后由调用方调用 `Shutdown` 释放资源 |
| `Shutdown(ctx)` | 手动释放 | 调用方 Context 控制等待时间。关停一经受理就会继续，在拿到生命周期锁后使用 `app.shutdown_timeout`，先关 watcher，再逆序 `Stop`。重复调用等待同一次清理 |
| `State()` / `Done()` | 状态观测 | `Done` 在正常关停或启动回滚完成后关闭。终态 App 需重新构造才能启动 |

依赖先初始化、后关闭。同深度保留注册顺序。初始化或启动失败时，Forge 逆序停止所有已尝试初始化的模块，包括部分完成的模块。手动 `Start` 后用有效的 Context 发起 `Shutdown`。如果等待超时，可通过 `Done()` 等待清理完成，或再次调用 `Shutdown` 获取最终错误。

自行托管 HTTP Server 时，先完成外部 Server 的关停，再调用 `app.Shutdown()`。 [Gin 外部 Server 关停顺序](gin.md#外部-http-server)

## 编写业务模块

实现 `Name()`、`DependsOn()`、`Init(context.Context, *forge.App)`、`Start(context.Context)`、`Stop(context.Context)`。模块名使用小写 snake case，在 App 内唯一。

1. 在 `DependsOn` 返回硬依赖模块名。依赖未注册或已禁用会报错。实现 `OptionalDependsOn` 可让已登记且已启用的依赖排在前面。
2. 在 `Init` 从快照读配置，准备资源并调用 `app.Provide(m.Name(), resource)`。使用 `forge.Get[T](app, "模块名")` 取前置模块的资源，使用方借用句柄。
3. 在 `Start` 拉起任务或监听。在后台发现关键服务意外退出时可用 `app.Fail(m.Name(), err)` 通知交给 App 处理。临时的下游故障可以用 `HealthModule` 反映到 readiness。
4. 在 `Stop` 停止接单、释放资源。回调需要响应 Context，能处理部分初始化，并允许重复关闭。生命周期回调内避免调用同一 App 的生命周期方法。
5. 如果需要可开关的 TOML 配置，实现 `ConfiguredModule`，注册带 `enabled` 布尔字段的 `ConfigSpec`。没有配置接口的模块显式注册后直接启用。[Module 接口定义](../../forge/module.go)

路由注册时可以获取已初始化的模块句柄。业务模块与 HTTP 都需要同一项硬依赖时，把要求声明在业务模块中，使缺失配置在启动阶段暴露。[Gin 路由与中间件](gin.md)

## 统一请求与任务 Context

Gin 路由可以用 `ginmodule.Handler(app, handler)` 直接为业务 handler 提供 `forge.Context`。后台任务入口仍可用 `app.Context(taskCtx)`。Context 绑定当前 App，保留父 Context 的取消、截止时间和值。业务可以调用 `ctx.Debug("开始查询")`，再把同一个 `ctx` 用于 `pool.QueryContext`、`db.WithContext`、`redis.Get` 或 `httpClient.NewRequest`。`ctx.App()` 返回当前 App。

业务需要单独设置超时时，用 `child, cancel := ctx.WithTimeout(timeout)` 并 `defer cancel()`。子 Context 保留 App 和日志方法。适配器客户端可在组合阶段注入服务，调用时传入 Context。[日志用法](logger.md) · [Gin 路由与测试](gin.md)

## 常见错误和验证

| 错误或现象 | 检查 |
|---|---|
| `ErrModuleNotRegistered` / `ErrModuleDisabled` | 检查模块名、`WithModules` 与 `enabled` |
| `ErrModuleDuplicate` / `ErrModuleCycle` / `ErrModuleDependencyMissing` | 检查相同模块名或配置段是否重复，检查依赖边以及该依赖是否启用 |
| `ErrResourceUnavailable` | 检查资源是否已经发布、类型是否匹配，以及 App 是否已关停 |
| `ErrAppAlreadyRunning` | 同一实例只启动一次，失败或停机后新建 App |
| `ready=false` | 检查 App 是否已完成启动、是否正在停机，再看 `components` 中标记 `required` 的探针 |

```sh
go test ./forge
go test -race -tags=dev ./forge
```
