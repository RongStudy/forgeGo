# Forge + Toolkit：总体技术架构设计

- 文档版本：1.0
- 状态：供实现阶段遵循的基线设计
- 项目定位：个人长期维护、可复用的 Go 后端开发基础设施
- 目标形态：Toolkit + Application Framework（Forge）
- 非目标：不开发 Forge CLI，不提供必须下载的 Forge 二进制，不重新实现 Gin/GORM/Redis 等成熟组件

---


## Go 版本基线

本仓库统一以 **Go 1.26** 为最低语言与工具链基线，不承诺兼容 Go 1.25 及更早版本。

- 所有 Go Module 的 `go.mod` 必须声明 `go 1.26.0`。
- 开发、发布构建和主 CI 使用 Go **1.26.11**。CI 另用 **1.26.0** 运行 `make check-min-go`。升级补丁版本时应同步更新 CI、开发容器和文档。
- 根 Module 的 `go.mod` 建议包含 `toolchain go1.26.11`。该指令不替代 `go 1.26.0`：前者约束建议工具链，后者声明模块最低 Go 版本。
- 如果未来拆分为多个 Go Modules，每个 `go.mod` 都必须独立声明 `go 1.26.0`。
- 不使用 Go 1.27 或更高版本才提供的语言特性、标准库 API 或工具行为。
- 不为了使用新语法而刻意采用 Go 1.26 特性；优先选择清晰、稳定、易维护的实现。
- 第三方依赖必须支持 Go 1.26；升级前检查最低 Go 版本、维护状态和许可证。
- 不允许依赖升级自动抬高 `go` directive 或 `toolchain`。任何基线变更都必须同步更新设计文档、CI 和开发环境。

标准 `go.mod` 头部示例：

```go
module github.com/RongStudy/forgeGo

go 1.26.0

toolchain go1.26.11
```

Module Path 与 GitHub 仓库一致，保留 `RongStudy/forgeGo` 的大小写。

## Go 版本基线

本仓库统一以 **Go 1.26** 为最低语言与工具链基线，不承诺兼容 Go 1.25 及更早版本。

- 所有 Go Module 的 `go.mod` 必须声明 `go 1.26.0`。
- 开发、发布构建和主 CI 使用 Go **1.26.11**。CI 另用 **1.26.0** 运行 `make check-min-go`。升级补丁版本时应同步更新 CI、开发容器和文档。
- 根 Module 的 `go.mod` 建议包含 `toolchain go1.26.11`，用于明确本仓库推荐的工具链版本。该指令不替代 `go 1.26.0`：前者约束建议工具链，后者声明模块最低 Go 版本。
- 如果未来拆分为多个 Go Modules，每个 `go.mod` 都必须独立声明 `go 1.26.0`。
- 不使用 Go 1.27 或更高版本才提供的语言特性、标准库 API 或工具行为。
- 不为了使用新语法而刻意采用 Go 1.26 特性；优先选择清晰、稳定、易维护的实现。
- 第三方依赖必须支持 Go 1.26；升级前检查最低 Go 版本、维护状态和许可证。
- 不允许依赖升级自动抬高 `go` directive 或 `toolchain`。任何基线变更都必须同步更新设计文档、CI 和开发环境。

标准 `go.mod` 头部示例：

```go
module github.com/RongStudy/forgeGo

go 1.26.0

toolchain go1.26.11
```

Module Path 与 GitHub 仓库一致，保留 `RongStudy/forgeGo` 的大小写。

---

## 1. 项目目标与核心约束

本项目不是一个新的 HTTP 框架，也不是把第三方库重新包装一遍的“大型工具包”。它由两个相互配合、边界明确的部分组成：

1. **Toolkit**：一组可以脱离 Forge 独立使用的基础设施库，解决配置、日志、数据库、Redis 等通用问题。
2. **Forge**：基于 Gin 的 Go 应用框架，负责装配 Toolkit、管理组件依赖和生命周期，为业务项目提供开箱即用的应用运行环境。

