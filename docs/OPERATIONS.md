# 排障与升级

| 现象 | 排查 |
|---|---|
| 环境未指定 / 环境不合法 | 设置 `FORGE_ENV=production` 等合法值；不要让空变量覆盖显式值。 |
| `development configuration requires a build with -tags=dev` | 本地开发用 `-tags=dev` 重新构建；测试或生产显式选择 `test` 或 `production`。 |
| 文件/字段未知 | 文件名与 Section 一致，例如 `database.toml` 的 `[database]`，检查错误的来源和键路径。 |
| 模块未注册/禁用 | 同时检查 import、`WithModules` 和 `enabled`；未注册模块不能配置连接细节。 |
| `server.mode` 不匹配 | 启动前用 `GIN_MODE=release` 或 `gin.SetMode`；单个进程不可用不同模式运行多个 App。 |
| 监听端口占用 | 更改 `server.addr` / `FORGE_SERVER_ADDR`，Init/Start 失败后 App 是单次使用终态，重建实例。 |
| readiness 为 false | 分开检查服务和必要依赖，核对 DSN、Redis 地址、DNS、认证/网络；不要打印配置原值。 |
| 生产拒绝热加载 | 去掉生产 `app.config_watch`。开发重新编译 `-tags=dev` 并调用 `dev.Enable`。 |
| TOML 修改未生效 | 本地文件系统优先；检查目标范围、权限、防抖、文件解析和静态字段提示。失败会保留上一版。 |
| 日志轮转延迟 | gzip 和保留策略同步执行；可关闭压缩或改用容器 stdout + 外部日志收集。 |
| 日志关闭返回维护错误 | 检查目录可写、可用磁盘空间和备份冲突；压缩失败保留原文件，避免多进程写同一路径。 |
| 停机超时 | 模块回调必须响应 Context；普通 HTTP 请求超时会强制关连接，hijacked 连接由与排空并行运行的业务 hook 关闭。若日志文件的系统调用仍未返回，Logger 在停机期限到达时返回超时，已开始的文件清理可能稍后完成；借用的输出流由其所有者负责解除阻塞。 |

配置根目录本身、base/环境子目录和配置文件拒绝符号链接。Kubernetes 的符号链接式 ConfigMap 需要以普通文件复制到
配置目录，或根据业务部署策略挂载普通文件。外部轮转程序不应同时修改 Toolkit 所拥有的日志文件。

## 升级顺序

1. 先阅读依赖发布说明、安全公告和许可证，确认固定版本支持 Go 1.26.0。
2. 显式输入版本升级，检查 `go.mod` 仍声明 `go 1.26.0`、`toolchain go1.26.11`。
3. 用 Go 1.26.11 运行 `make check`、`go mod verify`、`make integration` 和 `sh scripts/smoke.sh`。另将 Go 1.26.0 放到 `PATH` 首位并运行 `make check-min-go`，验证默认和 `dev` 构建的 `go build`、`go test` 与 `go vet`。
4. 检查 `go list -deps` 和构建审计，不允许 fsnotify 进入生产图，不为仅 Web 应用引入 DB/Redis。
5. 先在 test 环境验证实际配置、回滚与兼容性。数据库迁移由业务的独立部署流程负责。
6. 生产以无 `dev` tag 构建，只复制应用和必要配置，不复制 Air、开发目录或临时文件。

发布前确认 Go Module 路径仍为 `github.com/RongStudy/forgeGo`，随分发产物保留项目的 [MIT 许可证](../LICENSE) 和适用的第三方许可证通知，并运行远端 CI。

