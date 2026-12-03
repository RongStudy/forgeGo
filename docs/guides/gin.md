# Gin 入站服务

[返回使用指南](README.md)

`forge/modules/gin` 把原生 `*gin.Engine` 接入 Forge，默认托管运行它的 `net/http.Server`。模块名是 `gin`，配置段为 `[server]`。下文的 `ginmodule` 指 Forge 适配器，`gin` 指 `github.com/gin-gonic/gin`。

## 注册路由

```go
package routes

import (
	"net/http"

	"github.com/RongStudy/forgeGo/forge"
	ginmodule "github.com/RongStudy/forgeGo/forge/modules/gin"
	"github.com/RongStudy/forgeGo/toolkit/logcontext"
	"github.com/gin-gonic/gin"
)

func Server() *ginmodule.Module {
	return ginmodule.New(ginmodule.WithRoutes(func(app *forge.App, e *gin.Engine) error {
		api := e.Group("/api/v1")
		api.GET("/items/:id", ginmodule.Handler(app, func(ctx forge.Context, c *gin.Context) {
			ctx.Trace("loading item")
			ids := logcontext.From(ctx)
			c.JSON(http.StatusOK, gin.H{"id": c.Param("id"), "request_id": ids.Request})
		}))
		return nil
	}))
}
```