业务项目只需引入 Go Module 依赖、复制或 fork 一份基础项目模板，然后直接编写业务代码。不得要求业务项目安装 Forge CLI 或下载 Forge 可执行文件。

### 1.1 设计目标

- 基于 Gin 提供 HTTP 服务能力。
- 统一配置管理，配置格式采用 TOML。
- 配置按功能拆分为多个文件，例如 `app.toml`、`server.toml`、`logger.toml`、`database.toml`、`redis.toml`。
- 明确区分 development、test、production 环境。
- 仅开发构建包含源码自动重载和配置文件监听/热加载能力。
- 配置热加载支持监听一个指定配置文件，或监听一个配置目录。
- 生产构建不得包含开发热重载、开发文件监听等开发专用运行逻辑。
- 组件按需引入、按需注册、按需初始化。
- 统一组件生命周期、依赖顺序、启动失败回滚和优雅关闭。
- 日志支持 TRACE、DEBUG、INFO、WARN、ERROR 等级，并严格执行最低输出级别过滤。
- 日志支持结构化输出、控制台和文件输出、大小及小时/天/月轮转、保留数量、保留时间和压缩。
- 保留第三方库原生对象与扩展能力，不重复实现 ORM、Redis 命令或 HTTP 路由。
- 数据库驱动和 ORM 由业务在装配时选择；Forge 核心不依赖驱动或 ORM。
- 所有默认配置、错误信息、日志字段和项目结构尽可能标准化。

### 1.2 非目标

第一阶段不开发以下能力：

- Forge CLI、项目生成器或独立 Forge 管理二进制。
- 运行时 Go 插件动态加载（Go plugin）。
- 自研 ORM、Redis 协议客户端或 HTTP Router。
- 复杂反射式依赖注入容器。
- 服务注册中心、分布式事务、分布式配置中心。
- 生产环境源码热替换或进程内 Go 代码热更新。
- 未经评估的“自动扫描目录并隐式注册组件”。

---

## 2. 总体架构

```text
业务项目（API / Admin / SaaS / Worker）
              │
              ▼
         Forge Framework
  ┌───────────────────────────────┐
  │ App / Bootstrap / Lifecycle   │
  │ Module Registry / Dependency  │
  │ Config Integration / Shutdown │
  │ Gin HTTP Server Integration   │
  └───────────────────────────────┘
              │
              ▼
          Toolkit Layer
  ┌──────────┬──────────┬──────────┐
  │ Config   │ Logger   │ Database │
  │ Redis    │ Validator│ Cron     │
  │ HTTP     │ Cache    │ …        │
  └──────────┴──────────┴──────────┘
              │
              ▼
       Mature Go Libraries
 Gin / GORM / go-redis / Zap / TOML / Toolkit RotatingWriter / fsnotify
```

### 2.1 依赖方向

必须遵守以下方向：

- `toolkit/*` 不得依赖 `forge/*`。
- `forge` Core 可以依赖 Toolkit 的稳定接口和配置能力。
- `forge/modules/*` 可以依赖 Forge Core、对应 Toolkit 包以及对应第三方库。
- 业务项目依赖 Forge 和自己需要的组件模块。
- 业务代码可以直接使用 Gin、GORM、go-redis 等原生对象。
- 不允许 Core 直接 import 所有第三方组件实现。
- 不允许通过 `init()` 隐式注册模块或建立网络连接。

### 2.2 仓库与 Go Module 策略

**第一阶段建议一个 Git 仓库、一个 Go Module、多个清晰的 Package。** 这样开发、测试、版本管理和 AI Agent 实施成本最低。

建议包路径示意：

```text
github.com/RongStudy/forgeGo/toolkit/config
github.com/RongStudy/forgeGo/toolkit/logger
github.com/RongStudy/forgeGo/toolkit/database
github.com/RongStudy/forgeGo/toolkit/redis
github.com/RongStudy/forgeGo/forge
github.com/RongStudy/forgeGo/forge/modules/gin
github.com/RongStudy/forgeGo/forge/modules/database
github.com/RongStudy/forgeGo/forge/modules/gorm
github.com/RongStudy/forgeGo/forge/modules/gorm/mysql
github.com/RongStudy/forgeGo/forge/modules/redis
github.com/RongStudy/forgeGo/forge/modules/logger
github.com/RongStudy/forgeGo/forge/dev
```

