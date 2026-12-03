# AGENT.md — Forge + Toolkit 实施指令

> 本文件是 AI Coding Agent 在本仓库开展实现工作的最高优先级项目约束。开始改代码前必须先阅读本文件及 `DESIGN.md`、`TOOLKIT_DESIGN.md`、`FORGE_DESIGN.md`。

## 1. 任务目标

在当前仓库中实现一套个人长期维护的 Go 后端基础设施：

- **Toolkit**：独立可复用的 Go 基础组件库。
- **Forge**：基于 Gin 的 Go Application Framework，负责 App、Module、配置集成和生命周期。
- 两者都以 Go Library/Package 方式交付。
- 业务项目通过 Go Modules 引入，并直接编写业务代码。

## 2. 不可违反的产品要求

## Go 版本强制约束

- 所有 Go Modules 的 `go.mod` 必须声明 `go 1.26.0`，最低支持版本为 Go 1.26.0。
- 本仓库开发、主 CI 和发布构建使用 Go `1.26.11`，根模块建议声明 `toolchain go1.26.11`。最低版本 CI 单独使用 Go `1.26.0` 执行 `make check-min-go`。
- 未来拆分的每个 Module 都必须独立声明 `go 1.26.0`。
- 新增依赖必须兼容 Go 1.26；禁止引入要求 Go 1.27+ 的依赖或 API。
- 不得因为升级依赖而自动抬高 `go` directive 或 `toolchain`；如确需变更，先更新设计文档、CI 和开发环境。
- 开始工作时运行 `go version` 并检查所有 `go.mod`，在实施报告中注明实际工具链版本。



1. **禁止开发 Forge CLI。** 不创建 `forge` 命令行二进制、不实现 `forge init`、`forge dev`、`forge build` 等命令。
2. **禁止要求用户下载 Forge 二进制。** 交付物是 Go Packages、文档、测试和可复制的示例模板。
3. 源码热重载只属于开发流程：源码 watcher/编译/重启由 Air 等开发工具负责，不在 Forge Runtime 内实现自编译守护进程。
4. 配置热加载只在 development build 中启用。
5. 生产构建不得包含开发专用 watcher、源码重载或临时构建操作；使用 `//go:build dev` 和 `//go:build !dev` 文件隔离。
6. TOML 按功能拆分文件：app、server、logger、database、redis 等，禁止退化为单个巨型配置文件。
7. development、test、production 配置必须分离；生产环境不得读取 development 配置。
8. Logger 必须正确实现 TRACE、DEBUG、INFO、WARN、ERROR 等级和最低级别阈值过滤。
9. 每个组件按需 import、显式注册、运行时按配置启用；未启用时不得建立外部连接或启动后台任务。
10. 不使用全局单例作为默认架构，不使用 `init()` 隐式注册组件。
11. 不重新实现 Gin、GORM、Redis 命令客户端等成熟库；保留并暴露必要的原生对象。
12. 不得在库内部对普通错误调用 `log.Fatal`、`os.Exit` 或 `panic`。
13. 所有创建的连接、文件句柄、Goroutine 和 watcher 都必须有明确关闭路径。
14. 不得为了“完整”提前实现微服务注册中心、插件系统、分布式事务、复杂 DI 容器等非第一阶段功能。

## 3. 开始实现前的检查

按顺序执行：

1. 检查仓库是否已有 `go.mod`、代码、README、许可证、CI 和用户约定。
2. 保留已有 Module Path、目录和用户代码；不要擅自覆盖或重建整个仓库。
3. 检查当前 Go 版本和现有依赖版本；开发/CI 基线必须为 Go `1.26.11`，所有 `go.mod` 必须声明 `go 1.26.0`，根模块建议声明 `toolchain go1.26.11`。
4. 阅读设计文档，整理现有状态与设计差距。
5. 如果仓库为空，按设计文档建立目录；Module Path 使用明确占位值 `example.com/forgekit`，并在 README 标注发布前需要替换，不得猜测用户 GitHub 账号。
6. 建立实施计划和待办清单，然后按第 4 节顺序实现。

## 4. 实施阶段与交付顺序

### Phase 0：工程基线

- 创建目录与最小 Go Module。
- 添加 README、LICENSE 占位说明（不要伪造用户版权归属）、`.gitignore`、Makefile。
- 添加架构文档索引。
- 建立 CI：format、vet、test、race、dev-tag test、prod/dev build。
- 先验证空工程构建通过。

