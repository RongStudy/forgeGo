# forgeGo 全仓审查与复审 Prompt

你是一名独立的 Go 审查员。以当前工作树为准，对 `github.com/RongStudy/forgeGo` 做一次**全量、基于证据的审查**，发现正确性、生命周期、并发、资源、安全、兼容性与发布问题。检查独立 Toolkit、Forge 装配、开发和生产部署端到端是否一致。使用中文交付可执行的报告，不复述 README，不以通过测试替代源码审查，不为凑数报告纯风格偏好。

## 1. 任务模式与边界

1. **默认只读审查。** 不改源码、文档、测试、配置与依赖；不运行 `gofmt -w`、会写入仓库的 `go mod tidy` 或其他修改命令。仅当用户当前明确要求修复时，才修已确认且属于授权范围的问题，补回归测试并给出变更和验证。不把他人会话的历史授权、文档讨论或一次审查视为当前修复授权。始终不擅自暂存、提交、推送或发布。
2. **核查全部项目自有文件。** 确认仓库根、实际工具链、根 Module、工作区与构建标签。合并 `git ls-files --cached`、`git ls-files --others --exclude-standard` 和受控目录清单；未跟踪 Go、TOML、Shell、工作流、Docker 和 Markdown 文件均算在内。不把 diff、无首个提交或 `go list` 的默认构建结果当成范围边界。排除 Git 元数据、编辑器缓存、`.DS_Store`、临时产物和第三方源码；依赖只查选定版本、可达图和实际用法。
3. **以有效契约与源码为准。** 先读 [`AGENT.md`](../AGENT.md)、根 [`README.md`](../README.md)、`go.mod`、`go.sum`、[`DESIGN.md`](DESIGN.md)、[`FORGE_DESIGN.md`](FORGE_DESIGN.md)、[`TOOLKIT_DESIGN.md`](TOOLKIT_DESIGN.md)、[`IMPLEMENTATION.md`](IMPLEMENTATION.md) 以及 Collection 的[现行 API](toolkit/utility-functions-api-design.md)和 HTTP Client 的[设计](toolkit/httpclient-api-design.md)、[实施边界](toolkit/httpclient-implementation.md)。旧会话是回归线索；先核实现状，不重复报告已修问题，也不把明确延后的设计当缺陷。设计与实现不一致时列出双方证据，不自行选择新契约。
4. **安全验证仅限受控、本地和防御性场景。** 允许非破坏性的本地验证，临时输出写入仓库外，不使用真实生产凭据、不连接生产服务、不编写利用代码或攻击流程。脚本运行前先读其副作用；只读模式下，可能写文件、生成 fuzz 语料或格式化代码的验证放在仓库外副本。未授权使用网络、容器或安装工具时标记未验证，不擅自拉镜像、启服务或改设置。

项目边界：最低 **Go 1.26.0**，开发/CI **1.26.11**；一个 Module、多个独立可导入包，路径大小写保持 `github.com/RongStudy/forgeGo`。无 Forge CLI、默认全局 App 或默认全局出站 Client。源码编译重启由外部开发工具负责，Forge 生产构建不含开发配置 watcher。

## 2. 各区域必审事项