这些包同属 `github.com/RongStudy/forgeGo` 一个 Go Module，业务项目按需导入。

一个 Go Module 中的 Package 是编译边界，不是独立依赖发布边界。业务程序只 import 所需 Package 时，最终二进制只会链接可达依赖；但同一 Module 的 `go.mod` 仍可能声明多个组件依赖。只有未来确实需要完全隔离组件版本和依赖图时，才考虑拆分多个 Go Modules。

---

## 3. 组件装配与按需启用

组件启用采用三个互不替代的层次：

| 层次 | 决策 | 作用 |
|---|---|---|
| Go import | 业务项目是否引入某个组件 Package | 决定组件实现是否进入该程序的依赖可达图 |
| Module registration | 当前 App 是否注册该模块 | 决定此 App 是否拥有该组件 |
| TOML `enabled` | 已注册模块是否在当前环境初始化 | 决定运行时是否创建连接、启动后台任务 |

约定：

- 业务项目不需要 Redis，就不要 import 和注册 Redis Module。
- 一个模块已注册且配置 `enabled = false` 时，模块不得建立连接或启动后台任务。
- 配置中声明 `redis.enabled = true`，但应用未注册 Redis Module 时，启动应返回清晰错误，不能静默忽略。
- 配置中声明 `redis.enabled = false`，但应用注册 Redis Module 时，应跳过初始化；模块查询接口应返回明确的“未启用”错误，而不是 nil 后触发 panic。
- 不通过 `init()`、反射扫描或全局注册表偷偷引入组件。
- 禁止用 TOML 运行时开关冒充编译期隔离。

### 3.1 开发功能编译隔离

开发能力必须使用单独 Package 和 Go Build Constraints 隔离。推荐 `forge/dev` 包中的文件采用：

```go
//go:build dev
```

开发实现文件可以 import `fsnotify` 并实现文件监听；对应的 `//go:build !dev` 文件提供受限的生产构建实现（例如返回 `ErrDevelopmentFeatureUnavailable`），不得引用 `fsnotify`、源码 watcher、临时构建目录或开发调试操作。

构建约定：

```bash
# 开发构建：编译开发辅助能力
 go run -tags=dev ./cmd/server

# 生产构建：不带 dev tag
 go build -trimpath -ldflags="-s -w" -o ./bin/server ./cmd/server
```

生产构建不允许依赖“运行时 env=production 后不执行 watcher”这一条保护。开发 watcher 实现必须在生产构建的源文件选择阶段就被排除。Go Build Constraints 是编译文件选择机制，见 Go 官方文档：<https://go.dev/src/go/build/doc.go>。

源码热重载本质上是外部开发工具监听源码变化、重新编译并重启进程，不是 Go 进程内替换已加载机器码。推荐将 Air 作为开发工具，不纳入 Toolkit/Forge 运行时 API，也不纳入生产二进制。Air 官方将自身定位为 Go 应用开发期间的 live-reload 工具，并明确不是生产热部署工具：<https://github.com/air-verse/air>。

---

## 4. 环境管理与配置文件组织

### 4.1 环境定义

第一版支持：

- `development`：本地开发环境。
- `test`：自动化测试和集成测试环境。
- `production`：生产环境。

Forge 按传入顺序应用环境选项，默认读取 `FORGE_ENV`。`WithEnvironment` 显式指定环境；后传的 `WithEnvironmentFromEnv` 会清除先前的显式选择，改为读取指定的环境变量。若希望显式选择生效，将 `WithEnvironment` 放在 `WithEnvironmentFromEnv` 之后。

仅 `dev` 构建允许 `development`，并在读取的环境变量未设置时默认选择它。无 `dev` 标签的构建只接受明确选择的 `test` 或 `production`，在读取配置文件前拒绝 `development`。

