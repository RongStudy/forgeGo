# Forge Toolkit HTTP Client：第一阶段研究与架构设计

**状态：研究与 Phase 2A-Design 已完成。** 文档描述完整组件的设计；交付与验证范围见 [实施说明](httpclient-implementation.md)，使用方式见 [Toolkit HTTP Client](../../toolkit/httpclient/README.md)，行为契约见 [HTTP Client API 设计](httpclient-api-design.md)。上游候选库版本核查日期：2026-11-26；幂等行为另核对 Go `go1.26.11` 标签源码。

**推荐策略 A。** 使用 Go 标准库 `net/http` 完成 HTTP 通信，由 Toolkit 提供请求、策略和传输助手。初版完整组件纳入流式 multipart、原子下载和 SSE；限流与熔断保持可组合，遥测导出可选。Resty 和 Req 均不作为必选引擎。

## A. 现有仓库分析

| 现状 | 集成结论 |
|---|---|
| 根 [`go.mod`](../../go.mod) 是唯一模块：`github.com/RongStudy/forgeGo`，声明 `go 1.26.0` 和 `toolchain go1.26.11`。[CI](../../.github/workflows/ci.yml) 固定 1.26.11，本机工具链为 `go1.26.11 darwin/arm64`。 | 在现有模块中新增包，不建嵌套模块或生成 SDK。Toolkit 可独立导入，但未独立版本化；分包不隔离根模块依赖图。 |
| [`docs/DESIGN.md`](../DESIGN.md)、[`docs/TOOLKIT_DESIGN.md`](../TOOLKIT_DESIGN.md)、[`docs/FORGE_DESIGN.md`](../FORGE_DESIGN.md) 明确 Toolkit 不依赖 Forge，适配器显式按需装配。现有 Toolkit 包含 config、logger、logcontext、database、Redis 和 collection；Gin 处理入站，未发现共享出站客户端。 | 核心放 `toolkit/httpclient`，适配器放 `forge/modules/httpclient`。HTTP 核心不导入 Gin、GORM、Redis、Zap 或 TOML。 |
| [`toolkit/config/loader.go`](../../toolkit/config/loader.go)、[`schema.go`](../../toolkit/config/schema.go)、[`snapshot.go`](../../toolkit/config/snapshot.go) 支持严格 TOML、类型化解码、递归键校验和只读快照；现 Loader 只读每层顶层 TOML，不读子目录。 | 新增受限命名文件源接入**同一** Loader 事务，严格解析本层公共及 `services`，保留每个字段真实来源。其余组件继续走既有优先级；不开第二套环境扫描或运行期配置解析。 |
| [`forge/module.go`](../../forge/module.go)、[`config.go`](../../forge/config.go)、[`container.go`](../../forge/container.go)、[`lifecycle.go`](../../forge/lifecycle.go) 支持 `ConfigSpec`、依赖排序、仅在 Init 阶段按模块名发布、`forge.Get[T]`、逆序关闭及部分初始化回滚。已知可选配置段没有 `httpclient`。 | 只以 `httpclient` 发布一个不可变命名注册表，不逐服务注册资源。第二阶段若要沿用缺少适配器时的诊断，须把 HTTP 加入已知配置段；当前未知配置段错误不等同于该诊断。 |
| [`forge/modules/logger`](../../forge/modules/logger/module.go) 将 `slog` 风格的 `App.Log` 桥接到 Toolkit Logger；[`toolkit/logcontext`](../../toolkit/logcontext/context.go) 提供请求、trace、span ID；[`toolkit/internal/safeerr`](../../toolkit/internal/safeerr/error.go) 保留底层原因而不打印其内容。 | 使用与 `slog` 形状一致的日志回调，桥接 `App.Log` 并复用 `logcontext`。类型化 HTTP 错误遵循 `safeerr` 的约定，同时保留自身元数据。HTTP 模块不拥有 Logger。 |
| [`forge/config_watch_dev.go`](../../forge/config_watch_dev.go) 仅在开发构建支持重载；[`forge/dev/config_watch.go`](../../forge/dev/config_watch.go) 默认从现有 snapshot 文件推断监听目录。 | HTTP 配置静态；开发监听须包含可能尚未存在的 `services`，且在通用缺文件判断前识别 HTTP 增删。出站客户端不做启动 ping，不自带通用 readiness 探针。 |

## B. 库对比

### 版本、兼容性、依赖与维护

| 候选项 | 版本与维护证据 | Go 最低版本、依赖和稳定性 |
|---|---|---|
| 标准库 | [Go 1.26 发布说明][go126]、[发布历史][gorel]和带版本的 `Client` / `Transport` 源码，见证据 1。1.26.11 发布于 2026-11-10，包含 `net/http` 修复。 | Go 1 兼容承诺；修复随工具链分发。HTTP/1.1、HTTP/2、TLS、JSON、multipart 和 SOCKS5 代理配置不需第三方模块。应用须用修复后的工具链重新构建。 |
| **Resty v2 稳定线** | [`github.com/go-resty/resty/v2` v2.17.2][r2]，2026-02-14，核查时最新已发布的稳定版；`v2` 分支头与该标签一致。该版回移了请求头深拷贝修复；不能据此假定后续回移节奏。 | [标签版模块声明][r2mod]要求 Go 1.23.0，依赖 `x/net` v0.43.0、`x/time` v0.12.0；声明 `x/time` 不等于提供了令牌桶。比 Req 依赖少；v2 成熟稳定，但不能无缝换成 v3。 |
| **Resty v3 候选版与开发线** | [`resty.dev/v3` v3.0.0-rc.4][r3]，2026-09-06，为候选版，不是稳定 `v3.0.0`。[2026-11-15 的开发快照][rdev]包含 rc.4 之后的响应截断与部分正文修复；开发活跃，未发版修复不归到 rc.4。 | [标签版模块声明][r3mod]要求 Go 1.23.0，依赖 `x/net` v0.43.0。[迁移指南][rmig]记录多项破坏性变化。RC 修复涉及 multipart、生命周期与正文处理；稳定版发布后可重评，不自动采用。 |
| **Req v3 稳定线** | [`github.com/imroc/req/v3` v3.61.0][q3]，2026-08-13，核查时最新稳定发布。所核查 [`master` 快照][qdev]显示 9 月仍有依赖更新。近期版本增加有界读取和 DNS 设置，[v3.60.0 发布说明][q360]也记录了 v3 内的破坏性变化。 | [标签版模块声明][qmod]要求 Go 1.25.0，九项直接依赖：Brotli、`klauspost/compress`、`go-querystring`、Digest、`quic-go`/`qpack`、uTLS、`x/net`、`x/text`。[该版 CI][qci]面向 Go 1.25.x、1.26.x。`internal/http2` 和 `internal/http3` 中维护的协议代码增加上游同步和安全审查成本。 |

兼容性结论来自源码、模块声明和上游 CI 定义，未在本地编译候选库。Forge 已选择 `x/net` v0.60.0、`quic-go` v0.59.1；Go 的最小版本选择不会因这些候选库降级 `x/net`，但 Req 要求 `quic-go` v0.61.0，会改变共享图中包括 Gin 在内的依赖解析。`x/net` v0.60.0 声明 Go 1.26.0。日后如需新增依赖，必须审查选中的传递模块、许可证和安全公告，并以 `GOTOOLCHAIN=local` 分别验证 **1.26.0** 与 **1.26.11**，不得静默修改版本声明。

许可证：Go 为 BSD 风格，Resty 和 Req 为 MIT；主库许可证不代替传递依赖审查。版本依据是项目的发布记录与对应标签，不是文档网站首页的功能清单或下载量。

### 能力矩阵

**原生（Native）**：Go 标准原语直接提供；**内建（Built-in）**：库提供专门实现；**扩展（Extension）**：须用明确扩展点自行组合或编写策略；**外部（External）**：该项集成依赖外部包；**不支持（Unsupported）**：指所列范围内没有合适的第一方功能。库一栏的「原生」表示直接暴露或委托标准原语。能挂钩子不等于内建了策略；表中以标签版而非开发分支为准。

