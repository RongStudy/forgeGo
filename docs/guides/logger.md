# 日志模块

[返回使用指南](README.md)

`forge/modules/logger` 初始化并持有 `toolkit/logger.Logger`。在 `forge.WithModules` 中注册 `logmodule.New()`，业务从已初始化的 App 调用 `logmodule.Get(app)`。名称和配置段均为 `logger`。模块添加 `service` 和 `environment` 字段，并把 `app.Log` 事件转发到日志模块。模块未启用或尚未发布时，`app.Log` 使用当前 App 的 fallback logger。

## 记录结构化事件

```go
package audit

import (
	"context"

	"github.com/RongStudy/forgeGo/forge"
	logmodule "github.com/RongStudy/forgeGo/forge/modules/logger"
	logkit "github.com/RongStudy/forgeGo/toolkit/logger"
	"go.uber.org/zap"
)

func ItemLoaded(ctx context.Context, app *forge.App, id string) error {
	l, err := logmodule.Get(app)
	if err != nil {
		return err
	}
	l = l.Named("catalog").With(zap.String("component", "repository")).WithContext(ctx)
	l.Info("item loaded", zap.String("item_id", id))
	l.Lazy(logkit.DebugLevel, "query plan sampled", func() []logkit.Field {
		return []logkit.Field{zap.String("item_id", id)}
	})
	return nil
}
```

`With`、`Named`、`WithContext` 返回派生 logger，共享输出和级别。`Enabled(level)` 可在计算昂贵字段前判断阈值。`Raw()` 返回 `*zap.Logger`，适合接入接受原生 Zap 的库。Toolkit 的 `DPanic`、`Panic`、`Fatal` 和默认 Raw hook 都只记录事件，进程退出由调用方负责。[请求关联](logcontext.md)

## 配置 `logger.toml`

| `[logger]` 字段 | 默认值 | 用途 |
|---|---|---|
| `enabled` | `true` | 注册后默认启用 |
| `min_level` | `info` | `trace` → `debug` → `info` → `warn` → `error` → `dpanic` → `panic` → `fatal`，输出大于等于阈值的日志 |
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
filename = "./logs/app.log"
max_size_mb = 100
max_backups = 10
max_age_days = 7
compress = true
local_time = false
```

文件路径相对于进程工作目录。默认文件参数为 `100` MB、保留 `10` 个备份和 `7` 天，压缩及本地轮转时间均默认关闭。保留数或天数设置 `0` 会取消对应限制。轮转和压缩同步执行，正在触发轮转的写入会承担相应延迟。同一活动文件应只有一个写入拥有者。

内置环境绑定为 `FORGE_LOGGER_MIN_LEVEL`、`FORGE_LOGGER_OUTPUT`、`FORGE_LOGGER_FILENAME`。开发热加载支持 `min_level`。同一次变更若包含输出路径等静态字段，整次重载会失败并保留旧级别。进程内也可用 `SetMinLevel` 修改当前 logger 实例。

## 独立使用

在独立工具中用 `logkit.New(logkit.DefaultConfig())` 创建，持有者在结束时调用 `Close()`。`CloseContext(ctx)` 限制等待文件清理的时间。文件清理可能在超时返回后继续，后续可再调用 `Close()` 等待结果。`WithOutput(stdout, stderr)` 支持传入测试缓冲区或自有输出，输出由调用方负责它的 `Close`。Forge 模块同样接受该选项。

结构化字段中的已知敏感键会被递归屏蔽。消息、错误字符串和非标准敏感键需要调用方先处理。保留一个可识别的错误类别或业务事件名，通常就足以关联故障。App 管理模块拥有的 logger，handler 和派生 logger 只借用。

| 现象 | 检查 |
|---|---|
| `Debug` 或 `Trace` 没有输出 | 检查 `min_level`、环境覆盖和热加载是否成功 |
| 文件输出初始化失败 | 核对进程工作目录、路径权限和活动文件的唯一拥有者 |
| 每隔一段时间写入变慢 | 检查正在触发的轮转、保留清理和压缩 |
| 停机清理返回错误 | 检查磁盘空间、目录权限和备份名称冲突 |

运行 `go test -race ./toolkit/logger/... ./forge/modules/logger`。更详细的原生 Zap 和关闭说明见 [Toolkit Logger](../../toolkit/logger/README.md)。