环境变量只用于选择环境、覆盖敏感值和少量部署参数，不应让整个业务配置变成难以维护的环境变量集合。

### 4.2 配置目录

每个配置文件按功能拆分。建议项目结构：

```text
configs/
├── base/
│   ├── app.toml
│   ├── server.toml
│   ├── logger.toml
│   ├── database.toml
│   ├── redis.toml
│   ├── cron.toml
│   └── observability.toml
├── development/
│   ├── app.toml
│   ├── server.toml
│   ├── logger.toml
│   ├── database.toml
│   ├── redis.toml
│   └── cron.toml
├── test/
│   ├── app.toml
│   ├── server.toml
│   ├── logger.toml
│   ├── database.toml
│   └── redis.toml
└── production/
    ├── app.toml
    ├── server.toml
    ├── logger.toml
    ├── database.toml
    ├── redis.toml
    └── cron.toml
```

不得把所有配置重新塞入一个巨大 `config.toml`。每个功能文件只描述自己领域的配置。

### 4.3 加载优先级

配置加载使用确定且可测试的优先级，从低到高：

1. 组件代码中的安全默认值（仅适用于非敏感、明确可默认的字段）。
2. `configs/base/*.toml`。
3. `configs/{environment}/*.toml`。
4. 环境变量覆盖。
5. 业务项目显式传入的程序化 Override（若提供，必须在文档中说明最高优先级）。

约束：

- 环境目录配置覆盖 base 中相同字段，不同文件负责不同功能域。
- 缺少可选配置文件可以按组件策略处理；已启用组件缺少必需配置必须报错。
- 不允许根据文件系统遍历顺序决定配置优先级。
- 配置来源和最终有效值应可诊断，但密码、Token、DSN 中的凭据必须脱敏。
- 环境变量命名统一采用 `FORGE_` 前缀，例如 `FORGE_ENV`、`FORGE_DATABASE_PASSWORD`、`FORGE_REDIS_ADDR`。
- 字段到环境变量的映射必须显式、稳定、可文档化，不允许依赖含糊的自动猜测。
- `.env` 只作为可选开发便利机制；`.env` 文件不得提交，生产环境由部署平台/密钥系统注入环境变量。
- 不允许把生产密码、API Key、证书私钥提交至 Git。

### 4.4 TOML 解码与校验

推荐 `github.com/pelletier/go-toml/v2`。配置解析应启用严格校验或等价机制：未知字段应产生可读错误，防止拼写错误被忽略。TOML v2 官方项目说明：<https://github.com/pelletier/go-toml>。

配置校验分三层：

1. 语法校验：TOML 是否可解析。
2. 字段校验：必填、范围、枚举、时长、地址格式。
3. 跨组件校验：例如 HTTP TLS 配置必须同时存在证书和私钥；启用 Redis 时 Redis 配置必须完整。

配置错误应包含文件路径、配置键和原因，但不得输出敏感字段值。

---

## 5. 配置热加载与源码热重载

两者必须严格分开。

### 5.1 Go 源码热重载（只在开发阶段）

Go 源码修改后不能在运行中的进程里直接替换已编译代码。开发期间使用外部 watcher：

1. 监听 Go 源码和需要触发构建的资源文件。
2. 防抖，合并短时间内连续事件。
3. 执行 `go build -tags=dev`。
4. 构建失败时保留旧进程继续运行，并显示编译错误。
5. 构建成功后停止旧进程，再启动新进程。
6. 新进程启动失败时显示错误，不应无限重启或吞掉日志。

推荐使用能在编译失败时保持原进程的外部工具。可复制示例的 `make dev` 使用 CompileDaemon；
另提供 `make dev-air` 与 `.air.toml`，供接受 Air 在构建失败后可能重启上一版应用的开发者使用。
两者都是业务项目开发工具，不属于 Forge Runtime。

开发工具应排除：`bin/`、`tmp/`、`vendor/`、`.git/`、`logs/`、`coverage/`、`node_modules/`、生成文件和临时文件，避免重启循环。

