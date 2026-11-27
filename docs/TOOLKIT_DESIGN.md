# Toolkit：组件设计与实现规范

- 文档版本：1.0
- 对应总体设计：`DESIGN.md`
- 定位：可脱离 Forge 独立使用的 Go 基础设施组件集合


## Go 版本要求

Toolkit 与 Forge 使用同一 Go 版本基线：

- 最低 Go 版本：**1.26.0**，每个 `go.mod` 声明 `go 1.26.0`。
- 开发、CI 和发布构建基准：**Go 1.26.11**。
- 根模块建议声明 `toolchain go1.26.11`；未来拆分多个 Module 时，每个 Module 都必须显式声明 `go 1.26.0`。
- 所有直接和间接依赖必须兼容 Go 1.26；升级依赖时检查其最低 Go 版本。
- 不使用 Go 1.27+ 才提供的语言特性或标准库 API；不为了追求新语法而牺牲可读性。
- 不得由依赖升级自动修改 `go` directive 或 `toolchain`；版本基线变更必须经过项目级评审并同步更新 CI。

## 1. Toolkit 的职责

Toolkit 为 Go 应用提供统一、可复用的基础设施封装。它不负责启动整个业务应用，不管理 Gin Server 生命周期，也不隐式读取项目目录中的配置文件。

Toolkit 的组件必须满足：

1. 可独立 import 和使用。
2. 通过显式 Config 初始化，不依赖全局单例。
3. 构造函数不产生隐藏副作用；连接和后台任务在明确的方法中建立。
4. 提供 `Close` 或等价资源释放方法。
5. 保留成熟第三方库的原生能力，提供 `Raw()` / 原生对象访问入口。
6. 错误使用 `%w` 包装，保留错误链。
7. 不在库内部调用 `log.Fatal`、`os.Exit` 或 panic 处理普通错误。
8. 默认安全，密码和 Token 不进入日志。
9. API 稳定、配置结构可测试，必要时支持注入接口做单元测试。

## 2. 推荐目录

```text
toolkit/
├── config/
│   ├── config.go
│   ├── loader.go
│   ├── source.go
│   ├── merge.go
│   ├── env.go
│   ├── validate.go
│   └── errors.go
├── logger/
│   ├── logger.go
│   ├── config.go
│   ├── level.go
│   ├── zap.go
│   ├── rotation.go
│   ├── context.go
│   └── writer.go
├── database/
│   ├── config.go
│   ├── database.go
│   └── mysql/              # 可选 MySQL opener
├── redis/
│   ├── config.go
│   ├── client.go
│   └── health.go
├── validator/
├── cron/
├── httpclient/
├── cache/                 # 可后续实现
└── internal/              # 仅放 Toolkit 内部实现
```

第一阶段仅实现 Config、Logger、Database、Redis；其他组件先定义边界和路线，不要为了目录完整而提交空实现。

---


---

## 3. Config Toolkit

### 3.1 职责与边界

Config Toolkit 负责：

- 加载多个 TOML 文件。
- 按固定优先级合并配置。
- 环境变量覆盖。
- 将配置解码到强类型结构体。
- 严格检查未知字段、必填字段和字段值。
- 提供不可变配置快照/只读访问。
- 支持重新加载配置快照的核心 API。

Config Toolkit 本身不应该在所有环境默认启动文件监听。**文件监听器属于开发期扩展，由 `forge/dev` 提供；Config Toolkit 只提供可安全替换的 Snapshot/Reload 能力。**

### 3.2 推荐 API 形态

以下是设计目标示意，实际签名可在实现中做 idiomatic 调整，但不能改变语义：

```go
type Environment string

const (
    Development Environment = "development"
    Test        Environment = "test"
    Production  Environment = "production"
)

type LoadOptions struct {
    BaseDir      string
    Environment  Environment
    EnvPrefix    string
    Strict       bool
    Overrides    map[string]any
}

type Loader interface {
    Load(ctx context.Context, opts LoadOptions) (*Snapshot, error)
}

type Snapshot interface {
    Environment() Environment
    Files() []string
    Decode(name string, dst any) error
    Value(key string) (any, bool)
    Version() uint64
}
```

