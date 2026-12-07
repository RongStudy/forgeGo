# 更新日志

## Unreleased

### 新增

- Redis 支持通过 `NewNamed` 和 `GetNamed` 注册、获取多个独立实例。每个实例有自己的配置、连接池和就绪探针。
- Toolkit Redis 增加 `CloseContext`，允许在指定期限内等待连接和客户端清理。

### 变更与弃用

- 开发配置重载、出站 HTTP 流式与扩展接口、进程内限流和熔断将在包含这些变更的版本中纳入稳定兼容范围。

### 修复

- 拒绝递归 watcher 的文件型目录目标。SSE 读取失败后保持终止，解析器工厂或接收回调发生 panic 时释放响应。熔断半开通知发生 panic 时释放探测名额。
- Multipart 在收到提前送达的最终响应时取消文件工厂，保留响应正文，并将文件工厂和进度回调返回的 EOF 错误作为上传失败。HTTP 观测保留实际传输失败的错误类别。

### CI 与发布

- 升级 go-redis 至 `v9.24.1`，适配队列拨号，保留已有 Pipeline 池与重试配置行为。
- 将未检查错误、错误链比较、内置标识符遮蔽、错误文本和额外的 Staticcheck 检查加入默认与 `dev` lint。
- 更新 fsnotify、go-toml、Go 网络相关模块和间接压缩依赖，维持 Go 1.26.0 最低基线。

## v1.0.0 · 2026-12-04

### 新增

- 初始化 Forge 和 Toolkit：提供基于 Gin 的应用装配、配置、日志、数据库、Redis、出站 HTTP Client、Collection，以及示例和部署脚本。（`9dc444d`）
- Forge 增加离线配置预检、分项就绪探针、具名 SQL/GORM/MySQL 池、Gin handler 适配器和无监听测试入口；Toolkit Logger 支持按小时、天或月轮转。（`91082e4`）
- `forge.App` 增加接受标准 `context.Context` 的日志方法；生命周期和 Gin 请求绑定所属 App，业务可通过 `forge.FromContext` 获取它，或通过 `gin.HTTPHandler` 接入自有 HTTP Server。（`fad55e7`、`d1f0ad2`）
- 新增外部 HTTP Server 示例和可选的 `ginprometheus` 集成。指标使用每应用独立 Registry、Gin 路由模板及最终响应状态；`web-only` 默认不开放 `/metrics`。（`b235cf2`、`e94ba17`）

### 变更与弃用

- 数据库驱动由业务显式选择；Forge 不再替业务隐式引入驱动。（`b759206`）
- 日志级别顺序统一为 `DEBUG < TRACE < INFO`；保留 Zap 标准级别映射。（`91082e4`）
- 弃用出站 HTTP header/query 日志脱敏配置键，现有 Go 和 TOML 配置仍可读取；出站日志不记录 header 或 query 的值。（`24cdb04`）
- 补充逐模块使用指南，以 `web-only` 独立 Go Module 作为快速开始；说明首个稳定版的兼容承诺，以及开发重载和高级 HTTP API 的实验状态。（`0fe3b9b`、`24cdb04`、`d3fb948`、`b235cf2`）

### 修复

- 关停请求一经接受即独立于调用方等待继续执行；取消在途重载，限制 SQL 驱动关闭等待。HTTP Client 在原生响应体关闭完成之前仍跟踪该响应，并支持无正文的 HEAD/204/205 响应携带编码头。（`91082e4`）
- 开发 watcher 在 debounce 到期前复核文件状态，合并丢失最后一个文件事件的替换批次。（`92cd6b1`）
- 外部 HTTP Server 在启动取消时完成逆序清理，保留取消、关键服务失败及清理错误；运行期间先排空普通请求和升级连接，再关闭 App。（`b235cf2`、`e0ff1bc`）
- 生产构建在读取配置之前拒绝 `development`；移除 `go mod tidy` 不保留的校验和，不改变依赖版本。（`007cf82`、`8d2b63a`）
- 托管 Gin 在强制关闭连接后，使用 App 剩余关停预算等待已接纳的 handler 退出，再关闭依赖。
- 公共 `httpclient.toml` 路径为目录时拒绝预检或重载；退避等待被调用方取消时保留上下文错误、先前的传输错误和尝试摘要，不再标记为重试耗尽。

### CI 与发布

- 增加计数、错误分类与生命周期回归；引入分包覆盖率门槛、配置合并与 URL 参数 fuzz，以及 Windows/macOS 构建与测试矩阵和 Windows 专项验证。（`24cdb04`、`b235cf2`）
- CI 分别验证 Go 1.26.11 和最低版本 Go 1.26.0；增加基于暂存快照的 `goimports` 检查，并在 `make check` 中检查默认及 `dev` 构建的 lint。（`d3fb948`、`92cd6b1`）
- 审计基础 Gin 不引入 Prometheus，独立 quickstart smoke 覆盖业务模块构建、预检、健康探针和 SIGTERM；将项目审查和整改提示统一维护在 `docs/prompt`。（`d3fb948`、`e94ba17`、`007cf82`）
- Docker 示例补齐 `promhttp` 所用的内嵌 `gddo` 许可证，并在镜像 smoke 中逐字节核对。