### 5.2 配置文件热加载（只在开发构建开启）

配置 watcher 必须支持两种目标：

```go
// 只监听指定文件（内部实际监控其父目录，并按目标文件名过滤）
watcher.WatchFiles("configs/development/logger.toml")

// 监听一个目录
watcher.WatchDirs("configs/development")
```

还应允许组合多个文件和目录。是否递归监听子目录必须显式配置，默认不递归；如果启用递归，新增子目录时需要继续注册 watcher。

推荐底层使用 `fsnotify`。注意其官方说明：子目录不是自动递归监听；编辑器可能通过临时文件 rename/replace 写入，因此监听单个文件本身不够稳健，推荐监听父目录并过滤目标路径。网络文件系统等环境也可能不支持文件通知：<https://github.com/fsnotify/fsnotify>。

#### 事件处理规则

- 监听 `Write`、`Create`、`Rename`、`Remove` 等有意义的事件。
- 忽略 `Chmod` 等无关事件。
- 只处理允许的 `.toml` 文件；忽略 `.tmp`、`.swp`、备份文件和编辑器临时文件。
- 使用 200–500ms 可配置 debounce，短时间多次写入合并成一次 reload。
- 触发 reload 时重新读取完整配置集合，而不是只读取发生变化的一个文件，确保 base + environment overlay 一致。
- 配置文件不存在、临时写入未完成或 TOML 解析失败时，保留上一版有效配置。
- watcher 必须正确处理文件原子替换：监控父目录，而不是仅监控原文件 inode。
- watcher 启动时先加载并校验完整配置，再开启监听；避免启动时有一个无效配置快照。
- watcher 的 Close 必须停止 Goroutine、关闭底层 watcher，并等待退出。

#### Reload 事务

配置热更新不得部分成功。建议流程：

```text
文件事件
   ↓ debounce
读取全部配置文件
   ↓
解析 + 字段校验 + 跨组件校验
   ↓
生成新配置快照
   ↓
各模块 Prepare(old, new)
   ↓ 全部成功
原子发布新快照并 Commit
   ↓
记录 reload 成功
```

任何步骤失败：

- 不替换当前配置快照。
- 不提交已准备的资源变更；已经创建的新资源必须关闭。
- 记录错误和失败文件，但不打印机密值。
- 旧配置和旧资源持续工作。

模块可以实现可选的 `ConfigReloader` 接口，只有明确支持热更新的字段才允许动态生效。没有实现该接口的配置更改，应返回“需要重启”提示或标记为静态字段。

#### 可热更新与不可热更新配置

| 配置 | 默认策略 | 原因 |
|---|---|---|
| Logger minimum level | 支持 | 可原子更新过滤阈值 |
| Logger 输出格式 | 可选支持 | 需要重建 encoder 并原子替换 Core |
| Logger 文件名/轮转策略 | 默认需重启 | Writer 的文件句柄和轮转状态需要安全切换 |
| HTTP 监听地址/端口 | 需重启 | 需要关闭并重建 listener |
| Gin Mode | 需重启 | 应在路由和服务启动前确定 |
| 数据库 DSN/账号 | 需重启 | 重建连接池和处理旧连接生命周期需要显式切换 |
| 数据库连接池参数 | 需重启 | 当前模块未实现数据库配置热更新 |
| Redis 地址/账号 | 默认需重启 | 连接池/Client 的安全切换需要专门的 Provider 设计 |
| Cron 表达式 | 可选支持 | 需停止旧任务并原子注册新任务 |
| 业务开关/限流阈值 | 支持 | 使用不可变配置快照或原子值 |

### 5.3 生产构建的隔离验证

CI 必须分别执行：

```bash
go test ./...
go test -tags=dev ./...
go build ./cmd/server
go build -tags=dev ./cmd/server
```

并检查默认生产构建的依赖/符号中没有开发 watcher 代码（至少通过 package import 测试、构建约束测试和二进制依赖审计验证）。生产代码不得自动读取 `.air.toml`、监听源码目录、创建临时构建目录或启动 go build 子进程。