将 `Server()` 的返回值交给 `forge.WithModules`。`WithRoutes` 可传多次，回调按注册顺序执行。回调可取已初始化的数据库或 Redis 句柄，并注入 handler 所用的业务对象。`ginmodule.Handler` 在中间件处理后绑定 Context，因此 handler 和后续 `c.Request.Context()` 共享请求 ID、取消与截止时间。已有路由可继续使用原生 `gin.HandlerFunc`。[应用装配示例](app.md#启动一个应用)

## 无监听 HTTP 测试

用 `gintest.Start(t, routes, appOptions...)` 返回 `http.Handler`，再调用 `ServeHTTP`。测试默认用 `test` 环境、空的临时配置目录和真实中间件，自动随测试释放 App。需要传入生产路由、中间件和依赖设置时，使用 `gintest.StartWithOptions(t, ginOptions, appOptions...)`。`forge.WithConfigDir` 可指向测试夹具，`forge.WithModules` 可为测试提供其他实际或替代模块。

调用方使用 `WithoutListener` 自己托管 HTTP 时，可通过 `ginmodule.HTTPHandler(app)` 取得带 App Context 绑定的 `http.Handler`。`ginmodule.Get(app)` 返回原生 `*gin.Engine`。App Context 在 HTTP 入口绑定，Gin 路由可使用完整的中间件容量。关停顺序见[外部 HTTP Server](#外部-http-server)。

```go
package routes_test

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/RongStudy/forgeGo/forge"
	"github.com/RongStudy/forgeGo/forge/modules/gin/gintest"
	"github.com/gin-gonic/gin"
)

func TestRoute(t *testing.T) {
	h := gintest.Start(t, func(_ *forge.App, e *gin.Engine) error {
		e.GET("/hello", func(c *gin.Context) { c.String(http.StatusOK, "hello") })
		return nil
	})
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/hello", nil))
	if w.Code != http.StatusOK || w.Body.String() != "hello" {
		t.Fatalf("unexpected response %d %s", w.Code, w.Body.String())
	}
}
```

## 配置 `server.toml`

| 字段 | 默认值 | 行为 |
|---|---|---|
| `enabled` | `true` | 注册模块后默认启动 HTTP 服务 |
| `network` / `addr` | `tcp` / `127.0.0.1:8080` | 支持 `tcp`、`tcp4`、`tcp6`。测试可用 `127.0.0.1:0` 并通过 `module.Address()` 取实际地址。`FORGE_SERVER_ADDR` 可覆盖地址 |
| `mode` | 空 | 空值继承 Gin 当前进程模式。若设置则须匹配 Gin 的全局值，例如启动前设置 `GIN_MODE=release` |
| `read_header_timeout` / `read_timeout` | `5s` / `10s` | 请求头读取和完整请求读取预算 |
| `write_timeout` / `idle_timeout` | `30s` / `60s` | 写响应和 Keep-Alive 空闲预算。长连接服务要结合实际读写行为设置 |
| `max_header_bytes` | `1048576` | HTTP 请求头上限。请求体大小由业务路由约束 |
| `shutdown_timeout` | `15s` | HTTP 关停预算，仍受 `app.shutdown_timeout` 剩余总预算限制 |
| `live_path` / `ready_path` | `/health/live` / `/health/ready` | 静态 GET 路径，设为空可分别关闭 |
| `trusted_proxies` | 空 | 显式可信的 IP 或 CIDR。空值使用连接对端识别客户端 |
| `trust_request_id` | `false` | 仅当对端匹配 `trusted_proxies`，且 `X-Request-ID` 是 1–64 字节的合法 token 时才复用 |

### 跨域与中间件

```toml
[server.cors]
origins = ["https://console.example.com"]
methods = ["GET", "POST", "OPTIONS"]
headers = ["Authorization", "Content-Type"]
credentials = true
```

- `origins` 为空时不安装 CORS。来源精确匹配 `scheme://host[:port]`。`*` 仅可用于 `credentials = false`。方法留空默认 `GET`、`HEAD`、`POST`、`OPTIONS`。合法预检返回 `204`，非法预检返回 `403`。
- 默认中间件顺序是 Request ID → Access Log → Recovery → 启用时的 CORS。Access Log 记录路由模板、状态、耗时和客户端 IP。Recovery 记录堆栈，客户端收到通用 `500`。
- `WithMiddleware` 传入工厂替换整条默认链。需要保留默认行为时用 `ginmodule.DefaultMiddleware(app, cfg)` 构造基础链。Gin 的尾斜杠自动重定向已禁用，路径变化通过显式路由处理。

## Prometheus HTTP 指标

`ginprometheus.New()` 为每个 App 创建独立的 Registry。从装配入口将 `metrics.Middleware("/metrics")` 放在默认中间件链前面，再用 `WithRoutes` 注册 `router.GET("/metrics", gin.WrapH(metrics.Handler()))`。中间件会记录 Recovery 处理后的状态码，并排除指定的抓取路由。 [web-only 装配示例](../../examples/web-only/cmd/server/bootstrap.go)

`web-only` 默认关闭指标，启动时传入 `-prometheus` 即可开启。Prometheus 抓取该应用的 `/metrics`，例如在宿主机启动应用后访问 `127.0.0.1:8080/metrics`。

```sh
GIN_MODE=release FORGE_ENV=production FORGE_CONFIG_DIR=examples/web-only/configs \
  go run ./examples/web-only/cmd/server -prometheus
```

| 指标 | 类型 | 标签 |
|---|---|---|
| `forge_http_requests_total` | Counter | `method`、`route`、`status` |
| `forge_http_request_duration_seconds` | Histogram | `method`、`route`、`status` |
| `forge_http_inflight_requests` | Gauge | 无 |

`route` 使用 Gin 路由模板，未匹配请求归为 `(unmatched)`。非标准 HTTP 方法归为 `OTHER`。

## 健康探针和关停

`/health/live` 返回进程是否处于可服务的生命周期区间。`/health/ready` 汇总启用模块的探针，未就绪返回 HTTP `503`。组件报告包含 `name`、`ready`、`required`、`duration_ms` 和 `status`。状态有 `ok`、`failed`、`timeout`、`canceled`、`skipped`。总预算耗尽时，后续探针标记为 `skipped`，必需模块结果决定聚合就绪状态。

Gin 可选依赖 Logger、默认 Database、Redis 和出站 HTTP。额外的硬依赖通过 `WithDependencies(module.Name())` 声明，例如路由使用的命名数据库。已启用的依赖先启动。使用 Forge 托管的监听时，关闭会先停止接受连接，排空普通 HTTP 请求，再由 App 关闭依赖。通过 `WithShutdownHook(func(context.Context) error)` 通知并清理 WebSocket 等被劫持连接。Hook 与普通请求排空并行，必须遵守 Context。

### 外部 HTTP Server

使用 `WithoutListener()` 时，调用方拥有外部 `http.Server`、监听和关停流程。Forge 不排空外部请求，也不执行 `WithShutdownHook`。通过 `app.Start` 启动 App，再把 `ginmodule.HTTPHandler(app)` 交给外部 Server，并在调用方统一处理退出信号和服务故障。

1. 用带期限的 Context 调用外部 `http.Server.Shutdown`，停止接收新连接并等待普通请求完成。若排空超时，按应用策略结束剩余请求，例如调用 `Server.Close`。
2. 由外部 Server 的所有者通知并等待 WebSocket 等被劫持连接结束。该步骤可与普通请求排空并行。
3. 确认请求与升级连接都已完成或退出后，再调用 `app.Shutdown`，由 Forge 逆序关闭注册的依赖。排空期间保持 App 的启动 Context 有效，避免提前取消仍在使用依赖的工作。

完整示例在启动期间把 SIGINT/SIGTERM 传给模块，使尚在初始化的 App 可以回滚。启动完成后，退出信号会停止接纳新请求并关闭已升级的连接。示例等待普通和升级 handler 全部退出后再关闭 App。`Server.Close` 可以取消未排空的普通连接，示例仍会等这些 handler 返回。如果 handler 超过最后的等待期限，示例以错误退出进程，避免在 handler 仍运行时关闭依赖。仅需注册 Gin 路由时，可直接使用 Forge 托管的监听与 `app.RunContext()`。 [外部 Server 示例源码](../../examples/external-server/cmd/server/main.go) · [应用启动指南](app.md#启动一个应用)

从仓库根目录运行示例，使用 `curl -fsS http://127.0.0.1:8080/health/ready` 检查就绪状态，再按 `Ctrl+C` 关停。

```sh
GIN_MODE=release FORGE_ENV=production go run ./examples/external-server/cmd/server \
  -config examples/web-only/configs
```

示例的 `/upgrade` 用简单的 HTTP/1.1 升级协议演示连接所有权。业务中的 WebSocket 路由应使用自身协议的关闭流程，并在完成所有依赖相关工作后才退出 handler 或解除连接追踪。

## 常见问题

| 现象 | 操作 |
|---|---|
| 启动报 `server.mode must match Gin process mode` | 检查进程的 `GIN_MODE` 与 TOML 是否一致，或让 TOML 使用空值 |
| 端口绑定失败 | 检查进程端口与 `FORGE_SERVER_ADDR`，改好后重建 App |
| 注册路由失败 | 检查重复路径、冲突参数和健康检查路径。测试中用 `httptest.NewRecorder` 调 Engine |
| 反向代理后 IP 或 ID 与预期不同 | 核对真实对端 IP、可信网段与 `trust_request_id`，检查中间件是否被覆盖 |
| 热改监听地址后未生效 | 重启应用。Gin 配置当前为静态 |

本地验证可运行 `go test ./forge/modules/gin` 和 `sh scripts/smoke.sh`。[可运行 Web 示例](../../examples/web-only/cmd/server)