`Snapshot` 必须是只读快照。业务代码不得获得内部可变 Map 指针。重新加载得到新 Snapshot 后，通过原子指针或锁保护的方式发布。

### 3.3 文件约定

配置按业务功能拆分，不把所有配置塞入一个文件：

```text
configs/
├── base/
│   ├── app.toml
│   ├── server.toml
│   ├── logger.toml
│   ├── database.toml
│   ├── redis.toml
│   └── cron.toml
├── development/ ...
├── test/ ...
└── production/ ...
```

每个文件只管理一个领域：

| 文件 | 配置归属 |
|---|---|
| `app.toml` | 服务名、版本、环境、关闭超时、时区等应用公共信息 |
| `server.toml` | HTTP 地址、端口、超时、TLS、Gin Mode |
| `logger.toml` | 等级、格式、输出目标、轮转 |
| `database.toml` | DSN/连接地址、连接池 |
| `redis.toml` | 地址、认证、DB、Pool、超时 |
| `cron.toml` | 定时任务时区、任务调度参数 |
| `observability.toml` | Metrics、Tracing、采样等 |

### 3.4 加载及覆盖规则

严格按下列顺序合并：

1. 代码安全默认值。
2. `base` 目录对应配置。
3. 当前环境目录对应配置。
4. 环境变量。
5. 显式程序化 Override。

合并应是递归字段级覆盖，而不是整个文件替换；标量值由高优先级覆盖，数组/列表按整体替换处理，不进行隐式拼接。不同配置文件之间不得因 map 遍历顺序产生不确定结果。

约束：

- 不自动把任意环境变量注入任意配置字段。
- 使用显式 mapping，例如 `FORGE_DATABASE_MAX_OPEN_CONNS` 对应 `database.max_open_conns`。
- 配置文件解析错误时必须报告文件路径和 TOML 行列信息（底层库能提供时）。
- Strict 模式下未知字段报错。
- 字段缺失应由组件配置结构决定是否采用默认值或报错。
- 对 DSN、密码等敏感配置提供脱敏输出。
- 默认不支持在 TOML 文件中展开 shell 变量，避免复杂、不可预测的插值规则；敏感字段使用环境变量覆盖。

### 3.5 热更新接口

Toolkit Config 提供构造新快照、校验和发布机制，但不内置 fsnotify watcher。

推荐抽象：

```go
type SnapshotStore interface {
    Current() *Snapshot
    Replace(next *Snapshot) error
}

type ReloadParticipant interface {
    PrepareReload(ctx context.Context, old, next *Snapshot) (PreparedChange, error)
}

type PreparedChange interface {
    Commit()
    Rollback()
}
```

要求：

- `PrepareReload` 只准备，不改变当前生产资源。
- 所有参与模块 Prepare 成功后，才能发布新快照并 Commit。
- 任意 Prepare 失败，已 Prepare 的对象按逆序 Rollback。
- `Commit` 设计为不可失败操作；若确实可能失败，必须在 Prepare 阶段提前完成所有可失败动作。
- 快照发布使用原子替换或明确的同步机制。
- 原配置必须保持有效直到整个 reload 事务完成。

### 3.6 推荐依赖

- TOML：`github.com/pelletier/go-toml/v2`
- 环境变量映射：优先自实现小而明确的映射层，或评估成熟配置库；不要为了一个 TOML loader 引入过重配置框架。

---

## 4. Logger Toolkit

### 4.1 目标

提供统一结构化日志接口，支持 Trace 到 Fatal 的标准级别、阈值过滤、Console/JSON、多个输出目标、日志轮转、字段上下文、动态调整级别和资源关闭。

底层采用 Zap + Toolkit 自有同步 RotatingWriter。Toolkit 不应暴露过度简化的 `Println` 风格作为唯一 API。

### 4.2 日志等级和严格过滤

定义：

```go
type Level int8

const (
    TraceLevel Level = -2
    DebugLevel Level = -1
    InfoLevel  Level = 0
    WarnLevel  Level = 1
    ErrorLevel Level = 2
    DPanicLevel Level = 3
    PanicLevel Level = 4
    FatalLevel Level = 5
)
```

过滤规则只有一个：`eventLevel >= minLevel` 时输出，否则丢弃。