---

## 6. 日志规范

日志模块必须实现统一级别、结构化字段和严格阈值过滤。

### 6.1 级别与阈值语义

级别从低到高定义为：

`DEBUG < TRACE < INFO < WARN < ERROR < DPANIC < PANIC < FATAL`

`min_level` 表示最低允许输出的严重级别。规则：

```text
允许输出：event.level >= configured.min_level
丢弃日志：event.level < configured.min_level
```

因此：

- `min_level = "debug"` 输出全部级别。
- `min_level = "trace"` 过滤 DEBUG，输出 TRACE 及以上。
- `min_level = "info"` 输出 INFO 及以上。

Zap 原生常规级别没有 TRACE，不能简单使用 `zap.AtomicLevel` 的默认字符串解析来完成 TRACE。建议通过自定义 `LogLevel`、自定义 `LevelEnabler`/Core 或等价的适配层实现 TRACE。内部阈值使用原子变量，以支持开发配置热更新。Zap 的 Core/LevelEnabler 能力见：<https://pkg.go.dev/go.uber.org/zap/zapcore>。

### 6.2 输出能力

- 格式：`console`、`json`。
- 输出：`stdout`、`stderr`、`file`、`both`（both 默认 stdout + file，不应重复写入同一个 destination）。
- 文件按大小或文件名模板对应的日历粒度轮转。`{YmdH}` 按小时，`{Ymd}` 按天，`{Ym}` 按月。
- 历史文件最大数量。
- 历史文件最大保存天数。
- 历史日志压缩。
- 可配置时间格式、时区、调用位置、堆栈策略。
- 支持 `With`/字段附加、命名 Logger、Context 中的 trace_id/request_id 字段。
- 支持 Flush/Sync/Close。
- 不默认开启异步日志队列，避免引入丢日志与背压语义；未来如需异步，必须单独设计容量、阻塞/丢弃策略和关闭 drain。

Toolkit 的同步 RotatingWriter 在有日志写入且到达新日期区间或文件大小上限时触发轮转。轮转时同步执行历史文件清理和 gzip，日历模式也会在打开 Writer 后的首次写入维护历史文件。压缩先写临时文件，成功后原子重命名为 `.gz`，最后删除原文件。维护失败时尽可能继续写入，并在 Close 返回尚未报告的错误。每个日志文件系列由单个进程管理。

### 6.3 标准字段

至少统一以下字段：

- `timestamp`
- `level`
- `message`
- `service`
- `environment`
- `request_id`
- `trace_id`
- `span_id`
- `caller`（按需）

HTTP 请求日志还应包含 method、path、status、latency、client_ip（需考虑代理可信边界），不得默认打印 Authorization、Cookie、密码、完整请求体或敏感查询参数。

---

## 7. 组件生命周期

统一生命周期建议为：

1. LoadConfig：加载、合并和验证配置。
2. Register：注册模块，不建立外部连接。
3. ResolveDependencies：校验依赖并进行拓扑排序。
4. Init：创建资源、连接池和路由，但不启动监听。
5. Start：启动 HTTP Server、Cron、Worker 等后台任务。
6. Wait：等待退出信号或关键服务错误。
7. Shutdown：停止接收新请求、停止后台任务、等待处理中任务。
8. Stop：按逆序释放 Redis、数据库、日志等资源。

要求：

- 每个阶段的错误都必须可追踪。
- Init/Start 部分失败时，按已成功阶段逆序回滚。
- Stop 必须幂等；重复调用不得 panic。
- 所有后台 Goroutine 必须受 context 管理并有退出路径。
- Stop 使用超时 Context，不允许无限等待。
- 先停止入口服务，再停止任务/Worker，最后关闭数据库、Redis 和 Logger。
- HTTP 底层使用 `http.Server.Shutdown(ctx)` 实现优雅关闭，并单独说明 WebSocket/hijacked connection 的清理责任。Go 官方文档说明 Shutdown 会关闭 listener、空闲连接并等待活动连接回到 idle，但不处理 hijacked connections：<https://pkg.go.dev/net/http#Server.Shutdown>。

