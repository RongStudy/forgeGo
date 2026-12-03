# Forge + Toolkit 文档

首次创建业务应用时，从 `web-only` 模板开始。日常开发按模块查阅 API、配置和排障。发布前检查工具链及接口兼容范围。 [可复制的入门命令](../README.md#首次运行-http-应用) · [使用指南](guides/README.md) · [发布与兼容性](OPERATIONS.md#版本和兼容性)

## 文件说明

| 文件 | 内容 |
|---|---|
| `DESIGN.md` | 总体架构、环境、配置加载、开发热加载、日志语义、生命周期和验收标准 |
| `TOOLKIT_DESIGN.md` | Config、Logger、Database、Redis 等独立基础组件规范 |
| `FORGE_DESIGN.md` | Forge App、Module、依赖管理、Gin 集成、开发期配置 watcher 规范 |
| [`../AGENTS.md`](../AGENTS.md) | AI Agent 的实施约束、阶段计划、编码规范和 Definition of Done |
| [`IMPLEMENTATION.md`](IMPLEMENTATION.md) | 当前实施清单、设计差异与实际验收结果 |
| [`prompt/`](prompt/README.md) | AI 增量审查、全仓审查、整改与复审入口 |
| [历史全仓审查报告](reviews/2026-12-02-forgego.md) | 指定提交的审查记录，供追溯和回归验证 |
| [`DEPENDENCIES.md`](DEPENDENCIES.md) | 已锁定依赖的 Go 基线、许可证和检查边界 |
| [`../toolkit/config/README.md`](../toolkit/config/README.md) | 已实现的 Config 组件用法、严格校验和重载事务 |
| [`../toolkit/collection/README.md`](../toolkit/collection/README.md) | 泛型切片转换、过滤、分组、索引与稳定去重 |
| [`toolkit/utility-functions-research.md`](toolkit/utility-functions-research.md) | 标准库与外部项目能力对照、候选函数评估 |
| [`toolkit/utility-functions-api-design.md`](toolkit/utility-functions-api-design.md) | Collection 首批 8 个 API 的签名和边界契约 |
| [`toolkit/utility-functions-implementation.md`](toolkit/utility-functions-implementation.md) | Collection 实施、验收与 Benchmark 结果 |
| [`../toolkit/httpclient/README.md`](../toolkit/httpclient/README.md) | 独立出站 HTTP Client、原生访问边界、重试和流式用法 |
| [`toolkit/httpclient-research.md`](toolkit/httpclient-research.md) | HTTP Client 的底层选型、候选库对比和实施路线 |
| [`toolkit/httpclient-api-design.md`](toolkit/httpclient-api-design.md) | HTTP Client、命名服务 TOML、Forge 装配和关闭契约 |
| [`toolkit/httpclient-implementation.md`](toolkit/httpclient-implementation.md) | HTTP Client 实施、Forge 多文件配置、可选适配和实际验证范围 |
| [`QUICKSTART.md`](QUICKSTART.md) | Forge App、路由、模块原生对象和开发 watcher |
| [`OPERATIONS.md`](OPERATIONS.md) | 排障、双工具链验证、稳定和实验接口的兼容范围 |
| [`../examples/README.md`](../examples/README.md) | 业务示例、外部 HTTP Server 关停、Air 开发和生产 Docker |

可复制的 Web 业务模板、`.air.toml` 和业务 Makefile 位于 [`../examples/web-only/`](../examples/web-only/)。

## 维护者阅读顺序

1. [`../AGENTS.md`](../AGENTS.md)
2. `DESIGN.md`
3. `TOOLKIT_DESIGN.md`
4. `FORGE_DESIGN.md`

## 核心决定

- Toolkit 是独立 Go Package。
- Forge 是基于 Gin 的 Go Application Framework。
- 不开发 Forge CLI，不要求下载 Forge 二进制。
- Go 源码热重载交由 Air 等外部开发工具监听、重新编译和重启。
- 配置热加载仅在 `dev` Build Tag 构建中启用；支持监听单文件或目录。
- TOML 按功能文件拆分；HTTP 公共和命名服务文件在同一 Forge 事务中合并，具体优先级见 HTTP Client 实施说明。
- 生产构建不带 `dev` tag，不包含开发 watcher 实现。
- Logger 使用标准阈值：只有 `event_level >= min_level` 才输出。