| min_level | TRACE | DEBUG | INFO | WARN | ERROR |
|---|---:|---:|---:|---:|---:|
| `trace` | 输出 | 输出 | 输出 | 输出 | 输出 |
| `debug` | 丢弃 | 输出 | 输出 | 输出 | 输出 |
| `info` | 丢弃 | 丢弃 | 输出 | 输出 | 输出 |
| `warn` | 丢弃 | 丢弃 | 丢弃 | 输出 | 输出 |
| `error` | 丢弃 | 丢弃 | 丢弃 | 丢弃 | 输出 |

注意：TRACE 比 DEBUG 更低。配置 `min_level = "trace"` 并不会屏蔽 DEBUG；若希望屏蔽 TRACE，应设置 `min_level = "debug"`。

Zap 的默认级别集合不包含 TRACE，因此必须显式实现 TRACE 映射。推荐实现自定义 LevelEnabler 或包装层，并用 `atomic.Int32`（或等效原子类型）保存阈值。不得仅靠字符串比较实现运行期过滤，也不得在 `Trace()` 方法中绕过 Core 的过滤。

### 4.3 Logger API

推荐接口：

```go
type Logger interface {
    Trace(msg string, fields ...Field)
    Debug(msg string, fields ...Field)
    Info(msg string, fields ...Field)
    Warn(msg string, fields ...Field)
    Error(msg string, fields ...Field)
    DPanic(msg string, fields ...Field)
    Panic(msg string, fields ...Field)
    Fatal(msg string, fields ...Field)

    With(fields ...Field) Logger
    Named(name string) Logger
    Sync() error
    Close() error
    SetMinLevel(level Level) error
    MinLevel() Level
    Raw() *zap.Logger
}
```

`Field` 应允许直接转换或包装 Zap Field，避免重复造字段类型。若设计自己的 Field，必须提供无损扩展的 Raw Zap Field 适配。

`Fatal` 的行为应谨慎：底层库中不建议直接 `os.Exit`，因为它会跳过 defer/Close。建议 Toolkit Logger 将 Fatal 定义为写入 fatal 级别日志，进程退出由 App 主流程决定；或者明确区分 `Fatal` 和 `FatalAndExit`，默认不提供自动退出。

### 4.4 配置结构

```toml
[logger]
enabled = true
min_level = "debug"
format = "console"       # console | json
output = "stdout"        # stdout | stderr | file | both
caller = true
stacktrace_level = "error"

[logger.file]
filename = "./logs/app.log"
max_size_mb = 100
max_backups = 10
max_age_days = 7
compress = true
local_time = false
```

字段含义：

- `min_level`：最低输出级别，必须支持 trace/debug/info/warn/error。
- `format`：console 适合开发，json 适合生产日志采集；生产默认 json。
- `output`：输出目的地。
- `filename`：仅在 file/both 时要求。
- `max_size_mb`：单个日志文件大小阈值。
- `max_backups`：历史文件数量上限。
- `max_age_days`：历史文件保留时间。
- `compress`：是否压缩轮转文件。

### 4.5 轮转与并发注意事项

在 `toolkit/logger/internal/rotatewriter` 实现文件轮转层，而非重写结构化日志系统。支持大小轮转、备份数量、保留天数、gzip、Sync 和幂等 Close；Close 后 Write 返回明确错误。所有文件操作由 Mutex 保护，不创建任何后台 Goroutine。

Write 仅在轮转时同步执行清理和压缩，不在每条记录上扫描历史。gzip 先写临时文件，完整关闭并 Sync 后原子重命名为 .gz，最后删除源文件；失败必须保留源日志。维护失败不能破坏当前日志写入，内部保留错误并在 Close 返回尚未报告的维护错误。第一版接受同步维护延迟，未来异步实现必须另行设计 stop/done、有界队列和等待退出。

- 不允许多个 Logger/RotatingWriter 实例同时写同一个路径；不支持多进程共享文件。不依赖 Lumberjack、不维护其 Fork。
- 同一进程内 Logger 初始化应集中管理，避免重复实例。
- Close 时确保缓冲/文件句柄关闭。
- rotation 配置变化默认需要重启；第一版不要实现复杂的文件句柄热切换。