| 能力 | `net/http`（Go 1.26） | Resty v2.17.2 | Resty v3 rc.4 | Req v3.61.0 |
|---|---|---|---|---|
| 标准/自定义 HTTP 方法 | 原生：`NewRequestWithContext`、`Do`、便捷方法 | 内建：方法与 `Execute` | 内建：方法与 `Execute` | 内建：方法与 `Send` |
| JSON 请求、响应 | 扩展：用 `encoding/json` 组合正文与解码目标 | 内建：JSON/XML 与成功/错误目标 | 内建：结果/错误目标，可注册媒体类型编解码 | 内建：JSON/XML、结果/错误目标、替换编解码 |
| 查询参数和头 | 原生：`url.Values`、`http.Header`；扩展：基址和路径模板 | 内建：默认及请求级路径/查询/头 | 内建：默认、顺序和路径/查询助手 | 内建：默认和请求级设置 |
| 多客户端 | 原生：独立实例 | 内建：`New`；`Clone` 不隔离全部状态 | 内建：`New`/`Clone(ctx)`，有生命周期要求 | 内建：`C()`/`Clone`；可不使用包默认实例 |
| 连接池 | 原生：`Transport` 池及闲连接清理 | 原生：复用 Go Transport | 原生：复用 Go Transport | 内建：Req 池和闲连接清理 |
| 认证 | 原生：Basic、可选 cookie jar；扩展：Bearer/API Key 注入 | 内建：Basic、Bearer、Digest；扩展：API Key | 内建：Basic、Bearer、客户端级 Digest；扩展：API Key | 内建：Basic、Bearer、Digest；扩展：API Key |
| OAuth 2.0 / 刷新 | 外部：OAuth2 token source | 外部：token source | 外部：文档给出 `x/oauth2` 示例 | 外部：token source |
| 自定义签名 | 扩展：请求变更或 `RoundTripper` | 扩展：原生请求发送前钩子 | 扩展：原生请求构建阶段的中间件 | 扩展：请求或传输中间件 |
| 重试、退避 | 原生：有限的底层重放；扩展：操作级重试 | 内建：尝试设置、退避抖动、条件与钩子；扩展：解析 `Retry-After` | 内建：次数、条件、延时、抖动及 429/503 的 `Retry-After` | 内建：启用重试、条件/钩子与退避；扩展：`Retry-After` |
| 幂等支持 | 原生：部分 H1 重放按方法、标记、`GetBody`；H1 未写出和 H2 部分路径另有规则。不是业务保证 | 扩展：按方法/业务键约束 | 内建：幂等方法门槛；扩展：业务键契约 | 扩展：方法/业务键门槛；内建：标准执行路径检查可重放 |
| 中间件与钩子 | 扩展：组合 `RoundTripper`、重定向、`httptrace` | 内建：请求前后、原生发送前、错误、重试 | 内建：前后中间件、成功/错误/无效/生命周期钩子 | 内建：原生传输及 Req 层包装、前后中间件、错误钩子 |
| Multipart 上传 | 原生：`mime/multipart.Writer`；扩展：与请求组合 | 内建：字段、文件、reader；整份 multipart 缓冲 | 内建：字段、文件、reader，流式及进度 | 内建：文件、reader，流式 multipart 与进度 |
| 流式上传 | 原生：流式正文；扩展：multipart 生产者生命周期 | 原生：不强制算长时用 `io.Reader`；不支持：流式 multipart API | 内建：流式 multipart；原生：reader 正文 | 内建：流式 multipart；原生：reader 正文 |
| 文件下载 | 扩展：`io.Copy` 加状态、文件名、临时文件策略 | 内建：存文件 | 内建：存文件 | 内建：文件或 `io.Writer`、进度 |
| 大文件与续传 | 原生：字节流；扩展：限额、Range、续传、并行 | 内建：流式文件输出，multipart 上传会缓冲；扩展：续传 | 内建：流式传输；扩展：基于校验器的续传 | 内建：流式传输和 `ParallelDownload`；扩展：可靠续传和原子发布 |
| 流式响应 | 原生：`Response.Body`，显式关闭 | 内建：关闭解析后使用原始响应 | 内建：关闭解析，提供流式正文 API | 内建：关闭自动读且不设置解码目标，访问内嵌原生响应 |
| 响应体上限 | 扩展：客户端有界 reader；原生：响应头上限 | 内建：`SetResponseBodyLimit` 有适用模式；原始直读、写文件需单独核对 | 内建：`SetResponseBodyLimit` 有适用模式；使用原始模式时不能假定受相同保护 | 内建：`SetMaxResponseSize` 可选，含对响应流的包装；需设置非零值 |
| SSE | 扩展：在流上实现 parser/重连 | 不支持：专用 SSE 客户端 | 内建：`SSESource`、监听、重连 | 不支持：专用 SSE 客户端 |
| 代理和 TLS | 原生：HTTP、HTTPS、SOCKS5/5h、TLS、根和客户端证书 | 内建：Go Transport 上的代理和证书设置 | 内建：代理、证书及可选证书重载 | 内建：代理、TLS/证书设置、原生访问和自定义握手 |
| 自定义 DNS | 原生：`net.Resolver`、`net.Dialer`、`Transport.DialContext`；扩展：策略 | 扩展：自定义 Go 拨号器/Transport | 原生：可配置拨号器；扩展：解析策略 | 内建：HTTP/1、HTTP/2 的 `SetResolver`/`SetHosts`，不覆盖代理或 HTTP/3 |
| HTTP/2 | 原生：TLS 协商、可显式设 `Protocols` | 原生：标准库协商 | 原生：标准库协商 | 内建：自己的可配置 HTTP/2 实现，另有 HTTP/3 路径 |
| 错误处理 | 原生：传输错误和状态码；扩展：分类、状态错误和诊断预览 | 内建：错误目标、状态判断、钩子；状态失败不自动成为 Go error | 内建：状态判断、错误结果及中间件错误传递，仍需区分状态和传输 | 内建：`Response.Err`、结果状态及错误目标，两者分别检查 |
| 日志和脱敏 | 扩展：结构化字段、安全脱敏；dump 不等于脱敏 | 内建：调试/日志/回调；扩展：安全脱敏 | 内建：调试格式/回调/限制；扩展：生产脱敏 | 内建：日志、dump、选择正文；扩展：秘密脱敏 |
| OpenTelemetry | 外部：如 transport 层 `otelhttp` | 外部：OTel/自定义 transport | 外部：OTel/自定义 transport | 外部：OTel/Req transport 包装器 |
| 指标 | 扩展：`RoundTripper`/`httptrace` 计时；外部：Prometheus 导出 | 扩展：钩子、trace 数据；外部：导出器 | 扩展：钩子、trace 数据；外部：导出器 | 扩展：中间件和 trace 数据；外部：导出器 |
| 速率限制 | 扩展：准入策略 | 扩展：`SetRateLimiter` 接口存在，但 `Allow()` 由调用方提供 | 内建：rc.4 的 `SetRateLimiter`、令牌桶、滑动窗口 | 扩展：用中间件；标签版未发现通用限速器 |
| 请求并发限制 | 扩展：许可覆盖正文生命周期，连接上限不是请求上限 | 扩展：中间件 | 扩展：中间件；限速不等于限并发 | 扩展：中间件；并行下载 worker 只约束单次下载 |
| 熔断 | 扩展：中间件/状态或外部实现 | 扩展：标签版无内建熔断 | 内建：连续失败/失败比例熔断，支持策略 | 扩展：标签版无内建熔断 |
| 自定义传输 | 原生：任意 `http.RoundTripper` | 内建：`SetTransport`、`GetClient` | 内建：`SetTransport`、通用和原生访问器 | 内建：Req `Transport`、包装器、原生 `GetClient`；直接替换原生 transport 可能跳过 Req 特性 |
| 自定义函数 | 原生：重定向、拨号、代理、TLS、trace 回调；扩展：策略 | 内建：钩子、编解码与重试函数 | 内建：中间件、编解码、重试/限流/熔断/调试策略 | 内建：请求/响应/传输中间件、编解码、重试、拨号、进度 |
| 并发安全 | 原生：可共享 `Client`/`Transport`，设置固定，请求状态独立 | 原生：传输复用；扩展：调用方冻结设置、隔离请求 | 内建：多项客户端设置受锁保护，仍需保护钩子状态并隔离请求 | 原生：客户端/传输复用；扩展：冻结 Req 设置并隔离请求 |
| Go 1.26 兼容 | 原生：只选 1.26.0 起可用 API，运行用 .11 | 标签版声明 1.23.0，未在本地验证 | 标签版声明 1.23.0，未在本地验证 | 标签版声明 1.25.0，CI 包含 1.26.x；需审查最终依赖图 |
| 依赖开销 | 原生：无外部模块 | 封装层及 `x/net`、`x/time` | 封装层及 `x/net` | 封装层及压缩、自定义 TLS/协议栈、通用包 |
| API 稳定性 | 原生：Go 1 兼容承诺 | 稳定 v2；v3 需迁移 | 候选版不作生产稳定性基线 | v3 稳定路径，但近期次版本行为有变化 |

