# Forge 使用指南

Forge 管理应用的配置、模块依赖、启动与关停。Toolkit 各包可以独立使用。所有包的完整导入路径都以 `github.com/RongStudy/forgeGo/` 开头。最低版本为 Go `1.26.0`，开发和发布构建使用 `1.26.11`。 [双工具链验证](deployment.md#验收命令)

第一次运行 HTTP 应用时，从 `web-only` 模板开始。复制后即可在独立 Go Module 中注册路由、预检配置和启动服务。 [可复制的入门命令](../../README.md#首次运行-http-应用)

## Forge 应用与模块

| 场景 | 包和入口 | 指南 |
|---|---|---|
| 创建 App、编写模块、读取依赖、管理关停 | `forge`，`New`、`WithModules`、`RunContext` | [应用与生命周期](app.md) |
| 提供 HTTP 服务、注册路由、配置代理与 CORS | `forge/modules/gin`，`New`、`WithRoutes`、`Get` | [Gin 入站服务](gin.md) |
| 结构化日志、请求关联、文件轮转 | `forge/modules/logger`，`New`、`Get` | [日志模块](logger.md) |
| 使用标准库 SQL | `forge/modules/database`，`New(opener)`、`Get` | [数据库模块 · 纯 SQL](database.md#纯-sql) |
| 使用 GORM 与自选驱动 | `forge/modules/gorm`，`New(opener, dialect)`、`Get`、`SQLDB` | [数据库模块 · GORM](database.md#gorm) |
| 使用 MySQL 的可选适配器 | `forge/modules/gorm/mysql`，`New()` | [数据库模块 · MySQL](database.md#mysql) |
| 使用单节点 Redis | `forge/modules/redis`，`New`、`Get` | [Redis 模块](redis.md) |
| 调用下游服务、按名称管理 HTTP Client | `forge/modules/httpclient`，`New`、`Get`、`RegistryFrom` | [出站 HTTP 模块](httpclient.md) |
| 本地开发配置热加载（实验性） | `forge/dev`，`Enable`、`Watch` | [开发与配置热加载](development.md) |

## Toolkit 独立使用

| 包 | 能力 | 指南 |
|---|---|---|
| `toolkit/config` | 严格 TOML、环境覆盖、快照、同步重载 | [配置加载与快照](../../toolkit/config/README.md) |
| `toolkit/logger` | TRACE、Zap 原生访问、脱敏、轮转 | [日志模块 · 独立使用](logger.md#独立使用) |
| `toolkit/logcontext` | 通过 Context 传递请求和追踪 ID | [请求与追踪关联](logcontext.md) |
| `toolkit/database` | 标准库 SQL 连接池生命周期 | [数据库模块 · 独立使用](database.md#独立使用) |
| `toolkit/database/mysql` | MySQL DSN 校验、连接构造 | [数据库模块 · MySQL](database.md#mysql) |
| `toolkit/redis` | 配置化单节点 Redis 客户端 | [Redis 模块 · 独立使用](redis.md#独立使用) |
| `toolkit/httpclient` | JSON、请求策略，以及实验性的流、文件传输与 SSE | [出站 HTTP 模块 · 接口稳定性](httpclient.md#接口稳定性) |
| `toolkit/httpclient/resilience` | 实验性的限速、并发门控和熔断 | [HTTP 限速与熔断](resilience.md) |
| `toolkit/collection` | 泛型切片转换、过滤、分组、索引和去重 | [集合操作](../../toolkit/collection/README.md) |

## 端到端使用

从仓库根目录可直接启动原样 `web-only` 示例。访问健康检查后，回到服务终端按 `Ctrl+C` 关停。

```sh
GIN_MODE=release FORGE_ENV=production FORGE_CONFIG_DIR=examples/web-only/configs \
  go run ./examples/web-only/cmd/server
```

```sh
curl -fsS http://127.0.0.1:8080/health/ready
```

- 了解应用装配或选择带数据库的示例。 [Forge 快速开始](../QUICKSTART.md) · [示例目录](../../examples/README.md)
- 查阅构建、验收和上线时常见问题。[部署与排障](deployment.md) · [依赖升级](../OPERATIONS.md)
