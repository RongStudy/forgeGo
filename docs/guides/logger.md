# 日志模块

[返回使用指南](README.md)

在 `forge.WithModules` 中注册 `logmodule.New()`。Forge 在 HTTP 入口和模块生命周期的 Context 中绑定当前 App。自行托管 Gin 时，用 `ginmodule.HTTPHandler(app)` 取得带绑定的入口。业务函数接收标准 `context.Context` 时，可用 `forge.FromContext(parent)` 取得带日志方法的 `forge.Context`，然后直接调用 `ctx.Info(...)`。日志自动添加 `service`、`environment` 和 Context 中已有的请求及追踪 ID。日志模块未启用或尚未发布时，使用当前 App 的 fallback logger。

## 记录结构化事件

```go
package audit

import (
	"context"
	"log/slog"

	"github.com/RongStudy/forgeGo/forge"
)

func ItemLoaded(ctx forge.Context, id string) {
	ctx.Debug("loading item", slog.String("item_id", id))
	ctx.Trace("item lookup finished", slog.String("component", "repository"))
	ctx.Info("item loaded", slog.String("item_id", id))
}

func ItemLoadedFromRequest(parent context.Context, id string) {
	ctx := forge.FromContext(parent)
	ctx.Info("item loaded", slog.String("item_id", id))
}
```

原生 Gin handler 可以把 `c.Request.Context()` 传入业务函数。`context.WithTimeout` 和 `context.WithoutCancel` 等标准派生操作也会保留 App 绑定。独立任务可在入口处用 `app.Context(parent)` 建立绑定。未绑定 App 的 Context 上，`forge.FromContext(parent).App()` 返回 `nil`，日志方法不输出事件。需要接入原生 Zap 时，使用 `logmodule.Get(app)` 和 `Raw()`。`DPanic`、`Panic` 和 `Fatal` 调用只记录事件。[Forge Context](app.md#统一请求与任务-context) · [请求关联](logcontext.md)

## 配置 `logger.toml`

| `[logger]` 字段 | 默认值 | 用途 |
|---|---|---|
| `enabled` | `true` | 注册后默认启用 |
| `min_level` | `info` | `debug` → `trace` → `info` → `warn` → `error` → `dpanic` → `panic` → `fatal`。`debug` 输出全部，`trace` 过滤 DEBUG |
| `format` | `json` | 可选 `console`，本地阅读方便 |
| `output` | `stdout` | `stdout`、`stderr`、`file` 或 `both`。`both` 为 stdout 和文件 |
| `caller` | `false` | 追加代码调用点 |
| `stacktrace_level` | `error` | 达到阈值记录栈。空值或 `none` 关闭 |
| `time_format` / `timezone` | RFC3339Nano / `UTC` | Go 时间布局和时区名 |

使用 `file` 或 `both` 时设置 `[logger.file]`。

```toml
[logger]
output = "both"
min_level = "info"

[logger.file]
filename = "./logs/app-{YmdH}.log"
max_size_mb = 0
max_backups = 10
max_age_days = 7
compress = true
local_time = false
```

文件路径相对于进程工作目录。模板占位写在文件名中。以 UTC 2026 年 11 月 27 日 14 时为例。

| `filename` | 实际文件名 | 轮转粒度 |
|---|---|---|
| `./logs/app-{YmdH}.log` | `app-2026112714.log` | 小时 |
| `./logs/app-{Ymd}.log` | `app-20261127.log` | 天 |
| `./logs/app-{Ym}.log` | `app-202611.log` | 月 |
| `./logs/app-{Y-m-d-H}.log` | `app-2026-11-27-14.log` | 小时。也支持 `{Y-m-d}`、`{Y-m}` |
| `./logs/app.log` | `app.log` | 按大小 |

日历轮转在新周期写入第一条日志时执行。使用日历模板时，每次打开 Writer 后的首次写入也会清理和压缩历史文件。`local_time` 默认 `false`，按 UTC 切分。设为 `true` 时使用系统本地时区。同一进程里时钟回拨时继续写当前周期。`logger.timezone` 控制日志记录的时间戳显示。

`max_size_mb` 默认 `100`，配置为正数时允许在同一周期内按大小再分片。采用日历模板时可设为 `0`，仅按时间轮转。`max_backups` 默认保留 `10` 个历史文件，`max_age_days` 默认 `7` 天，任一设为 `0` 取消对应限制。完整周期文件的保留天数从该周期结束起算。压缩和清理在轮转时同步执行。同一日志系列应由单个进程管理。

内置环境绑定为 `FORGE_LOGGER_MIN_LEVEL`、`FORGE_LOGGER_OUTPUT`、`FORGE_LOGGER_FILENAME`。开发热加载支持 `min_level`。同一次变更若包含输出路径等静态字段，整次重载会失败并保留旧级别。进程内也可用 `SetMinLevel` 修改当前 logger 实例。

## 独立使用

在独立工具中用 `logkit.New(logkit.DefaultConfig())` 创建，直接调用 `l.DebugContext(ctx, msg)`、`l.TraceContext(ctx, msg)` 或 `l.LogContext(ctx, level, msg)`。持有者在结束时调用 `Close()`。`CloseContext(ctx)` 限制等待文件清理的时间。文件清理可能在超时返回后继续，后续可再调用 `Close()` 等待结果。`WithOutput(stdout, stderr)` 支持传入调用方拥有的输出，Forge 模块也接受该选项。

结构化字段中的已知敏感键会被递归屏蔽。消息、错误字符串和非标准敏感键需要调用方先处理。保留一个可识别的错误类别或业务事件名，通常就足以关联故障。App 管理模块拥有的 logger，handler 和派生 logger 只借用。

| 现象 | 检查 |
|---|---|
| `Debug` 或 `Trace` 没有输出 | 检查 `min_level`、环境覆盖和热加载是否成功 |
| 文件输出初始化失败 | 核对进程工作目录、路径权限和活动文件的唯一拥有者 |
| 每隔一段时间写入变慢 | 检查正在触发的轮转、保留清理和压缩 |
| 停机清理返回错误 | 检查磁盘空间、目录权限和备份名称冲突 |

运行 `go test -race ./toolkit/logger/... ./forge/modules/logger`。更详细的原生 Zap 和关闭说明见 [Toolkit Logger](../../toolkit/logger/README.md)。
