# Gin 入站服务

[返回使用指南](README.md)

`forge/modules/gin` 把原生 `*gin.Engine` 接入 Forge，并持有运行它的 `net/http.Server`。模块名是 `gin`，配置段为 `[server]`。下文的 `ginmodule` 指 Forge 适配器，`gin` 指 `github.com/gin-gonic/gin`。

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
	return ginmodule.New(ginmodule.WithRoutes(func(_ *forge.App, e *gin.Engine) error {
		api := e.Group("/api/v1")
		api.GET("/items/:id", func(c *gin.Context) {
			ids := logcontext.From(c.Request.Context())
			c.JSON(http.StatusOK, gin.H{"id": c.Param("id"), "request_id": ids.Request})
		})
		return nil
	}))
}
```

将 `Server()` 的返回值交给 `forge.WithModules`。`WithRoutes` 可传多次，回调按注册顺序执行。回调可取已初始化的数据库或 Redis 句柄，并注入 handler 所用的业务对象。`ginmodule.Get(app)` 返回 App 持有的原生 Engine，适合测试中使用 `ServeHTTP`。应在路由回调内完成注册，随后业务请求通过 `c.Request.Context()` 传递取消与请求 ID。[应用装配示例](app.md#启动一个应用)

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

## 健康探针和关停

`/health/live` 返回进程是否处于可服务的生命周期区间。`/health/ready` 汇总启用模块的探针。未就绪返回 HTTP `503`，响应包含 `ready` 以及各组件的 `name`、`ready`、`required`。必要依赖失败影响聚合状态，原始连接错误不出现在响应中。

Gin 可选依赖 Logger、Database、Redis、出站 HTTP。已启用的依赖先启动。关闭时先停止接受连接，排空普通 HTTP 请求，再由 App 关闭依赖。通过 `WithShutdownHook(func(context.Context) error)` 通知并清理 WebSocket 等被劫持连接。Hook 与普通请求排空并行，必须遵守 Context。

## 常见问题

| 现象 | 操作 |
|---|---|
| 启动报 `server.mode must match Gin process mode` | 检查进程的 `GIN_MODE` 与 TOML 是否一致，或让 TOML 使用空值 |
| 端口绑定失败 | 检查进程端口与 `FORGE_SERVER_ADDR`，改好后重建 App |
| 注册路由失败 | 检查重复路径、冲突参数和健康检查路径。测试中用 `httptest.NewRecorder` 调 Engine |
| 反向代理后 IP 或 ID 与预期不同 | 核对真实对端 IP、可信网段与 `trust_request_id`，检查中间件是否被覆盖 |
| 热改监听地址后未生效 | 重启应用。Gin 配置当前为静态 |

本地验证可运行 `go test ./forge/modules/gin` 和 `sh scripts/smoke.sh`。[可运行 Web 示例](../../examples/web-only/cmd/server)