发布验证记录应对应候选提交。记录 Go 1.26.0 的独立构建、测试与 vet，以及 Windows 原生任务的运行链接和关键用例的跳过情况。 [CI 验收命令](guides/deployment.md#验收命令)

## 版本和兼容性

- 以根 Go Module 为单位发布 SemVer 标签。`v0.x` 阶段使用者应固定版本，所有有意的破坏性变更都要在发布说明中列出迁移步骤。
- 稳定范围内的 Go API 与对应配置契约自表中所列版本起受兼容性承诺保护。Go API 以使用指南和 GoDoc 公开支持的行为为准，TOML 契约包含文档列出的字段、类型、默认值、含义和覆盖顺序。
- 稳定版本用补丁号发布兼容修复，用次版本号发布兼容功能和弃用项。弃用的 Go API 在 GoDoc 中标记 `Deprecated:`，TOML 字段在配置参考中标记并注明迁移方式。移除稳定 API 或破坏配置兼容时升级主版本，并按 Go Modules 规则调整模块路径。
- 每个标签附发布说明，记录新增、修复、弃用、破坏性变更和实验范围变化。注明受影响的 Go API 或 TOML 字段、迁移步骤、最低 Go 版本和影响使用者的依赖变更。开发和发布构建使用 `1.26.11`，CI 另用 `1.26.0` 验证最低版本。

`v1.0.0` 的基准为标签所指向的提交 `33ffc55`。`Unreleased` 行将在包含相应变更的版本发布时生效，具体版本号以 [更新日志](../CHANGELOG.md) 为准。

| 生效版本 | 范围 | 包与配置 |
|---|---|---|
| `v1.0.0` | 稳定核心 | `forge` 的 App 装配、模块、健康探针和生命周期。`forge/modules` 下的 `gin`、`gin/gintest`、`logger`、`database`、`gorm`、`gorm/mysql`，以及 `toolkit` 下的 `config`、`logger`、`logcontext`、`database`、`database/mysql` 的已公开支持接口。 |
| `v1.0.0` | 稳定的可选路径 | 默认 Redis 模块、Toolkit Redis 的现有接口、`toolkit/collection`，以及 `forge/modules/httpclient` 的普通命名客户端装配与生命周期、Toolkit HTTP 的普通请求、JSON／字节／文本响应、客户端生命周期、重试与目标校验。 |
| `v1.0.0` | 稳定配置 | `app.toml` 和上述稳定接口对应的 TOML 字段，包括普通 HTTP 命名服务的发现和合并顺序。 |
| `Unreleased` | Redis | `forge/modules/redis` 的 `NewNamed`、`GetNamed` 与具名配置及覆盖规则，`toolkit/redis` 的 `CloseContext`。 |
| `Unreleased` | 开发期接口 | `forge/dev` 的配置监听，`forge.App.RegisterConfigWatcher`、`forge.App.ReloadConfig`、`forge.ConfigWatchStarter` 和 `app.config_watch` 在 `v1.0.0` 属实验范围。监听与重载继续由开发环境的 `dev` 构建提供。 |
| `Unreleased` | 高级出站 HTTP 接口 | 流式文件传输、SSE、传输扩展、原生访问、凭据绑定、请求管线扩展、`toolkit/httpclient/resilience` 和相关配置在 `v1.0.0` 属实验范围。具体接口见 [HTTP Client 使用指南](guides/httpclient.md#接口稳定性)。 |

稳定范围由本项目拥有的 API 和行为组成。底层 Gin、GORM、Redis、Zap 和 Go 标准库的原生 API 按各自的兼容规则演进。`internal` 包和示例程序由项目维护，可随实现和示例更新。

## 测试基线

`make coverage` 检查 Forge 生命周期、Gin、HTTP 客户端装配、配置、HTTP 客户端和熔断包的默认构建语句覆盖率，另用 `dev` 标签检查配置监听器。门槛按关键包的 Go 1.26.11 实测基线设定，预留约 5 个百分点。macOS 会执行额外的 kqueue 文件状态校正路径，因此配置监听器在 macOS 的门槛为 76%，Linux CI 的门槛为 63%。Linux CI 另有限时运行的配置合并和 URL 路径参数模糊测试。

调整覆盖率门槛时，在提交说明里记录受影响的包和平台、旧门槛与新门槛、实测结果及调整原因。生命周期和并发变更优先增加能复现故障的关停、回滚或 race 回归测试。
