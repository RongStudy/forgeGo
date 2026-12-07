# Redis 模块

[返回使用指南](README.md)

`forge/modules/redis` 管理单节点 Redis，默认禁用。使用 `forge.WithModules(redismodule.New())` 注册默认实例，再在配置中启用。`redismodule.Get(app)` 返回默认实例的原生 `redis.UniversalClient`。同一个 App 可以另外注册多个具名实例，各自持有连接池。业务命令、key 命名和 TTL 策略由调用方决定。

## 读写缓存

```go
package cache

import (
	"context"
	"errors"
	"time"

	"github.com/RongStudy/forgeGo/forge"
	redismodule "github.com/RongStudy/forgeGo/forge/modules/redis"
	"github.com/redis/go-redis/v9"
)

func Lookup(ctx context.Context, app *forge.App, id string) (value string, found bool, err error) {
	client, err := redismodule.Get(app)
	if err != nil {
		return "", false, err
	}
	value, err = client.Get(ctx, "catalog:item:"+id).Result()
	if errors.Is(err, redis.Nil) {
		return "", false, nil
	}
	return value, err == nil, err
}

func Save(ctx context.Context, app *forge.App, id, value string) error {
	client, err := redismodule.Get(app)
	if err != nil {
		return err
	}
	return client.Set(ctx, "catalog:item:"+id, value, 5*time.Minute).Err()
}
```

实际项目可在业务模块 `Init` 取得客户端并注入服务，或者在 Gin 的路由注册回调中取得。使用请求 Context 控制原生命令预算。客户端由 App 关闭。

## 配置 `redis.toml`

```toml
[redis]
enabled = true
addr = "127.0.0.1:6379"
db = 0
ping_on_start = true
health_required = true
```

| `[redis]` 字段 | 默认值 | 行为 |
|---|---|---|
| `enabled` / `mode` | `false` / `single` | 当前只支持 `single` |
| `addr` / `db` | `127.0.0.1:6379` / `0` | 地址为 `host:port`，DB 非负。`FORGE_REDIS_ADDR` 覆盖地址 |
| `username` / `password` | 空 | 通过 `FORGE_REDIS_USERNAME`、`FORGE_REDIS_PASSWORD` 注入认证信息 |
| `pool_size` / `min_idle_conns` | `20` / `0` | 池大小为 `1` 至 `2147483647`，最小空闲数不超过池大小。Pipeline 与普通命令共享主连接池。空闲预热可能在构造后拨号 |
| `dial_timeout` / `read_timeout` / `write_timeout` | `3s` / `2s` / `2s` | 原生 TCP 拨号和读写预算 |
| `pool_timeout` / `connect_timeout` | `4s` / `5s` | 获取连接的等待预算，以及每次启动或运行态 Ping 的总预算 |
| `max_retries` | `2` | 命令重试次数，`0` 关闭，最大允许 `10`。每次获取连接的拨号序列最多拨号一次 |
| `ping_on_start` / `health_required` | `true` / `true` | 前者控制启动探活，后者控制运行态探针失败是否阻断 readiness |

如果 Redis 只承担可降级缓存，分别决定启动探活、运行态健康策略和业务降级行为。`health_required=false` 时探针仍执行，其失败只反映在组件状态中。`ping_on_start=true` 的失败仍会阻止启动。Redis 参数变更需要重启。

## 按业务使用多个 Redis 实例

具名实例是 [Unreleased](../../CHANGELOG.md#unreleased) 功能。安装 `v1.0.0` 的业务使用默认 Redis 实例。

在装配时传入 `forge.WithModules(redismodule.NewNamed("cache"), redismodule.NewNamed("jobs"))`。具名实例可以单独使用，也可以与 `redismodule.New()` 一起注册。每个实例有独立的 `enabled`、认证、连接池和探活设置。连接名以小写字母开头，只允许小写字母、数字和下划线。

`configs/base/redis_cache.toml`

```toml
[redis_cache]
enabled = true
addr = "127.0.0.1:6379"
ping_on_start = false
health_required = false
```

`configs/base/redis_jobs.toml`

```toml
[redis_jobs]
enabled = true
addr = "127.0.0.1:6380"
```

各实例沿用上表的字段和默认值。例如 `FORGE_REDIS_JOBS_ADDR`、`FORGE_REDIS_JOBS_USERNAME`、`FORGE_REDIS_JOBS_PASSWORD` 只覆盖 `redis_jobs` 的对应字段。当前环境可通过同名文件覆盖 `base`，覆盖顺序与默认实例相同。

在业务模块的 `Init` 中分别调用 `redismodule.GetNamed(app, "cache")` 和 `redismodule.GetNamed(app, "jobs")`，处理返回错误后，将客户端传给各自的业务服务。依赖模块可用 `module.Name()` 声明所需实例，例如 `redis_jobs`。查找未注册实例返回 `forge.ErrModuleNotRegistered`，禁用实例返回 `forge.ErrModuleDisabled`。就绪探针按 `redis_cache`、`redis_jobs` 分别报告，App 统一关闭连接池。任一实例启动失败时，App 会回滚先前已打开的实例。

## 独立使用

使用 `toolkit/redis` 的 `DefaultConfig`，设置 `Enabled` 和连接参数，再调用 `Open(ctx, cfg)`。通过 `Raw()` 借用命令接口，通过 `Ping(ctx)` 获取脱敏的健康错误。关闭时客户端取消正在进行的拨号、关闭已建立的连接，再释放原生连接池。`Close()` 等待清理完成。`Unreleased` 增加的 `CloseContext(ctx)` 允许限制等待时间，清理会继续。Forge 将 App 的关停预算传给 `CloseContext`。`Open` 在禁用时返回 `ErrDisabled`。应用需要自行处理原生命令返回的错误。

## 排障与验证

| 现象 | 检查 |
|---|---|
| `redis.Nil` | 该查询没有命中 key，可回源或返回空结果 |
| Ping 启动失败 | 检查地址、认证、所选 DB、DNS 和启动预算。用脱敏诊断记录原因 |
| 缓存操作超时 | 分别检查池等待、命令耗时和请求 Context，按负载调整池 |
| `mode` 校验失败 | `single` 是当前唯一内置模式。其他拓扑可封装自己的 `forge.Module` |

```sh
go test -race ./toolkit/redis ./forge/modules/redis ./examples/internal/demo
make integration
```

[Web + Redis 示例](../../examples/web-redis) · [Toolkit Redis](../../toolkit/redis/README.md)