验收：`go test ./...` 与 `go build ./...` 通过。

### Phase 1：Toolkit Config

- 实现多文件 TOML Loader。
- 实现 base + environment overlay + 环境变量 + 程序化 override 的明确优先级。
- 严格字段检查、字段/跨模块配置验证、敏感值脱敏。
- Snapshot 只读访问和版本号。
- 不要在这个阶段引入常驻 fsnotify watcher。

验收：多配置文件加载、覆盖优先级、未知字段、非法 TOML、必填项、敏感值脱敏测试通过。

### Phase 2：Toolkit Logger

- 实现 Trace/Debug/Info/Warn/Error 等级。
- 实现严格阈值判断：`eventLevel >= minLevel` 输出，否则丢弃。
- 实现 Zap + 自定义 Trace LevelEnabler/Core 或等价方案。
- 实现 Console/JSON、stdout/stderr/file/both、Toolkit 自有同步 RotatingWriter 大小及小时/天/月轮转、字段、Sync/Close。
- 文件轮转层不得创建后台 Goroutine；禁止使用无法停止内部 Goroutine 的日志轮转实现，不 Fork Lumberjack。
- 轮转时同步完成数量/时间清理与 gzip；压缩先写临时文件再原子重命名，维护失败保留日志并在 Close 返回尚未报告的错误。
- 动态等级更新使用原子操作；并发测试必须通过 Race Detector。
- 确保 Logger 的 Fatal API 不会在库内无条件 `os.Exit`。

**级别语义提醒**：`min_level=debug` 输出全部级别，`min_level=trace` 过滤 DEBUG。

验收：完整阈值矩阵测试、Trace 编码、轮转、Close、并发更新通过。

### Phase 3：Toolkit Database 和 Redis

- Database：通用 `database/sql` 连接池、Ping、原生对象、Close；驱动和 ORM 由业务显式选择，MySQL 保留为可选适配器。
- Redis：go-redis 单节点、连接池、Ping、原生对象、Close。
- disabled 时不得连接。
- 不默认运行 schema migration。
- 密码和 DSN 脱敏。

验收：配置校验、禁用行为、资源关闭和可选集成测试通过。

### Phase 4：Forge Core

- App、Options、Module、Registry、Dependency Resolver、Container、Lifecycle、Shutdown、Health。
- Module 依赖拓扑排序、重复模块、缺失依赖、循环依赖检测。
- Init/Start 失败回滚。
- Stop 逆序、幂等、超时、错误聚合。
- 明确 Module enabled 与未注册状态的冲突处理。
- 不实现反射式 DI，不使用全局 Default App。

验收：生命周期状态机、依赖解析、失败回滚、关闭顺序均有测试。

### Phase 5：Forge Modules

按顺序实现：

1. Logger Module。
2. Gin Module。
3. SQL 及 GORM Module。
4. Redis Module。

每个 Module 都应：

- 有自己的配置结构和解码校验。
- 显式声明 DependsOn。
- 实现 Init、Start、Stop 生命周期。
- 只在 enabled=true 时创建资源。
- 提供健康检查（适用时）。
- 暴露原生对象访问入口。

Gin Module 使用 `http.Server` 管理服务生命周期，必须支持 ReadHeaderTimeout、ReadTimeout、WriteTimeout、IdleTimeout 和优雅关闭。

验收：minimal、web-only、web+mysql、web+sqlite、web+redis、full 示例均能编译/测试。

### Phase 6：开发期热加载

- 源码热重载：仅提供 `.air.toml` / Makefile 使用示例；不在 Forge 实现编译守护进程。
- 配置热加载：在 `forge/dev` 中实现，并且只允许 `dev` Build Tag 编译进来。
- 支持监听 Files、Dirs、可选递归子目录、Debounce。
- 监听文件父目录并过滤目标文件，处理 atomic rename/replace。
- 事件发生后重新加载完整配置集合，解析、验证、Prepare、Commit；失败保留旧 Snapshot。
- 生产 stub 不 import fsnotify，不包含 watcher Goroutine/文件监听操作。

验收：`go test -tags=dev ./...` 通过；不带 tag 的生产构建不包含 watcher 实现。

### Phase 7：文档和示例

- 完整 README。
- Toolkit 每个 Package 的使用文档。
- Forge App 快速开始。
- 配置目录与环境样例。
- Air 开发配置样例。
- Docker 部署示例（仅示例，不捆绑 Forge 二进制）。
- 故障排查和升级说明。