---

## 8. 安全、可靠性与可观测性

- 所有外部资源初始化必须有连接超时和健康检查。
- 数据库、Redis 密码在日志、错误和诊断输出中必须脱敏。
- 不允许在启动 banner 中输出完整 DSN、环境变量或密钥。
- 默认开启 panic recovery；HTTP panic 需记录 stack，但响应不暴露内部堆栈。
- HTTP access log 应支持敏感 Header/Query 排除名单。
- 配置热加载失败保留旧快照。
- 启动失败必须返回非零错误，不允许以“模块初始化失败但服务仍启动”的方式降级，除非模块明确标为 optional 且有降级策略。
- 健康检查区分 liveness 与 readiness；readiness 应反映必要依赖是否可用。
- 引入 OpenTelemetry/Prometheus 时保持可选，不应让最小 Web 项目被迫引入整套可观测性依赖。

---

## 9. 质量保证与验收

### 9.1 必须通过的命令

```bash
make fmt-check
go vet ./...
go test ./...
go test -race ./...
go test -tags=dev ./...
go test -race -tags=dev ./...
go build ./...
go build -tags=dev ./...
```

### 9.2 主要验收场景

- 只启用 Gin + Logger 时，不创建 MySQL/Redis 连接。
- 注册数据库模块但配置关闭时，不调用 opener；启用通用 SQL 或 GORM 时按装配选择驱动。
- 配置声明 Redis 开启但未注册 Redis 模块时，启动明确失败。
- 配置 TOML 有未知字段时，报出文件和字段路径。
- development 覆盖 base 的同名键；环境变量覆盖文件值。
- 监听单个配置文件可以热加载。
- 监听整个目录可以热加载其中允许的 TOML 文件。
- 编辑器采用 rename/replace 保存文件时仍能检测变更。
- 多次短时间写入只触发一次有效 reload。
- 无效 TOML 不覆盖当前有效配置。
- Logger 的 TRACE/DEBUG 阈值行为符合本文定义。
- 日志轮转按大小工作，历史备份数量/天数/压缩符合配置。
- 进程收到 SIGINT/SIGTERM 时按顺序优雅关闭。
- 启动中途失败时已创建资源被正确回滚。
- 不带 `dev` tag 的生产构建不包含配置 watcher 和源码重载实现。

---

## 10. 实施顺序

1. 建立目录、Go Module、架构约束和最小测试骨架。
2. 完成 Toolkit Config 和 Logger。
3. 完成 Forge Core、Module Registry、生命周期与关闭回滚。
4. 集成 Gin Module。
5. 集成 GORM/MySQL Module、Redis Module。
6. 完成开发构建隔离与配置目录/文件 watcher。
7. 增加 Validator、Cron、HTTP Client 等组件。
8. 增加示例业务项目和完整文档。
9. 做生产构建、race test、故障注入和资源泄漏测试。

**不要先追求组件数量。第一阶段的成功标准是：一个新业务项目只需引入 Forge、配置 TOML、编写 Handler/Service/Repository，即可启动一个可靠的 Gin 服务。**

---

## 11. 参考资料

- Go Build Constraints：<https://go.dev/src/go/build/doc.go>
- Go Modules Reference：<https://go.dev/ref/mod>
- Air：<https://github.com/air-verse/air>
- fsnotify：<https://github.com/fsnotify/fsnotify>
- pelletier/go-toml v2：<https://github.com/pelletier/go-toml>
- Uber Zap：<https://github.com/uber-go/zap>
- Zap Core：<https://pkg.go.dev/go.uber.org/zap/zapcore>
- RotatingWriter：`../toolkit/logger/internal/rotatewriter/`
- Gin：<https://github.com/gin-gonic/gin>
- GORM：<https://gorm.io/>
- go-redis：<https://github.com/redis/go-redis>
- net/http Server.Shutdown：<https://pkg.go.dev/net/http#Server.Shutdown>