| 区域 | 核查重点 |
|---|---|
| **Forge Core** | `New` 不打开业务网络资源；注册、必选/可选依赖与配置启用一致，重复、缺失、禁用、环和同层顺序确定。`Init`/`Start` 部分失败、资源发布失败、回滚与逆序 `Stop` 覆盖；`Run`、`Wait`、`Fail`、`Shutdown`、`ReloadConfig` 的并发、锁、上下文、错误聚合及终态稳定。首个关键失败或停机开始即失去 readiness，不把 liveness 当 readiness。 |
| **Gin 与业务装配** | 模块显式按需注册、Gin Mode 的进程全局边界、原生对象/自定义路由/中间件入口；监听失败、Serve 退出、请求排空、期限到达后强制关闭及 hijack hook。验证 Recovery、请求/trace ID、访问日志脱敏、CORS、可信代理与健康端点。Gin 先排空，Logger、启用的数据库、Redis 和出站 HTTP Client 能按正确逆序保留至消费者停止。 |
| **Toolkit Config 与配置事务** | 单环境隔离；严格逐层 schema 与类型、大小写冲突、显式 env/程序覆盖、按键递归合并和数组替换。核查 `false`、`0`、空串、空数组与未设置，快照所有权、字段来源、诊断脱敏、文件和目录身份、并发读取、版本、Prepare/Commit/Rollback、取消。普通业务 map 不应被全局折叠，只有声明为 HTTP Header 的键不区分大小写。 |
| **开发 watcher 与生产隔离** | 默认、`dev`、`!dev`、`unix`、`!unix` 和平台特化分支，含 stub；文件/目录过滤、原子替换、首建/删除目录、递归策略、debounce、kqueue 复核、队列溢出后先恢复目录订阅，以及取消和停机。无效/静态配置保留旧快照；Logger 允许的热更新可以独立生效，语义不变的 `NaN` 或等价格式不误判。单独检验 HTTP named-source 的不存在目录、重建和整次拒绝。 |
| **Logger、RotatingWriter 与 logcontext** | TRACE 至 FATAL 阈值与并发调整，`Raw()` 和封装的 caller/stack/namespace 与脱敏，以及 Raw 钩子不退出进程；关联 ID 不把原始秘密带入诊断。验证自有文件与借用 Writer 的关闭责任和期限，真实文件身份/别名/硬链接冲突，轮转、备份保留、gzip 发布前关源文件（尤其 Windows）、出错保留旧日志及句柄释放。无后台轮转维护 goroutine、无 Lumberjack。 |
| **Database/MySQL、Redis 及对应 Forge Adapter** | 禁用不接网、默认不迁移，超时、Ping、健康要求、预热拨号、连接池、失败回滚、原生接口、关闭幂等和隔离；错误链/配置/日志不泄露 DSN 或认证；区分真实服务集成、内存 mock 与主动跳过的环境测试。 |
| **Collection** | 公开符号恰为 `Map`、`MapErr`、`Filter`、`FilterMap`、`GroupBy`、`ToMap`、`Unique`、`UniqueBy`；具名切片、nil/空、独立浅拷贝、有序单次回调、错误链、首项去重/末项覆盖、NaN 与原生 map 键语义；检查单测、Example、Fuzz 与 Benchmark 是否确实覆盖所称行为，不把有意约定的回调/键前置条件当缺陷。 |
| **HTTP Client 核心、文件和长流** | 从原生请求构造到 `Do`/`Stream`、高层解码、认证/重试、文件/流、观测和关闭逐路径检查，使用 §3 专项矩阵。验证独立包不反向依赖 Forge、Gin/TOML 或外部遥测 SDK。 |
| **Forge HTTP Module 与 resilience** | 公共/服务 TOML 的同一配置事务、凭据绑定和资源归属见 §3；进程内 token bucket、并发门和熔断均可选，审查按客户端/host/origin 隔离、有界状态/队列、取消、释放时机、半开和默认失败分类。 |
| **示例、CI、部署与分发** | 五种既有 Gin/数据库/Redis 组合不等于出站 HTTP 集成；另审 HTTP Module、本地 fixture 与组合用法。核对根模块及外部 `replace` 用法、Go 双基线、可达依赖、脚本退出和清理、CI 权限、Docker 非 root、镜像中项目/工具链/生产依赖许可与通知、SIGTERM。`scratch` 的入站 smoke 不等于已配置出站 HTTPS 的系统根或证书材料。 |

## 3. HTTP Client 专项审查