### 影响选型的源码细节

- **标准库（证据 1）。** `Client` 负责重定向及可选 cookie；`Transport` 负责网络、TLS、协商和池；`RoundTripper` 是单次传输的扩展点，不决定业务如何解释 503。`Request` 携带 context 和可选 `GetBody`；`NewRequestWithContext` 识别 `*bytes.Buffer`、`*bytes.Reader`、`*strings.Reader` 以自动提供回放。取消覆盖获取连接至读完响应；`Client.Timeout` 也包含跳转和读体，不适合当作 SSE 的统一固定期限。`httptrace` 提供 DNS、连接、TLS、连接复用等计时，不是分布式 span。读到 EOF 后再关有利于复用；提前关合法，但可能失去 HTTP/1.1 复用。非 2xx 不会让 `Do` 返回错误。保留这些原语，不重写 HTTP framing、TLS、池、重定向方法判定或压缩逻辑；Toolkit 补齐助手、安全策略和正文所有权。
- **Resty v2（证据 2）。** 链式请求、序列化和状态助手确实简化短 JSON 调用，但 reader 类型的 multipart 同样写入 `bytes.Buffer`。关闭自动解析会改变谁来关正文；`SetOutput` 不是原子文件发布契约。设重试次数不等于安全限制 POST；v2 的 `SetRetryAfter` 是回调，而非内置 HTTP-date 解析器。`SetRateLimiter` 只调用外部 `Allow()` 并在拒绝时返回错误。`Clone()` 浅拷贝核心状态，注册钩子有锁也不表示所有 setter、用户回调并发安全；若封装，应显式创建不同实例并冻结配置。
- **Resty v3（证据 3）。** 标签版支持 multipart 流和进度；rc.4 专门修复对端提前响应时的生产者退出。新增 SSE、熔断、`Client.Close`、不同的超时机制和编解码控制；重试门槛/回绕、结果/正文语义和中间件时序也与 v2 不同。迁移指南的移除列表提到旧版限流方法，但 **rc.4 标签源码**有 `SetRateLimiter` 和令牌桶/滑动窗口，以标签为准。setter 受锁保护不表示钩子可重入或返回的 map/slice 可随意并发修改。v3 是能力最贴近的候选，但现在采用会将 Toolkit 行为建立在未稳定的版本上。
- **Req（证据 4）。** 标签版默认安装内存 cookie jar，原生客户端总超时为两分钟，普通响应自动读入内存并恢复成内存 reader。即使关闭自动读，有解码目标仍可能读取正文。另有字符集自动解码和超出 `net/http` 的协议/TLS 行为（部分选开）。`SetMaxResponseSize` 需显式设置，不等同 Forge 的分模式预算。`Do` 路径会拒绝不可回放的重试正文，但启用重试后默认可接受泛化的错误且无方法门槛；`prepareRetry` 用 `time.Sleep`，不是可被 context 打断的计时器。`SetResolver`/`SetHosts` 替换相应拨号器，不为 HTTP/3 或远端代理执行 DNS 策略。并行下载先 HEAD 再分段合并临时文件；标签版分段路径在合并前未验证 `206`、`Content-Range` 和一致的资源版本校验器。不能把它等同于安全续传或原子交付。对便捷库这些权衡可以接受，但通用基础设施要统一这些语义，适配成本不低。

没有继续扩展全功能候选名单：仅解决 transport 或重试的包不能代替核心，另一个链式封装也不能消除已验证的策略与生命周期差异。窄范围适配器可单独评估。

## C. 架构策略比较

| 策略 | 初始工作量及可省部分 | 长期、运行时取舍 | 结论 |
|---|---|---|---|
| **A. 纯 `net/http` 引擎** | 需自行实现请求助手、回放策略、类型化错误、有界流、文件传输和 SSE；不实现 HTTP 线协议。 | 单一传输和策略栈，不可变配置与所有权可一并设计；无额外核心依赖。Toolkit 持续维护边界用例、传输助手及 parser。避免强制缓冲有性能潜力，但未经实测。 | **采用。** |
| **B. Resty 作内部引擎** | 节省 JSON/REST、中间件和部分重试；稳定 v2 仍需流式 multipart、SSE、安全跳转/重试和原子文件。v3 能省更多，但仍是 RC。 | 必须兼顾两套正文/结果和钩子契约，防止双重重试/日志，并保留原生处理和调用方所有权。封装也挡不住 v2→v3 的行为变化；依赖少但节省的实际工作少于功能列表所示。 | 不作核心；待 v3 稳定且有明确的局部收益再评估。 |
| **C. Req 作内部引擎** | 可省文件和 REST 助手，且协议可定制；仍需补齐 SSE、安全重试、信任和生命周期策略。 | 关闭多项默认自动行为，大依赖图和协议分支需要跟踪。HTTP/2 定制和并行下载适合专用客户端，不能为默认引擎抵消成本；无核心性能优势证据。 | 不作核心。 |
| **D. 标准库 + 局部高级引擎或窄适配器** | REST 子引擎能省少数助手，却让 REST、流式与原生有不同调用模式；窄适配器可节省专项工作、不改网络语义。 | 混合引擎增加池、期限、埋点和行为一致性的维护难度。只有接口边界清楚且不进入必选类型/依赖图时，窄适配便于组合和验证。 | 在 **A** 中采用窄扩展点，不引入第二个高层引擎。 |

## D. 最终技术建议

每个策略边界维持一个长期 Go transport，其上只保留一条 Toolkit 调用链，管理 URI、身份、状态、总期限、重试和正文限额。通过 `http.Client.Do` 发起交换，不用自写 HTTP 实现。自建 transport 明确启用 HTTP/2 协商；保留原生入口，但原生调用不自动受 Toolkit 策略保护。首版包含 `toolkit/httpclient` 核心、`forge/modules/httpclient` 组装、可选 `toolkit/httpclient/resilience` 准入与熔断。仅在需要包私有共享时增加 `internal/`，例如共享有界 reader 实现。

Go 1.26：可使用 `http.Protocols`，也可评估 `HTTP2Config.StrictMaxConcurrentRequests`；后者控制 HTTP/2 流饱和时是否另开连接，不替代请求并发限额。不采用 `Transport.NewClientConn`，已有池比自行管理连接更合适。沿用 `encoding/json`、标准 `crypto/tls` 默认值（含 Go 1.26 密钥协商变化）、`netip`、`errors.Is/As`。`errors.AsType` 可用，但不改变公共契约；`io.ReadAll` 更快也不意味着可无限读。不采用实验性 JSON/secret API，不依赖 Go 1.27+。部署行为需以 1.26.11 实测，不能仅看无版本的最新文档。

## E. 功能优先级：P0 与 P1 均纳入初版完整组件