验收：文档中的代码片段可编译；新项目使用流程不需要 CLI。

## 5. 开发规范

### 5.1 Go 代码

- 使用 `make fmt` 运行 `goimports`，并遵循 `go vet` 和 Effective Go。
- 每次新增、修改或删除 Go 源码（包括测试）后，在仓库根执行 `make lint`。该命令使用 `.golangci.yml` 对默认和 `dev` 两种构建运行 `golangci-lint run`。修复诊断后重新执行，交付前以最后一次代码修改后的结果为准。
- 公共 API 必须有 GoDoc 注释。
- 错误使用 `%w` 包装，定义稳定 sentinel errors 或 typed errors。
- context 作为第一个参数传入可能阻塞的 I/O 操作。
- 不用 `context.Background()` 替代调用方 Context，除非是明确的应用生命周期根 Context。
- 不启动没有关闭路径的 Goroutine。
- 共享状态使用 Mutex/Atomic 并配套 Race 测试。
- 避免过度抽象；没有第二个真实实现之前，不要为了未来可能性制造复杂接口。
- 不把第三方 API 全量复制成 Forge API。

### 5.2 配置

- 严格 TOML 解码。
- 每个组件只负责自己的配置文件/Section。
- 解析错误包含文件路径和字段路径。
- 日志和错误必须脱敏。
- 不允许配置热加载失败后覆盖旧配置。
- Static config 与 Dynamic config 必须明确区分。

### 5.3 Logger

- 级别排序采用 DEBUG < TRACE < INFO < WARN < ERROR < DPANIC < PANIC < FATAL。
- 最低级别过滤：`event >= min_level` 才输出。
- 不准把 TRACE 映射到 DEBUG 而丢失用户可配置的 Trace 级别。
- 不准在 Logger 调用时先格式化昂贵字符串再判断等级；应尽可能在过滤后构造字段。
- 不打印口令、Token、Cookie、Authorization、完整 DSN。

### 5.4 生产安全

- 默认生产 build 不带 `dev` tag。
- `go build ./cmd/server` 应是生产路径。
- `go run -tags=dev ./cmd/server` 是开发构建路径。
- 生产 build 不可执行文件监听、源码重新编译、临时二进制管理。
- 生产环境检测到配置热加载启用时，必须报错或明确禁用并提示；不能默默启动开发 watcher。

## 6. 必需验证命令

完成每个 Phase 后至少运行以下命令。主 CI 与本地开发基线为 Go 1.26.11：

```bash
go version
make fmt-check
make lint
go vet ./...
go test ./...
go test -race ./...
go test -tags=dev ./...
go test -race -tags=dev ./...
go build ./...
go build -tags=dev ./...
```

如果第三方服务不可用，应将集成测试标记为可选并说明未执行原因；不得伪造测试通过结果。CI 中可使用服务容器执行 MySQL/Redis 集成测试。

## 7. 完成定义（Definition of Done）

任务只有满足以下条件才能标记完成：

- 设计文档中的本阶段需求都已实现，或明确列入未完成清单。
- 公共 API 有文档和示例。
- 核心行为有测试。
- 调整覆盖率门槛时，提交说明记录受影响的包和平台、旧门槛与新门槛、实测结果和调整原因。生命周期和并发变更优先覆盖能复现故障的关停、回滚或 race 场景。
- 最后一次 Go 代码变更后运行的 `make lint` 已通过默认和 `dev` 两种构建。
- Race Detector 无新增 data race。
- 生产构建没有开发 watcher 实现。
- 无 Forge CLI 或额外 Forge 可执行文件。
- 启动失败能回滚资源，正常退出能关闭资源。
- README 中清楚说明如何作为 Go Module 引用、如何配置、如何开发和如何生产构建。
- 输出变更摘要、测试命令与实际结果、已知限制。

## 8. Agent 工作方式

- 先理解现有代码，再修改；不要覆盖用户已有实现。
- 按阶段提交可运行增量，不要一次性生成大量未经测试的代码。
- 每完成一个阶段，先运行测试并修复，再进入下一阶段。
- 发现设计存在真实冲突时，先在文档中写出冲突和建议，采用最小、最安全的方案继续，不要擅自扩大范围。
- 不要因为缺少真实域名、Redis 密码或数据库地址而阻塞；用环境变量占位符和可运行的本地示例。
- 不得声称已经测试未实际执行的功能。
- 最终总结必须列出：实现内容、目录结构、使用方式、执行过的测试及结果、尚未完成事项。