| 路径 | 必须追踪的行为 |
|---|---|
| **传输和所有权** | 确认唯一默认引擎是标准 `net/http` + `*http.Transport`；自建/模板克隆/任意 `RoundTripper` 借用互斥，不改 live 配置、每请求不建池。`RoundTripper()` 和 `UnsafeHTTPClient()` 是仅可信客户端的逃生口，不暴露托管 Client 的可变对象，不承诺托管策略。区分各阶段期限、H1/H2 复用、固定/环境代理、TLS 根与 mTLS 身份、闲连接清理和借用资源关闭责任。 |
| **目标、状态与正文** | `trusted` 允许合法私网；`public_only` 检查规范 URL、目标/端口，每次真实直连核查全部 DNS 地址并拨经校验字面 IP，重定向再校验且禁止旁路。核查主机/SNI、cookie/jar 与敏感 Header/查询值跨源泄露、无凭据明文和不信任代理边界。`Do`/`Stream` 状态语义一致；跳转错误可伴随已关闭原生 Response。高层检查状态与 Content-Type，区分 HEAD/204/205/304 和真正空体，错误有界预览、保留错误链；有界读覆盖 gzip、未知长、恰好达到限额和多一个字节。 |
| **重试、身份和扩展** | 区分应用尝试、跳转 hop、底层重放和对端处理次数。Go 1.26.11 的 H1 零字节分支和 H2 连接/流恢复不等同应用幂等判断；检查普通 API/钩子无法以大小写变体或空切片绕过两种保留头；显式幂等选项不等于启用重试。有体 native 副本不得暴露应用回放工厂；POST 须有服务去重契约、显式 opt-in、可回放正文、允许的错误与剩余预算；不得声称 exactly-once。查签名/认证/中间件顺序，`Retry-After`、取消与错误分类，CookieJar 仅独立同源借用。观测标签低基数；日志、预览和底层原始 cause 的使用边界明确。 |
| **文件、SSE 和并发韧性** | Multipart 应流式、每次尝试上限、错误或提前响应时关闭已接手 reader/pipe；下载校验状态后才开始交付，检查短写、取消、发布前临时文件和原子不覆盖、非 Unix 替换限制。SSE 验证 200+类型、204 停止、空闲/行/事件/字节上限、`Last-Event-ID`、重连次数/上下文、消费路径关闭责任。并发许可持有到正文结束或关闭，退避不占额度；熔断状态和在途探针并发安全。 |
| **Forge 多文件装配与重载** | `conf` 只作为 Forge 配置根，每一层读取 `httpclient.toml` 和非递归 `services/<name>.toml`，不把 `[httpclient.services.*]` 当磁盘写法。查发现排序、命名、重复大小写、缺/空目录、拒绝链接/非普通文件/越界、解析失败及来源诊断。顺序为 Go 默认 → base 公共 → base 服务 → 环境公共 → 环境服务 → env → 程序；凭据、TLS 私钥、Jar 不串服务。所有计划成功后一次发布不可变 Registry，失败回滚，不探测下游。静态或被遮蔽的 HTTP 源变更也需拒绝整次开发重载；生产不动态换池。 |

不要把明确不属于首版的 HTTP/3、Range 续传、并行分段、TOML Transport Profile、生产动态热替换或应用侧 SDK 默认导入计作缺陷。验收 OAuth2/OTel/Prometheus 的接入契约和示例，不把它们当根模块运行时依赖。

### 跨包调用链

至少逐条跟踪：

- 配置源 → schema/有效配置 → 模块依赖与是否启用 → Init/发布 → 服务读取 → readiness → Shutdown/回滚/关闭。
- dev 文件事件/溢出 → 目录重订阅 → 完整 Snapshot → 变更判定 → Prepare/Commit 或整次拒绝 → Shutdown 取消。
- Gin 入站请求 → 业务注入出站客户端 → 调用 context/凭据/传输 → 返回或流式读取 → inbound drain → 出站 registry 停收、取消和连接池关闭 → Logger 清理。
- Go Module/客户端依赖 → 业务样例构建 → 生产符号与可达包 → Docker 附带许可、配置、健康和 SIGTERM。

## 4. 建议验证与证据记录

记录实际平台、`go version`、标签、所用 fixture 和关键 `SKIP`；区分“被引用会话运行过”“当前工作树运行过”和“源码推断”。默认建议在根目录执行：

```bash
go version
go env GOMOD GOWORK
go mod verify
go mod tidy -diff
GOTOOLCHAIN=local GOFLAGS=-mod=readonly make check
GOTOOLCHAIN=local GOFLAGS='-mod=readonly -tags=dev' make audit-builds
go test -mod=readonly -count=1 -cover ./...
go test -mod=readonly -count=1 -run '^Example' ./toolkit/config ./toolkit/collection
go test -mod=readonly -race -count=2 ./toolkit/httpclient/... ./forge/modules/httpclient
go test -mod=readonly -race -tags=dev -count=2 ./toolkit/config ./forge/dev ./forge/modules/httpclient
```

