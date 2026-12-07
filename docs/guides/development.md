# 开发与配置热加载

[返回使用指南](README.md)

源码变更由外部进程重新编译并重启。配置变更由 dev 构建的 `forge/dev` 监听并尝试热应用。仓库的 Web 模板把两种入口都配置好了。

`forge/dev` 的配置监听接口、`app.config_watch`、`App.RegisterConfigWatcher`、`App.ReloadConfig` 和 `forge.ConfigWatchStarter` 在 `v1.0.0` 属实验范围，计划自包含这些变更的后续版本起纳入稳定兼容承诺。监听和重载由带 `dev` 标签的开发构建提供。[版本和兼容性](../OPERATIONS.md#版本和兼容性)

## 启动开发示例

```sh
cd examples/web-only
make dev
```

`make dev` 使用固定版本 CompileDaemon，编译成功后才替换进程。也可运行 `make dev-air` 使用 Air。改动 `.go` 文件将重新编译。修改 `configs/development/logger.toml` 中 `min_level`，例如改为 `"debug"`，可以观察配置重载日志。手动启动使用 `FORGE_ENV=development GIN_MODE=debug go run -tags=dev ./cmd/server`。[示例开发配置](../../examples/web-only/configs/development) · [示例 Makefile](../../examples/web-only/Makefile)

## 给业务 App 接入 watcher

在 development 的 `app.toml` 配置 `[app]` 的 `config_watch = true`。以下代码保存为 `watch_dev.go`，同时复制模板的 `watch_prod.go`，让生产构建有相同入口。在 `forge.New` 返回后、`Start` 或 `RunContext` 之前调用 `configureWatch(app)` 并检查返回错误。下例的目录应与应用的配置根一致。

```go
//go:build dev

package main

import (
	"time"
	"github.com/RongStudy/forgeGo/forge"
	"github.com/RongStudy/forgeGo/forge/dev"
)

func configureWatch(app *forge.App) error {
	if !app.Settings().ConfigWatch {
		return nil
	}
	return dev.Enable(app, dev.WatchOptions{
		Dirs:     []string{"configs/base", "configs/development"},
		Debounce: 300 * time.Millisecond,
	})
}
```

| `WatchOptions` | 行为 |
|---|---|
| `Files` | 监听指定非隐藏 `.toml` 文件及其父目录相关事件，支持编辑器原子替换 |
| `Dirs` | 监听指定目录下符合条件的 TOML。可与 `Files` 组合 |
| `Recursive` | 默认关闭。开启后发现并订阅新增子目录，配置 Loader 的实际读取范围仍由配置布局决定 |
| `Debounce` | 默认 `300ms`，合并连续写入事件 |
| `OnError` | 可自定义错误回调。保持快速并遵守脱敏要求，避免从回调重入生命周期。默认通过 App 日志输出 |

`Enable` 在没有明确目标时根据初始快照所涉及的目录选择监听范围。希望监听最初为空的普通目录时，显式指定它。命名 HTTP 服务目录由 App 同时纳入监听。`app.config_watch=true` 时如果没有注册 watcher，启动会返回错误。[模板配套入口](../../examples/web-only/cmd/server)

## 哪些修改会生效

每次重载读取完整配置并重新校验。所有修改都通过后才更新快照。任何静态变更、文件缺失、非法配置或参与者准备失败都会保留旧状态。

| 范围 | 处理方式 |
|---|---|
| `logger.min_level` | 现有 logger 原子更新级别 |
| 自定义业务段 | 同时用 `WithSchemas` 注册和 `WithDynamicSections` 声明。消费方按需重新从 `app.Config()` 读取 |
| 自定义模块配置 | 模块可实现 `config.ReloadParticipant`，在 `PrepareReload` 准备变更，用 `Commit` / `Rollback` 同步发布或撤销 |
| `server`、`database`、`redis`、`httpclient`、日志输出等静态字段 | 保存配置后重启，或者先撤销静态改动，再应用同批动态改动 |

开发中可调用 `app.ReloadConfig(ctx)` 手工触发，读取 `app.Config().Version()` 观察成功发布。同值覆盖改变来源时也会发布快照，`Source(key)` 会反映新的来源。关闭 App 时由框架先停止 watcher，再关闭模块。独立配置工具可以使用 `dev.Watch(ctx, opts, reload)`，启动前先加载配置，回调中重新加载完整集合，结束时由调用方 `Close()`。`CloseContext` 用于限制等待时长。

## 排障与验证

遇到 `ErrDevelopmentFeatureUnavailable` 时同时确认 build tag、环境和 `dev.Enable`。没有版本变化时看当前环境、监听目录、配置来源优先级及重载日志。保存到低优先级层时也可能因当前环境或环境变量覆盖而保持有效配置值。

```sh
go test ./forge/dev
go test -race -tags=dev ./forge/dev ./forge/modules/logger ./forge/modules/httpclient
```