### 4.6 结构化字段

标准字段建议：`service`、`environment`、`request_id`、`trace_id`、`span_id`、`module`、`caller`。

禁止默认记录：密码、Token、Cookie、Authorization、数据库完整 DSN、私钥、完整请求体。

### 4.7 测试要求

- 每种 min_level 对每个等级进行表驱动测试。
- 验证 Trace 级别可正确编码为 `TRACE`。
- 动态修改 min_level 并发调用时通过 `go test -race`。
- 文件轮转、最大备份数、过期清理、压缩均有集成测试。
- Close 后写入行为明确（返回错误或 no-op，必须固定）。
- 多输出 destination 不得重复写日志或丢失错误。

---

## 5. Database Toolkit

### 5.1 定位

Toolkit 只管理 `database/sql` 连接池：配置、探活、启动失败回滚、关闭和原生对象暴露。业务显式提供 opener；通用包不导入 ORM 或驱动，不维护驱动白名单。MySQL 的 DSN 和拨号配置在可选的 `toolkit/database/mysql` 中处理；GORM 方言由上层选定。

### 5.2 建议 API

```go
type OpenFunc func(context.Context, Config) (*sql.DB, error)

func Open(ctx context.Context, cfg Config, opener OpenFunc) (*Database, error)
func (db *Database) SQLDB() (*sql.DB, error)
func (db *Database) Ping(ctx context.Context) error
func (db *Database) Close() error
```

`Open` 接管 opener 返回的池，包括出错时返回的部分结果；opener 要为每个实例创建独占池，遵守初始化 context。

### 5.3 配置

```toml
[database]
enabled = true
dsn = "${由环境变量覆盖，不建议在仓库中保存真实密码}"
max_idle_conns = 10
max_open_conns = 100
conn_max_lifetime = "1h"
conn_max_idle_time = "10m"
connect_timeout = "5s"
ping_on_start = true
```

不要在正式配置文件里写真实密码。推荐由环境变量注入 DSN 或 Password；配置格式最终应明确采用 `dsn` 或拆分连接字段之一，避免两种方式混用造成歧义。

### 5.4 行为要求

- 通用配置只校验池的参数，由 opener 判断是否需要 DSN 以及如何校验。驱动由 Go 代码选择。
- 配置连接池上限、空闲连接数、最大生命周期和最大空闲时间。
- 启动时按配置 Ping；失败返回启动错误。
- 禁止自动执行生产 Schema 迁移。
- Migration 建议使用独立 SQL migration 工具/目录（例如 Goose）；迁移是否执行由业务部署流程控制，不在每次服务启动时无条件执行。
- 初始化、探活和关闭错误默认脱敏；通用包不记录 SQL。
- Close 必须关闭底层 `*sql.DB`。
- 如提供事务 Helper，必须使用 context 并保证 rollback/commit 处理明确。
- DSN 和连接池参数变更当前需要重启。

### 5.5 测试

使用标准库 connector 边界进行故障注入，验证禁用、超时、脱敏、回滚和幂等关闭。使用实际 SQLite 和隔离 MySQL 容器验证不同驱动上的查询、事务、Ping 和关闭；审计通用包不依赖具体驱动。

---

## 6. Redis Toolkit

### 6.1 定位

推荐 `github.com/redis/go-redis/v9`。Toolkit 负责连接配置、连接池、Ping、健康检查和关闭，不复制 Redis 命令 API。

### 6.2 建议 API

```go
type Client struct { /* redis client */ }

func Open(ctx context.Context, cfg Config) (*Client, error)
func (c *Client) Raw() redis.UniversalClient
func (c *Client) Ping(ctx context.Context) error
func (c *Client) Close() error
```

第一版建议支持单节点 Redis；Cluster、Sentinel 可在配置结构中预留清晰扩展，不要一开始同时实现所有部署模式。

### 6.3 配置

```toml
[redis]
enabled = false
mode = "single"          # single；cluster/sentinel 后续扩展
addr = "127.0.0.1:6379"
username = ""
password = ""
db = 0
pool_size = 20
min_idle_conns = 5
dial_timeout = "3s"
read_timeout = "2s"
write_timeout = "2s"
pool_timeout = "4s"
ping_on_start = true
```