| 优先级 | 能力 | 位置 |
|---|---|---|
| P0 | 标准/自定义方法、原生请求；基址、路径转义、多值查询/头和默认头；Context/期限；JSON、表单、文本、字节、reader；有界解码、空响应、原生与流式正文 | 核心 |
| P0 | 独立命名客户端；代理、TLS/根/mTLS、H1/H2、自定义传输/拨号/DNS；池复用、原生入口、闲连接清理和关闭 | 核心 + Forge |
| P0 | Bearer/Basic/头或查询 API Key；源约束的认证/签名、可选独立 CookieJar；幂等保留头、可回放的应用重试、抖动和 `Retry-After`；状态与传输类型错误、有限预览 | 核心 |
| P0 | 流式 multipart（单/多文件、字段、自定义名称和类型）、writer 和原子文件下载、取消和限额、结构化脱敏日志、扩展链、开发重载边界与 Forge 生命周期 | 核心 + Forge |
| P0 | URL、重定向、凭据、TLS、请求/响应/头/解压预算；专用公网目标策略，而非一律禁止私网 | 核心 |
| P1 | 传输进度、安全 `Content-Disposition` 名称、独立 SSE/心跳/可选重连、流空闲超时、安全选开正文诊断、可插拔身份刷新、解码与错误转换 | 核心 / 注入函数 |
| P1 | 可选每客户端/目标准入、令牌桶、并发门和熔断；trace/指标观察点及 OpenTelemetry、Prometheus、OAuth2 适配示例，不带必选依赖 | 可选中间件 / 适配 |
| P2 | 基于资源校验器的单 Range 续传，摘要校验，仅有真实需求才做并行下载或 HTTP/3 transport | 可选文件/传输扩展 |
| Deferred（不在当前范围） | CLI、SDK 生成、浏览器/TLS 指纹仿冒、透明 hedging、服务发现/负载均衡、跨进程韧性协调、通用插件、生产热重载 | 不做；有需求再单独立项 |

## F. 公共 API 冻结提案（未实现）

