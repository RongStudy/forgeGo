# Forge HTTP Client：实施说明

已交付 2A–2D 的初版组件。`toolkit/httpclient` 的默认引擎是标准库 `net/http` + `*http.Transport`；`forge/modules/httpclient` 负责本地配置与装配，`toolkit/httpclient/resilience` 按需导入。不使用 Resty、Req、全局客户端或新增第三方依赖。

## Forge 多文件配置

传给 `forge.WithConfigDir("conf")` 的是配置根，沿用其他 Forge 组件的 `base` + 单环境覆盖：

```text
conf/
├── base/
│   ├── httpclient.toml
│   └── services/
│       ├── payment.toml
│       └── ai.toml
└── production/
    ├── httpclient.toml
    └── services/
        └── payment.toml
```

在 `base/httpclient.toml` 写 `[httpclient]` 和公共策略，在 `base/services/payment.toml` 直接写 `base_url`、`credential_binding`、`[retry]` 等字段。一个文件对应一个逻辑客户端，不按 API 路径拆分。完整字段和样例见 [API 设计 D](httpclient-api-design.md#d-公共-http-与命名服务的多文件配置)。

加载顺序是 Go 默认 → base 公共 → base 服务 → 环境公共 → 环境服务 → 已绑定环境变量 → 程序覆盖。默认 `FORGE_HTTPCLIENT_TIMEOUT` 绑定公共超时；命名项的 `forge.WithBindings` 使用逻辑路径，例如 `httpclient.services.payment.timeout`（这不是 TOML 声明格式）。不读未选择的环境；解析任一服务失败则整个加载失败。模块初始化先完成全部配置和身份校验，再构造并一次性发布注册表；不探测下游。开发重载检测到 HTTP 配置变化返回 `forge.ErrRestartRequired`，不替换已注入客户端。生产无 watcher。

组合根用 `forge.WithModules(httpmodule.New(...))` 显式注册，在 `Start` 之后或声明依赖的业务模块 `Init` 内用 `httpmodule.Get(app, "payment")` 获取，并保存到业务服务的构造参数。业务借用资源，由 App 停止时统一关闭。`WithCredentialBinding` 应提供允许源列表与取密钥回调；TOML 只写符号名称。同一命名服务的 TLS 客户端证书和私钥必须原子成对覆盖。不隐式共享 CookieJar 或连接池；不支持 TOML Transport Profile。

## 应用侧可选集成

下列适配位于**使用方模块**；使用方自行选择兼容 Go 1.26 的版本并管理 SDK 生命周期。本项目不固定或导入相应 SDK。

- **OAuth2**：由应用创建并复用 OAuth2 `TokenSource`，在 `httpclient.Bearer` 的 `TokenFunc` 内调用 `Token()`、检查调用 context、返回 `AccessToken`，用 `httpmodule.WithCredentialBinding` 绑定 HTTPS 目标。传统 `TokenSource.Token()` 没有每调用 context 参数，建立刷新源时要用有网络超时的服务级上下文，不能假定读取令牌总能被本次请求立即取消；需要严格逐请求中断时实现直接接受 context 的 `TokenFunc`。不要用 401 作为隐式刷新/重试信号。
- **OpenTelemetry**：可信客户端可用 `httpclient.WithRoundTripper(otelhttp.NewTransport(transport))`，`transport` 是组合根分配并关闭的标准 transport；托管客户端不接管其池。此路径不能用于 `public_only`，也不从 `Config.Transport` 再覆写池参数。签名协议若覆盖所有请求头，应在签名前注入追踪头并避免同时由包装器再注入。也可用 `WithObserver` 只采集逻辑调用/尝试，不替换 transport。
- **Prometheus**：创建应用拥有的 counter / histogram，在 `WithObserver` 中按 `ObserveCallDone`、`ObserveRetryStarted` 观察；耗时用 `Observation.Elapsed.Seconds()`，状态转换为 2xx/4xx 等族。标签限定到业务已知的客户端名称、方法、路由模板、状态族和错误类别；不要使用 URL、任意主机、请求头或原始错误。一个 SSE 连接不能当作一个短 JSON 请求；可独立汇总流完成与字节。

## 默认契约与限制

| 范围 | 实际行为 |
|---|---|
| 重放 | 两个幂等头为保留头，必须通过显式 CallOption 发送；应用重试默认关闭，已发送的 native 请求不含 `GetBody`。即使这样，标准传输内部仍可能进行连接/协议恢复，不提供「仅发送一次」或 exactly-once。 |
| 流和文件 | 下载只接受最终 200；默认同目录临时文件 + 原子不覆盖发布（使用硬链接，依赖文件系统支持）。显式 `Replace` 在 Unix 使用原子 rename；非 Unix 当前返回 `ErrAtomicPublishUnsupported`，不降级为可能非原子的替换。不承诺断电持久性或不合作 `Reader`/`Writer` 立即取消。SSE 只接受 `text/event-stream`，204 停止，是否重放事件由上游协议决定。 |
| 公网安全 | `public_only` 使用受控直连，在拨号时核验全部解析结果并仅拨已校验 IP；不使用任意注入的代理、TLS 或 transport，也不提供原生逃生。它不替代受信 DNS、出站控制或业务目标允许列表。 |
| 未纳入首版 | Range 断点续传、并行下载、HTTP/3、TOML Transport Profile、生产动态热替换和跨进程韧性；可在真实需求出现时单独评审。 |

## 验证

覆盖标准 HTTP/1.1 与 HTTP/2、连接池复用、TLS/代理、状态/错误/体上限、应用重试和本地 H1 协议恢复的分层计数、CookieJar 隔离、文件与 SSE、限流熔断、Forge 多文件合并、失败不发布和开发 watcher。测试只使用本地或内存 fixture。

```sh
GOTOOLCHAIN=local GOFLAGS=-mod=readonly make check
GOTOOLCHAIN=local go test -mod=readonly ./toolkit/httpclient -run '^$' -fuzz '^FuzzSSEParser$' -fuzztime=3s
GOTOOLCHAIN=local go test -mod=readonly ./toolkit/httpclient -run '^$' -fuzz '^FuzzSuggestedFilename$' -fuzztime=3s
GOTOOLCHAIN=local go test -mod=readonly ./toolkit/httpclient -run '^$' -bench '^BenchmarkDoJSON$' -benchmem
```

Go 1.26.11（darwin/arm64）下 `make check`、两项短时 fuzz 与内存响应 JSON benchmark 已通过。Go 1.26.0 在 macOS arm64 上通过默认和 `dev` 的全仓构建、测试与 `go vet`。提交 `24cdb04` 的 macOS 和 Windows 原生 CI 构建与测试均通过。 [最低版本验证记录](../IMPLEMENTATION.md#最低-go-版本与业务入门验证2026-12-02) · [GitHub Actions](https://github.com/RongStudy/forgeGo/actions/runs/46876303551)

HTTP/2 专项验证覆盖 TLS 协商和连接复用。针对各类 GOAWAY 或拒绝流帧的专项计数未执行。