### 6.4 行为要求

- 禁用时不创建 Client。
- 启用时校验地址、DB、超时和 Pool 配置。
- 启动阶段按设置执行 Ping。
- Close 关闭底层 Redis Client。
- 密码必须脱敏。
- 默认不重试无限次；重试策略有次数、退避和总超时上限。
- 不默认自动选择 DB/Key Prefix；业务项目可按租户/业务规范定义前缀。
- Redis endpoint/password 变更默认需重启。

---

## 7. Validator Toolkit

推荐使用 `github.com/go-playground/validator/v10`。

职责：
- 统一初始化 validator。
- 统一注册自定义规则。
- 统一错误翻译和字段名映射。
- 保留底层 validator 实例访问能力。

不要在 Toolkit 中定义业务 DTO 或业务校验规则。业务项目负责 struct tag 和业务校验。

---

## 8. Cron Toolkit

推荐使用 `github.com/robfig/cron/v3`。

要求：
- 时区显式配置，默认 UTC 或业务约定时区，不依赖宿主机时区。
- 支持任务注册、启动、停止。
- 支持防止任务重叠执行的可选策略。
- 任务错误通过统一 Logger 记录。
- Stop 等待正在执行任务的行为和超时必须明确。
- 配置热更新仅在模块实现可恢复的任务重注册方案后开放。

---

## 9. HTTP Client Toolkit

第一阶段可基于标准库 `net/http` 封装，避免引入不必要依赖。

要求：
- 共享 Transport 和连接池，不要每个请求创建新 Client。
- 默认必须设置 Timeout。
- 支持 Context。
- 支持最大空闲连接数、每主机连接数、TLS 配置。
- 重试默认关闭；开启重试时只对可重试错误/方法执行，并设置最大次数、退避和幂等约束。
- 日志脱敏，不记录完整 Authorization。

---

## 10. 依赖建议与版本策略

| 能力 | 推荐依赖 | 备注 |
|---|---|---|
| TOML | pelletier/go-toml/v2 | 严格解码 |
| Logger | uber-go/zap | 自定义 TRACE 适配 |
| Log Rotation | Toolkit RotatingWriter | 同步、无后台 Goroutine、单进程写单文件 |
| ORM | gorm.io/gorm | 只在可选 Forge GORM 适配器中引入 |
| MySQL Driver | go-sql-driver/mysql、gorm.io/driver/mysql | 只在显式选择 MySQL 时引入 |
| Redis | redis/go-redis/v9 | 保留原生客户端 |
| Validation | go-playground/validator/v10 | 业务校验仍归业务项目 |
| Cron | robfig/cron/v3 | 显式时区 |
| File Watch | fsnotify/fsnotify | 只在 Forge dev Package 中引用 |

版本管理要求：

- 不使用 `@latest` 作为提交代码的版本策略。
- 使用稳定版本和 Go Module 版本锁定；升级需跑完整测试。
- 不为了“预留兼容”无理由同时包装多套 ORM/Redis 客户端。
- 检查直接依赖与间接依赖的许可证、维护状态和最低 Go 版本。

---

## 11. Toolkit 测试标准

- 每个 Package 有公开 API 单元测试。
- 外部资源有可选集成测试（MySQL/Redis 可通过 Docker Compose 启动）。
- 配置字段、边界值和非法输入必须有表驱动测试。
- 并发读写和动态 Logger Level 必须跑 Race Detector。
- 所有资源必须测试 Close 和重复 Close。
- 测试不能依赖本机固定端口或真实生产凭据。
- 示例代码必须可以编译。

---

## 12. 官方参考

- TOML v2：<https://github.com/pelletier/go-toml>
- Zap：<https://github.com/uber-go/zap>
- Zap Core：<https://pkg.go.dev/go.uber.org/zap/zapcore>
- RotatingWriter：`../toolkit/logger/internal/rotatewriter/`
- GORM：<https://gorm.io/>
- go-redis：<https://github.com/redis/go-redis>
- fsnotify：<https://github.com/fsnotify/fsnotify>
- validator：<https://github.com/go-playground/validator>
- robfig/cron：<https://github.com/robfig/cron>