**采用常规 Go 请求 API。** Resty/Req 的链式请求适合快速试用，但易误复用可变 builder，也增加获取原生请求的步骤。用 `NewRequest` 返回 `*http.Request`，搭配正文构造器和少量 JSON 助手；方法字符串覆盖标准和自定义 verb。完整候选签名、默认值和可独立审阅的示例统一在 [API 设计 B–E](httpclient-api-design.md#b-候选导出-api)，不在两份文档维护两套接口。

| 接口 | 修订后契约 |
|---|---|
| `Do` / `Stream` | 同一状态语义：非 2xx 本身不是错误，原生 Response 的 body 由调用者关闭。只切换普通/流式预算。沿用 native 重定向策略拒绝时可返回 `(res, err)` 的例外，body 已关闭；已交付体的超限/超时/取消从 Read 返回。 |
| JSON/Bytes/Text/Decode、Download、SSE | 高层状态检查、有界错误预览、可检查错误链与内部关体；成功 HEAD、204、205 或空 2xx 不解码，304 不做缓存合并。V1 Download 先验 200 再交付，SSE 先验 200 和类型、204 正常停止重连。`OpenSSE` 成功仅交付可关闭的 SSEStream。详见 [状态矩阵](httpclient-api-design.md#b6-状态响应体和错误矩阵)。 |
| Transport 来源与原生 | 自建 `Config.Transport`、`WithTransport` 克隆模板、`WithRoundTripper` 借用，三选一，冲突报错。删除 `WithHTTPClient` 与 live accessor。`RoundTripper` 优先；`UnsafeHTTPClient` 返回独立外壳，不影响 managed 配置，不继承 Jar、不走 Toolkit 策略或在途跟踪；严格公网模式不给逃生入口。 |
| `WithCookieJar` | 默认无；显式借用并发安全的 Jar，专用 HTTPS 同源，禁止跨源、公开目标及自定义 Host；各服务各建会话 Jar，不隐式共享；Shutdown 不关 Jar。 |
| 幂等头 | 普通头入口大小写不敏感地拒绝两个保留名，不接受空切片标记。仅 `WithIdempotencyKey` / `WithLegacyIdempotencyKey` 显式出头；它们不等于启用应用重试，也不能禁止底层重放。 |

## G. 独立公共与服务 TOML

一个配置层中，`httpclient.toml` 只写公共默认策略，`services/<name>.toml` 只写一个逻辑下游，不按 API 路径拆文件。项目可用 `forge.WithConfigDir("conf")`，实际目录保持 Forge 原有环境布局：

```text
conf/
├── base/httpclient.toml
├── base/services/payment.toml
├── base/services/ai.toml
├── production/httpclient.toml
└── production/services/payment.toml
```

`development/`、`test/` 与 `production/` 同构，启动只选一层；不读取根目录同名文件作为额外回退。公共文件使用 `[httpclient]`、`[httpclient.defaults]`、`[httpclient.transport]`、`[httpclient.retry]` 等；例如 `payment.toml` 直接放 `base_url`、`timeout`、`credential_binding`，用 `[retry]` / `[redirect]` 覆盖，而不写 `[httpclient.services.*]`。后者仅作为内存快照/显式绑定的逻辑路径。完整公共与分服务 TOML、字段规则和环境例子见 [API 设计 D](httpclient-api-design.md#d-公共-http-与命名服务的多文件配置)。

- **发现与装配：** 每层非递归扫描候选 `services/*.toml`，按字节序、文件名作为服务名；拒绝大小写变体、非法名、同层重复、符号链接、越界、解析失败和未知字段；空/缺目录允许，发现后消失或被替换失败。base/环境同一合法名字是覆盖。复用现有 config Loader 安全文件读取与严格解码，需新增窄范围命名文件源，不能指望现 Loader 自动读取子目录。整批 validate 后构造，失败回滚，最后一次性发布，加载和 Init 不发网络探测。
- **继承：** Go 默认 → base 公共 → base 服务 → 环境公共 → 环境服务 → 显式 env 绑定 → 程序覆盖 → 调用选项。环境公共值可以有意覆盖 base 服务值。逐字段或 map key 合并，Header 不区分大小写；数组整体替换，空集合可清，`false` 与显式 `0` 不当成未设。`credential_binding`、BaseURL、TLS 身份与 CookieJar 不从公共层或其他服务继承；变更基址不自动获得既有凭据。
- **连接池与重载：** 初版不加 TOML Transport Profile；默认每 Client 一个拥有的池。只有代码明示且信任、代理、TLS、DNS/目标策略安全等价才借用同一 Transport，外部唯一 owner 统一关闭。开发 watcher 复用当前机制并纳入服务目录（含首次创建/删除）；任何 HTTP 配置变更返回 `ErrRestartRequired`、拒绝整次重载。生产不支持动态替换、禁止改 live Transport。

## H. Forge 集成与生命周期

1. 业务按需导入 `forge/modules/httpclient`，以 `forge.WithModules` 显式注册。模块名与配置段均为 `httpclient`。适配器提供 `WithClientOptions`（对指定客户端注入例如独立 Jar、回调）和 `WithCredentialBinding`（类型化身份和允许源，非秘密配置值），签名见 [API 设计 B.4](httpclient-api-design.md#b4-forge-适配和可选韧性接口)。
2. 不强依赖 Logger，`OptionalDependsOn()` 用于已启用的 `logger`。未注册且有实际 HTTP 配置时给缺 adapter 错误，注册但禁用仍校验文件，不接触凭据或建连接资源。单次 Forge Loader 事务发现并合并全部服务，`Init` 先准备所有计划（含身份源与本地 TLS 材料），再按稳定名称顺序创建；成功后一次性 `a.Provide("httpclient", registry)`，不部分发布。任一失败或取消先回滚自有资源；`Stop` 对部分初始化和重复调用安全。
3. `Start` 不连接网络、不开探测；健康检查属于业务依赖而不是 HTTP 引擎。必须探测时由业务定义允许的目标、超时及是否阻塞 readiness。模块提供 `RegistryFrom(a)`（内部 `forge.Get[*httpclient.Registry]`）与 `Get(a, name)`（内部先检索 registry，再查名字），返回 `ErrModuleDisabled` / `ErrModuleNotRegistered` 或明确的未知客户端错误，不返回 `(nil, nil)`。独立 Toolkit 使用 `NewRegistry(defaultClient, named)` 即可；构造时复制并冻结映射，拒绝重名和同一实例作为多个拥有条目，不支持运行时修改。
4. 在业务模块 `Init` 或 Gin 的路由组装处检索后构造业务服务。例如 `payment, err := httpmodule.Get(app, "payment")`，成功后 `NewPaymentService(payment)`；独立组合根同样可用 `registry.Get("payment")`。服务保存注入的客户端或自己的窄接口，不在每次请求检索，也不负责关闭 App 拥有的资源。业务模块把 `httpclient` 声明为硬依赖。内置 Gin 目前只把 `logger`、`database`、`redis` 列为可选依赖；第二阶段应将 `httpclient` 加入 [`OptionalDependsOn`](../../forge/modules/gin/module.go)，保证 Gin 路由组装时该资源已发布、关闭时入站先排空。不存在可直接调用的 Gin 依赖选项，不依赖碰巧的注册顺序。
5. `Stop(ctx)` 关闭整个 registry 的新调用入口，然后用同一 Forge 关闭期限排空。先向所有客户端停止接单，再等待，避免一个长流使其他客户端漏清理。对拥有的 Transport 关闭空闲连接；期限到达后发取消信号给尚未结束的调用与 SSE，随后触发空闲连接清理，返回超时而非等待不合作的扩展。资源由 Forge 逆序撤销；默认不会关闭借用的连接池或观察器/exporter。

## I. 扩展和执行细节

### 一条调用链、两个可观测层次

1. **逻辑调用开始。** 复制请求头、URL 和元数据，组合 `req.Context()`、模式总超时和客户端关闭信号。校验目标，冻结重试和限额；一次性的 `BeforeRequest` 用于关联头或验证，不能绕开目标策略。执行单次开始日志、记录观测起点。
2. **每个 Toolkit 尝试。** 按注册顺序进入 attempt middleware、反序退出；先准入再打开源，按客户端 → 请求运行 `BeforeAttempt`。核心注入显式幂等键，再认证、校验目标/头、签名，最后复核契约（包括保留头），才调用 native client。包装器最多调用 `next` 一次，不抢读正文；短路不是可重试网络错误。签名可读最终头和预计算摘要，不改目标、不消费一次性体。
3. **响应头、重试与消费。** 先记录头部/状态，经 `AfterHeaders` 配置校验和重试决策；回调拿副本而不是正文。若重试，限量排空很小的一段或直接关闭旧正文，发出 `RetryScheduled`，按 context 等待，再发 `RetryStarted` 并打开新源。最后一次由高层助手按状态选择错误快照或解码；`BeforeDecode` 只看 metadata，失败仍关闭正文。`ErrorMapper` 最后只调用一次；记录最终逻辑结果。原始流的汇总观测延续到 EOF、Close 或读错误，不把“收到头”误记为“下载成功”。默认没有请求级 around middleware；只开放常见的请求级头变更、retry、decoder 和传输进度，避免每次构建整条链。
4. **区分次数。** 逻辑调用、Toolkit 尝试、重定向 hop、Transport 内部 wire 重放不同。默认准入、重试和 breaker 统计 Toolkit 层尝试（同一次尝试可有安全的重定向），不是精确线缆计数；`httptrace`/native transport wrapper 可提供下层细节。禁止依赖一条统计获得服务器端 exactly-once。

构造阶段注册类型化 middleware、hook、认证器、签名器、observer 与脱敏筛选器；调用阶段只开放有限覆盖与 decoder/进度。具体声明和配套示例见 [API 设计](httpclient-api-design.md)，不要求继承基类。所有扩展必须并发安全、可取消、不持有或在返回后修改请求/结果；禁止回调重入关闭流程。不承诺同一个 reader、writer 或 request 的并发复用。

### 重试与签名契约

- **底层证据与限度（Go 1.26.11）：** H1 已复用连接中，`nothingWrittenError` 在方法/头判断前按无体或 `GetBody` 允许重新尝试；其他指定首字节读错误/空闲关闭才经过 `isReplayable`，要求无体或 `GetBody`，再检查 GET/HEAD/OPTIONS/TRACE 或两个规范幂等键是否存在，键值可为空甚至不发上 wire。H2 另有按连接/流错误恢复的路径，不按 H1 方法或头判断。详见 [源码和 body 判定表](httpclient-api-design.md#b5-幂等头区分-go-12611-的行为与-toolkit-契约)。
- **Toolkit 契约：** 默认一次 Toolkit 尝试，不代表一次底层传输。启用后默认允许 `GET/HEAD/OPTIONS/PUT/DELETE`；对非幂等操作还需要 `AllowKeyedNonIdempotent`、稳定键的显式单次选项、服务端去重契约、可回放请求和符合条件的失败。两个幂等头在所有普通 API/钩子中保留并大小写无关地拒绝；只用 `WithIdempotencyKey` 或 `WithLegacyIdempotencyKey`，即使关闭应用重试仍发该头，知悉它可能授权标准库重放。认证、签名时间、nonce 按 Toolkit 尝试刷新，不设通用 HMAC canonicalization，不承诺每次底层重传都刷新。
- 仅重试选定临时网络失败（如连接重置、临时 DNS/拨号或在调用预算仍有余量的阶段超时）及配置状态。永久解析、证书/身份失败、取消、策略拒绝、编码/解码、业务映射错误、调用方 I/O/进度错误或已经开始交付成功正文时不重试。自定义条件在安全门内改变资格，不能绕过回放、期限、幂等和错误阶段。`Retry-After` 支持秒数和 HTTP-date，取有效服务端等待与本地回退等待的较大值；超过配置允许等待或剩余预算时不提前打重试，返回最终原因。指数回退乘法饱和，支持初始间隔、上限、倍率、带抖动策略及自定义 delay；无 sleep 轮询，用可取消 timer，测试注入时钟与随机来源。
- 重试需要无体、可信 `GetBody` 或可重开工厂。工厂由 Toolkit 私有状态使用；**所有有体 native 尝试副本清除 `GetBody`**，避免有体请求被底层按该工厂重放，且不跟随有体重定向。不共享可变 seek 游标，旧源关闭后用新源；无体和特定协议恢复仍可能发生，没有“仅一次 wire”或 exactly-once 承诺。需不同线级策略用单独可信实现并验证服务端契约。

### 流式上传、下载和 SSE

- **上传：** 使用 `mime/multipart.Writer`，重复字段、多个文件、自定义文件名和 MIME 均明确支持；限制 part 数、字段元数据大小和总正文，拒绝 CR/LF/NUL、非法字段或 MIME。拟用 `io.Pipe` + 每次尝试最多一个生产 goroutine，取消、对端提前响应、读写错误、没有进入 transport 等路径都关闭 pipe 与文件源。一方已获 `io.ReadCloser` 所有权就负责关闭一次。工厂延迟打开；能证明长度时提供 `ContentLength`，不能时按流模式发送，不为算长读完内容。需要固定长度的服务可提供已知尺寸及可回放源。Context 不能强制中断任意阻塞的自定义 `Read`；需取消的源必须让 `Close` 或自身 context 打断 I/O。进度同步、节流、不持锁，在边界可收到终态；区分本地读/写字节与服务端已确认，重试展示尝试号，不叠加成虚假的已完成字节。
- **下载：** 先验证状态再触碰目标，流到 writer 或同目录权限受限临时文件；全量成功后关闭、按发布策略提交，错误、取消、超限和短写删除临时文件。替换模式用同文件系统原子 rename；不可覆盖模式须用平台支持的原子 no-replace 发布（不可用则报告不支持，不得“先检查再 rename”）；可选同步文件/目录，其可见性不等于断电持久性，需定义平台差异。解析 `Content-Disposition` 的 `filename*`/`filename` 只返回安全建议名：拒绝绝对/相对路径、分隔符、控制字符、特殊设备名与超长名，不自动拼入不可信目录。写入调用者控制的目标目录；若开放目录解析须使用受限文件访问且测试符号链接竞争。P2 的 resume 只允许 identity、可信强 ETag `If-Range`、正确 `206/Content-Range` 和完整字节校验；遇 `200` 重启写新临时文件、遇 `416` 必须重新验证，绝不把不匹配的内容静默追加。默认不重试已输出正文。
- **SSE：** 独立于普通 JSON，默认 GET、`Accept: text/event-stream` 并验证 `200` 和媒体类型。按 [WHATWG][sse-spec] 处理 UTF‑8/BOM、CR/LF/CRLF、注释心跳、空行分发、多行 `data`、`event`、`id` 和 `retry`；不把截断的末事件当完整。处理字节到达的空闲超时，限制单行、累计单事件、单连接总字节；自定义 parser 工厂每次连接新建，仍经受限 reader，不允许绕过字节/超时限制。默认不重连；`ReceiveSSE` 共享同一逻辑流的总期限，按次数和延时上限重连，发送 `Last-Event-ID` 并限制服务端 `retry` 指示。204 表示停止重连；认证失败、协议错误、回调主动终止和调用取消不重连。断开后服务是否重放、重放次序或去重取决于服务端。准入和认证每次新连接重走，普通 JSON 重试不会自动重跑已消费事件。

### 韧性与可观测性边界

| 能力 | 落点和行为 |
|---|---|
| 限速与节流 | 可选 `resilience` 中间件，默认无门。进程内 token bucket 含 burst，可选快速拒绝或有限等待（尊重 ctx；等待队列有上限），支持按客户端、目标 hostname 或规范 origin 计数及自定义门；动态目标键要限量/过期，不能每个 host 留一个常驻 goroutine。等待发生在认证/打开正文前，避免令牌过期和资源堆积。不把限流拒绝再次重试。 |
| 并发限制 | 独立于连接池和速率；尝试获取许可，有头部错误时释放，成功则持有到正文 EOF/Close/确定终止，包括下载和 SSE。不要仅在 `RoundTrip` 返回头部时释放；退避不占许可。可给流独立客户端和池，避免 SSE 吃光普通请求额度。 |
| 熔断器 | 单独可选 `resilience` 中间件，不内嵌到 `Client` 核心。闭态根据有界窗口内连续阈值或失败比例判定，开态快速失败，恢复期后以有限探针进入半开态；成功关闭、探测失败重新开。按客户端/上游组隔离；支持分类和状态变化钩子（锁外调用），按尝试计入接通和头部结果，不把本地取消、鉴权或解码业务错误当上游故障。默认不把 SSE 使用者主动关流算作 breaker 失败。懒惰时间转换，不设后台 tick；分布式配额/熔断不在范围内。 |
| 日志 | 核心产生结构化元数据：客户端名、方法、安全 URL 表示、状态、耗时、尝试数、错误类型、`logcontext` 关联 ID；区分 headers 与 body 完成。默认不启用正文或 Curl dump。永不原样记录 `Authorization`、`Proxy-Authorization`、`Cookie`、`Set-Cookie`、注册头/查询密钥、签名、用户信息、原始 `Referer`/`Location` 或 unwrapped 错误；默认不记录查询值或可能包含 ID 的任意路径，路径用显式模板/route label，字段长度有界。自定义 redactor 只能删除、替换或进一步过滤已经安全的副本，不能恢复核心屏蔽内容。 |
| 正文日志 | 仅在明确启用、已缓冲且内容长度不超过日志限额、媒体类型允许且完整解析并脱敏时生成独立副本；建议首版只允许可信 JSON（字段允许清单加敏感路径），不完整、非 JSON、multipart、二进制、错误大体和流式正文直接跳过。不得为日志主动补读 body、截取原始 JSON 片段或改变失败行为。 |
| 追踪、指标 | 核心 `Observer` 暴露逻辑调用与尝试耗时、次数、状态族、错误类别、重试、在途和流完成；`httptrace` 可选收集 DNS/TCP/TLS、连接复用和首字节时延，保留已有 trace 回调。标签用客户端名、低基数 route、方法、状态族、错误类型，禁止原始 URL/query/ID。用逻辑请求 span + 可选 transport span；头注入要在签名之前协调或明确排除追踪头，不重复应用 OTel instrumentation。 |
| 独立适配器 | OAuth2（如 `golang.org/x/oauth2` 的 `TokenSource`，由应用决定缓存、过期和刷新并发控制，不盲重试 401）、OTel `otelhttp`、Prometheus collector，可先交付适配示例与契约并由应用持有实例；需要仓内外部依赖实现时单独批准发布边界和 Go 最低版本。仅拆 Go package 不会阻止外部依赖进入根 `go.mod`，不能声称零模块影响。应用自行配置 exporter 生命周期、传播范围和敏感头策略；给公开目标 webhook 默认不传播内部 trace baggage。 |

## J. 安全分析

| 风险 | 推荐默认与边界 |
|---|---|
| 不可信 URL / SSRF | 常规 `trusted` 模式用于已知业务目标，允许私网，不表示可直接接收用户输入。处理不可信 URL 必须使用专门的 `public_only` 客户端，优先使用业务域名/端口允许名单；仅接受规范 HTTP(S)（此模式默认仅 HTTPS），拒绝 userinfo、opaque URL、fragment、控制字符、模糊 host/port、非法 IP/IPv6 zone 和非明确支持的 IDN 表示，统一主机大小写、尾点和默认端口；国际域名可由调用方提供规范 ASCII/punycode，不自行写 IDNA 算法。规范化后校验目的地及每一跳。 |
| DNS 重绑定 / 私网访问 | `public_only` 必须使用 Toolkit 管理的、直连且禁用绕过的专用 Transport。每次真正拨号前使用受控 resolver 解析并校验全部返回地址，IPv4-mapped IPv6 先规整；拒绝混合允许/禁止结果、环回、私有、链路本地、非全局、CGNAT、特殊用途/配置 CIDR（`IsGlobalUnicast` 单独不够），选已校验的 IP 字面量拨号，保持原主机用于 HTTP Host/SNI/证书验证，不再以域名二次解析。共享连接只在同一信任策略池内复用。严格模式不接受透传环境代理、远端解析代理、非受控 dial/RT、原生逃生路径、身份凭据或互相冲突的 TLS/SNI 覆盖；如企业允许指定代理，代理必须独立执行同等 egress 验证，而非当作同一保证。配合 DNS/网络出口 ACL 和云元数据保护；URL 检查或地址表不能覆盖所有网络拓扑与转发。 |
| 重定向、Cookie 与跨源泄密 | 默认仅跟随无体 GET/HEAD 的同源跳转，不降级；签名、query 密钥、mTLS、自定义 Host 不自动跟随。跨源要求双允许策略、无凭据/正文/Jar，只转发安全头允许清单，不带 Referer、任意自定义头、内部追踪或原查询。CookieJar 专用 HTTPS 同源，禁 Host override、额外手工 Cookie 和跨源，按 scheme/host/port 不只 host 校验。首次发送、身份注入/签名后及每次允许跳转验证。正常不跟随保留 3xx；策略拒绝可返回上一份已关闭体的响应加结构化错误。 |
| TLS / 代理 | TLS 验证保持开启，最低 TLS 1.2，允许在专用客户端上使用受信根、独立 mTLS 和明确 `ServerName`。拒绝在 managed TLS 配置里使用 `InsecureSkipVerify`；必要的自定义校验属于应用负责的 native 扩展，不继承 managed 安全承诺。普通敏感身份不发送到明文 HTTP；代理认证只用于明确代理。对 Go transport 不能保证代理 TLS 与目标 TLS 身份分离的组合（例如使用同一 TLS 配置的 HTTPS 代理配合目标 mTLS 或 `ServerName`），默认拒绝，除非专用 transport 另行验证。SOCKS5/5h 是配置能力，不是 SSRF 防线。 |
| 体/头、压缩与恶意响应 | 在自建 transport 设置头部限制和阶段超时；发送与接收按模式流式计数，已知过大时可提前拒绝（HEAD/无体例外），未知长度也要检测实际越界。自动 gzip 时限制解压后字节、总时长和流空闲；如需 wire 和解压双配额，采用 identity 或专用解码 adapter 在两个边界分别计数；不能仅检查 `Content-Length`。SSE 限行/事件/重连，multipart 限字段和名字；标准库负责协议 framing，助手额外报告短读、格式错、媒体类型不符，不自动交付部分成功。即使有限额，也不能承诺控制任意 `MarshalJSON`/第三方解码器的瞬时堆分配。 |
| 文件路径、日志及凭据泄漏 | 只使用调用方授权的目标目录与文件名策略，权限最小化；配置只保存符号绑定或证书文件路径。不能把任意用户指定的输出路径当作授权，不能把服务器 `filename` 当作可信路径。诊断错误的原始体/头只供明确读取，不自动序列化/记录；测试自定义认证头、查询键、嵌套 JSON、控制字符和底层错误中包含的秘密。 |

## K. 并发与资源管理

- `Client`、`Registry` 和拥有的 `Transport` 在 `New` 后可被多 goroutine 共用；禁止复制已经使用的 client 或更改 live transport/TLS/回调集合。复制输入 map、slice、header、协议设置等；`tls.Config.Clone` 不能替代深拷贝所有引用，回调、外部密钥/池及其他不能可靠复制的对象须明确不可变或由调用方提供并发保证。不同策略默认不同池；只在显式借用并满足安全隔离条件时共享。不要每次请求克隆/建 Transport。
- `NewRequest` 只组装；执行接收的是一次性逻辑请求，不支持并发复用同一个 `*http.Request` 或 body；`Clone` 本身不复制流。在必要点创建每次尝试的请求和正文源。普通操作的派生 context 覆盖构造后的调用阶段、排队、认证、重试及读体；流式操作只替换总超时策略，仍有拨号/TLS/头部与读空闲限制。流空闲应度量阻塞读等待，不把业务处理事件的本地时间当作网络空闲，计时器退出时停止。任意阻塞的自定义本地回调/reader/writer 无法被 Go 强制终止，不能为此生成永久等待的补偿 goroutine。
- 明确 body 所有权：请求交给 Toolkit 后，在所有早退和重试路径关闭已接手的源；`RoundTripper` 必须履行 Go 的 body close 合同，异步 close 与 multipart producer 的收尾用一次性状态协调。高层 helper 关闭内部体，原始响应交给调用方；EOF 可释放准入许可，调用方仍须 `Close`。关闭、取消、限额错误和 EOF 终态必须只释放一次。小体可有限排空以复用连接；大体/超限/不可信体及时关闭，不无限 drain。流中途失败，绝不为提高成功率自动拼接到旧输出。
- 平稳停止时拒绝新 managed 调用、跟踪在途逻辑操作和未完成的流、在期限内等待；末尾关空闲连接。没有调用级 goroutine 仅用于等待网络；用可取消 context、完成信号和必要的 timer/短生命周期 callback。达到期限则取消在途工作，并保证所有自建客户端都触发清理。`CloseIdleConnections` 可独立做拥有资源的池清理，不等同关闭客户端，不取消在途调用，不关闭借用连接；`Shutdown` 才停止接收并排空。调用 native escape 或不合作的扩展不受此保证。SSE 不启动常驻重连线程，记录应用取消或 Close 契约；multipart 的唯一 producer 在中止时可退出，后续测试验证无泄漏。

## L. 测试策略（只设计，未编写或运行）

| 测试层 | 用例与验收条件 |
|---|---|
| 纯单测 + fake `RoundTripper` | 表驱动验证所有 verb、相对/绝对路径、转义、query/header 合并、正文类型、HTTPS/端口、限制与配置边界；原始请求/响应和 helper 有不同状态约定；`errors.Is/As` 找回 DNS/connect/TLS/timeout/cancel/编解码/截断/认证/状态/retry 原因和正确 attempt 信息；失败后检查 close 次数和 mapper 是否保留原链。 |
| HTTP/1.1、HTTP/2、TLS、代理 | `httptest.Server` / `NewUnstartedServer` + TLS/HTTP2；本地受控 HTTP/HTTPS CONNECT 或 SOCKS stub，验证池复用和闲连接清理、响应头/握手 deadline、CA 拒绝、mTLS 成对、SNI、固定/环境代理及目标验证边界。凭据只发送到预期 origin，不穿越重定向、代理或明文。 |
| 重试、时钟与扩展 | fake RoundTripper 只计 Toolkit 尝试；另用真实本地 H1 复用连接/零字节和首字节错误、真实 TLS H2 可控流，分别记录尝试、连接/stream 与上游计数。覆盖两个保留头（大小写、空 slice）、有/无体和 `GetBody`、不重新读取已耗体、`Retry-After`、退避取消、token/签名/工厂次数及钩子顺序，详见 [API 设计 G](httpclient-api-design.md#g-编码前的冻结与后续验收清单)。 |
| 体、文件与流 | 大体流式上传且堆不随文件呈线性增长，多文件/重复字段、内容类型/边界、提前响应、短读/写、Context 取消与进度终态；下载字节一致、临时文件/描述符清理、原子可见性、拒绝覆盖与危险名字。在 `limit-1/limit/limit+1`、gzip、chunked、无 `Content-Length`、HEAD/204/205/304、空 JSON、错误体超限等场景逐一检查无静默截断。在真实 socket 上验证挂起的流读能被 idle timeout/Close 解除。 |
| SSE | WHATWG 向量：UTF‑8/BOM、LF/CRLF/仅 CR、注释、空行、多行、重置 ID、未完成帧、坏媒体类型和限额；fake clock 验证心跳/空闲/重连次数、`Last-Event-ID` 和 204 停止；回调失败及关闭不再连接。 |
| 安全与模糊测试 | 本地 fake resolver/dialer 和隔离地址测试私网及混合解析拒绝、验证后目标不再重解析、跳转再次检查、保留 SNI、不能启用 SSRF 旁路。对 URL/path、`Retry-After`、SSE parser、multipart 字段、文件名、bounded reader 和 redaction 写 fuzz；不发生 panic、越界、无界分配或泄密。无真实外部靶点。 |
| Forge 配置/生命周期 | 分目录发现、稳定排序、大小写/非法名、空/缺目录、symlink/文件置换、严格文件字段和来源、base 服务 → 环境公共 → 环境服务覆盖、env/program、身份隔离；未注册/禁用、批量构造/发布失败全回滚、无网络探测；开发首文件、新目录、删除、遮蔽字段变更需重启并保留整个旧事务，生产不监听；两个 App 不共享状态。 |
| 原生入口和 CookieJar | 两个 raw 接口 3xx/4xx/5xx 同语义，重定向错误的响应已关闭；只验状态后下载/SSE；不同 Jar 不串、跨端口/Host 等防漏、Shutdown 不关闭借用 Jar/Transport；修改逃生 `*http.Client` 不影响 managed，严格公网禁逃生。 |
| 竞态和泄漏 | `go test -race`（常规与 `dev`）、并发 named client、复用池、取消 multipart、前置失败、半开 breaker 并发探针、缓读/未读响应与关停期限。复用现有 `go.uber.org/goleak`，测试前关本地 server 和空闲连接；验证文件描述符和 temp 文件没有净增长。可选 Go 1.26 goroutine leak profile 辅助诊断，不作为编译要求。 |
| 性能与基线 | 未来比较裸 stdlib、Toolkit 的普通小 JSON、并发短请求、长 SSE 与大体 upload/download，测 alloc/op、bytes/op、吞吐、尾延迟、首次连接与复用分开。必须证明复用和大体按固定缓冲流动；P0 不声称未测速度优势。基于 1.26.11 固定 CI，额外独立验证 1.26.0 构建/核心用例，覆盖 Linux/macOS，文件发布协议增加 Windows 验证。 |

## M. 实施路线图（需用户明确批准 Phase 2）

| 阶段 | 范围、依赖与交付物 | 验收标准 | 主要风险 |
|---|---|---|---|
| 2A：核心与安全底座 | **仅在明确批准编码后开始**；配置源互斥、native 逃生/所有权、URI/目标/TLS、bounded reader、原生状态/类型错误、生命周期；明确 Forge 多文件投影与校验测试契约 | 两个 Go 基线、真实 H1/H2、TLS/代理/SSRF 与头/体期限通过，默认零必选依赖 | 通用 Loader 当前无命名文件源，不能误用 `ReadDir` 或并行第二套 Loader；native 语义需要据实际调用路径验证 |
| 2B：请求策略与日志 | 依赖 2A；认证/签名、CookieJar、保留头/清 `GetBody`、重试/钩子/mapper、编解码、跳转与诊断 | 分开验证 native replay、应用尝试及上游计数；契约内 POST/流不误重发，Cookie 隔离，取消/日志/错误链通过 | 重放条件随 H1/H2 路径不同，签名和 Jar 时序不应混淆 |
| 2C：文件与长流 | 依赖 2A/2B；流式 multipart、原子下载、进度、SSE/心跳/重连和体资源回收 | 慢读、截断、提前响应、大文件、取消、临时文件和无泄漏断言；WHATWG 兼容用例；归档文件仅成功时发布 | 不合作的 reader、跨平台发布原子性、跨连接 SSE 重复事件 |
| 2D：Forge 与可选能力 | 依赖稳定 core/传输契约；接入受限命名文件源、分层发现/合并/验证/来源、Module/Registry 回滚发布、静态 watcher、可选韧性与观测示例 | 所有源成功才发布；非法文件/继承/关闭/重载矩阵、零探测、race/bench 验收，P0 与 P1 才构成初版完整组件 | Loader/watcher 顺序、稀疏目录、新旧快照、在途长流及共享池关闭 |
| 后续 P2 | 仅在真实需求验证后评审 Range/resume、完整性与并行、HTTP/3 选配；依赖 2C 及严格验证契约 | 不拼接错误版本，不接受截断头/重定向导致的错误数据；可选包不改变默认方针 | Range/缓存的行为差异、协议与依赖升级安全成本 |

## N. 结论与待确认

1. **底层用什么？** 标准库 `net/http` + `*http.Transport`；只有一套默认引擎。
2. **为什么？** 稳定 Resty v2 仍需补齐多项关键能力，v3 最接近但尚未稳定；Req 功能丰富却需要更大依赖和更多语义适配。三者都不能替 Toolkit 承诺业务幂等、安全跳转、流生命周期和 Forge 所有权。直接使用标准原语有更清晰的行为和维护边界，代价是由 Toolkit 写好并持续验证这些能力，而不是假定性能更好。
3. **内建什么？** P0/P1 的普通请求、命名客户端、配置、认证/签名接口、安全重试、结构化错误、日志、响应限额、上传、下载、流和 SSE。原生请求、响应和传输对象仍可用。
4. **什么放可选中间件？** 限速/并发门、节流和熔断，以及业务 `AttemptMiddleware`、验证和自定义指标逻辑；默认不改变请求准入。
5. **什么做独立适配？** OAuth2、OTel、Prometheus，以及未来确需的 HTTP/3；不进入核心必选依赖。首版用应用侧可接入的适配示例与接口证明边界。代理、TLS 和 HTTP/2 不需要额外 adapter。
6. **怎么注册自定义函数？** 构造时通过类型化 `Option` 注册，调用时薄 `RequestOption`/`CallOption` 覆盖；函数适配类型、`RoundTripper`、decoder、retry/observer、进度和安全 redactor 都有明确调用阶段，不改 Toolkit 源码，不启动全局插件系统。
7. **是否足够完整？** 设计覆盖初版业务常见 HTTP 需求，尤其大体、重试、凭据、流、SSE 都不是推迟项。是否可以投产要等实现和 §L 验收，不把设计当成已交付行为。
8. **还剩哪些限制？** 底层可能重放，无法承诺服务器只执行一次；取消不能抢占任意不合作的业务 I/O；无法仅凭 URL 防止 SSRF；SSE 恢复由服务端契约决定。初版不支持生产热重载、透明并行、自动断点续传和默认 HTTP/3。

**待确认但不妨碍选型：**（1）支付/订单真实上游如何定义幂等键、签名正文和可重试状态；（2）部署环境的公共 webhook 出口、允许域/端口，以及企业代理是否承担独立的目的地址验证；（3）接受的长流预算与关闭期限、目标平台的文件无覆盖发布要求；（4）团队先采用哪种 OTel/Prometheus/OAuth2 适配交付形式，是否有首批真实的 resume 或 HTTP/3 需求。文中默认值作为后续验收起点，不应未经业务测量视为全场景最优。

### 主要证据索引

1. Go：[net/http 1.26.11 API](https://pkg.go.dev/net/http@go1.26.11)、[httptrace](https://pkg.go.dev/net/http/httptrace)、[`go1.26.11` Client](https://github.com/golang/go/blob/go1.26.11/src/net/http/client.go)、[Transport](https://github.com/golang/go/blob/go1.26.11/src/net/http/transport.go)、[Request](https://github.com/golang/go/blob/go1.26.11/src/net/http/request.go)、[H2 重放](https://github.com/golang/go/blob/go1.26.11/src/net/http/h2_bundle.go#L8058-L8106)、[兼容性承诺](https://go.dev/doc/go1compat)。
2. Resty v2：[稳定 release][r2]、[v2 API](https://pkg.go.dev/github.com/go-resty/resty/v2@v2.17.2)、[client.go](https://github.com/go-resty/resty/blob/v2.17.2/client.go)、[multipart/response middleware](https://github.com/go-resty/resty/blob/v2.17.2/middleware.go)、[retry.go](https://github.com/go-resty/resty/blob/v2.17.2/retry.go)。
3. Resty v3：[RC release][r3]、[迁移指南][rmig]、[RC client.go](https://github.com/go-resty/resty/blob/v3.0.0-rc.4/client.go)、[retry](https://github.com/go-resty/resty/blob/v3.0.0-rc.4/retry.go)、[rate limiter](https://github.com/go-resty/resty/blob/v3.0.0-rc.4/rate_limiter.go)、[breaker](https://github.com/go-resty/resty/blob/v3.0.0-rc.4/circuit_breaker.go)、[SSE](https://github.com/go-resty/resty/blob/v3.0.0-rc.4/sse.go)。
4. Req：[release][q3]、[官网](https://req.cool/)、[tagged API](https://pkg.go.dev/github.com/imroc/req/v3@v3.61.0)、[client.go](https://github.com/imroc/req/blob/v3.61.0/client.go)、[request.go](https://github.com/imroc/req/blob/v3.61.0/request.go)、[transport.go](https://github.com/imroc/req/blob/v3.61.0/transport.go)、[middleware.go](https://github.com/imroc/req/blob/v3.61.0/middleware.go)、[parallel_download.go](https://github.com/imroc/req/blob/v3.61.0/parallel_download.go)。
5. 协议与策略：[RFC 9110 HTTP 语义、幂等、Range、Retry-After](https://www.rfc-editor.org/rfc/rfc9110)、[RFC 6266 Content-Disposition](https://www.rfc-editor.org/rfc/rfc6266)、[WHATWG SSE][sse-spec]、[OWASP SSRF 防御](https://cheatsheetseries.owasp.org/cheatsheets/Server_Side_Request_Forgery_Prevention_Cheat_Sheet.html)、[Go 最低版本选择规则](https://go.dev/ref/mod#minimal-version-selection)。

[go126]: https://go.dev/doc/go1.26
[gorel]: https://go.dev/doc/devel/release#go1.26.11
[r2]: https://github.com/go-resty/resty/releases/tag/v2.17.2
[r2mod]: https://github.com/go-resty/resty/blob/v2.17.2/go.mod
[r3]: https://github.com/go-resty/resty/releases/tag/v3.0.0-rc.4
[r3mod]: https://github.com/go-resty/resty/blob/v3.0.0-rc.4/go.mod
[rdev]: https://github.com/go-resty/resty/commit/884689b629453cb9d5d279663c70303ed98aa8cc
[rmig]: https://resty.dev/docs/upgrading-to-v3/
[q3]: https://github.com/imroc/req/releases/tag/v3.61.0
[q360]: https://github.com/imroc/req/releases/tag/v3.60.0
[qdev]: https://github.com/imroc/req/commit/2affd4787737e8315ff3ffd61a3388eda32d0755
[qmod]: https://github.com/imroc/req/blob/v3.61.0/go.mod
[qci]: https://github.com/imroc/req/blob/v3.61.0/.github/workflows/ci.yml
[sse-spec]: https://html.spec.whatwg.org/multipage/server-sent-events.html