- **生产隔离**：`make audit-builds` 现有脚本覆盖 web-only 的 watcher、DB/Redis 等门；若要对未注册的 HTTP Adapter 作出结论，额外查看 web-only 的 `go list -tags= -deps`、相应二进制符号和实际 `forge.WithModules`，不能把脚本既有输出说成已经检查了所有 HTTP 依赖。检查有/无 HTTP 模块两个路径，并分开根模块声明与最终链接。
- **Go 双基线与平台**：在已具备的 Go 1.26.0 工具链下用 `GOTOOLCHAIN=local` 独立构建、测试；不能用 1.26.11 成功或 `go.mod` 声明代替。受工具链下载或校验阻塞时如实记录，不通过关闭校验或提高最低版本绕过。Windows 交叉构建或生成测试二进制不等于 Windows 运行验证；当前工作流的 Windows job 覆盖 Logger，不自动证明出站文件发布的 Windows 运行行为。
- **HTTP 专项**：选测重放边界、异常响应、CookieJar、文件/SSE、限流熔断、配置继承、工作树实际的 dev watcher。H1 对端计数、Toolkit 次数和 Go 实际连接/stream 是不同指标；H2 ALPN/复用的通过不能替代 GOAWAY/流拒绝恢复专项。所有受控网络 fixture 用回环或内存 transport，不访问生产服务。
- **Fuzz/benchmark**：在仓库外可写副本中按需执行 `FuzzUnique`、`FuzzToMap`、`FuzzSSEParser`、`FuzzSuggestedFilename`（分别有界运行，每次一个目标），以及 Collection / `BenchmarkDoJSON` 的短时 `-benchmem`。写明时长、种子、执行数与失败语料；短时 fuzz 非穷举，内存响应 benchmark 非真实端到端吞吐。
- **部署检查**：有授权且环境就绪时，再跑 `scripts/integration.sh`、`scripts/smoke.sh`、`scripts/smoke-air.sh`（默认和 `dev-air`）与 `scripts/smoke-docker.sh`。核对真实 MySQL/Redis 未跳过、HTTP/SIGTERM、独立业务模块、CompileDaemon/Air 与应用内配置监听的区分、实际镜像许可与非 root。使用只读模式时，把会格式化或构建写入的脚本放到仓库外副本。不把本地 CI 命令等同于远端 GitHub Actions。

## 5. 已知回归清单（复审时重验，不重复立案）

引用的上一轮复审已经报告修复下列问题；可从源码和回归用例检查是否仍成立，只有当前证据证明行为回退才列为新发现：

1. Logger 借用输出或自有文件操作不让 Forge 停机无界等待；关键失败或停机请求让 readiness 及时失效。
2. TOML schema 大小写冲突被拒、env 字段名准确匹配；静态 `NaN` 未变化不阻断无关动态更新；watcher 溢出恢复订阅后重载。
3. RotatingWriter 文件真实身份唯一；gzip 发布前关闭读取句柄；Raw/封装的 caller、堆栈、namespace 正确且不漏脱敏。
4. Docker 镜像包含项目及实际生产链接范围内所需的许可证和通知，并保持非 root 和正常 SIGTERM。

## 6. 报告格式

1. **结论**：是否建议合入或发布；把代码缺陷、测试/平台缺口和外部分发门禁分开。无可信发现就直说，不虚构问题。
2. **发现**：按 `P0`（紧急阻塞）、`P1`（合入/发布前）、`P2`（有具体影响）、`P3`（较小且可操作）排序去重。每条提供精确的 `相对路径:行号`、触发前提、跨包因果链与影响、最小建议及回归测试，标注“本地已验证”“代码证实”或“待验证”。
3. **覆盖清单**：按 §2 条目标注已审查/部分/未审查，列自有文件总数、排除项、构建标签、实际调用链和不足，不声称看过未覆盖文件。
4. **实际验证与发布边界**：逐条列命令、平台、结果（含 `SKIP`/未执行/环境失败），说明工作树是否变化。修复模式再列实际改动、回归与未处理项；只读模式最后给整改顺序，不自动修复。
