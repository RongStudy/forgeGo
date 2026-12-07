# Forge Toolkit HTTP Client：Phase 2A-Design 公共 API 冻结提案

**设计基准。** 2A–2D 的实现范围和验证结果见 [实施说明](httpclient-implementation.md)，使用说明见 [Toolkit HTTP Client](../../toolkit/httpclient/README.md)。底层选型保持不变：Go 标准库 `net/http` + `*http.Transport` 是唯一默认引擎。[研究报告](httpclient-research.md)保留选型、证据与实施路线。

已发布版本和未发布变更的兼容范围见 [HTTP Client 使用指南](../guides/httpclient.md#接口稳定性)。

## A. Package 结构

沿用根模块 `github.com/RongStudy/forgeGo`。最低 Go 1.26.0，开发和主 CI 使用 Go 1.26.11。下列布局记录实现计划。小文件可合并，公共包边界保持一致。

| 路径 | 职责 |
|---|---|
| `toolkit/httpclient/doc.go`、`client.go` | 包级使用/限制；构造、执行入口、私有 `*http.Client` |
| `toolkit/httpclient/config.go`、`options.go` | 默认值、校验、互斥配置和三个阶段的选项 |
| `toolkit/httpclient/request.go`、`body.go` | 原生 Request、URL/头合并、正文契约、重播工厂与幂等头保留区 |
| `toolkit/httpclient/response.go`、`errors.go` | 状态判断、有界响应/解码、元数据、错误和所有权 |
| `toolkit/httpclient/transport.go`、`policy.go` | 自建/克隆/借用模式、协议、代理、TLS、DNS、重定向、SSRF guard、原生入口 |
| `toolkit/httpclient/auth.go`、`retry.go`、`middleware.go`、`observe.go` | 鉴权、签名、重试门、钩子、脱敏日志与观察事件 |
| `toolkit/httpclient/upload.go`、`download.go`、`sse.go` | 流式 multipart、下载交付、SSE 解析和生命周期 |
| `toolkit/httpclient/registry.go`、`lifecycle.go` | 不可变注册表、所有权、连接池清理与关闭 |
| `toolkit/httpclient/resilience/gate.go`、`breaker.go` | 可选 P1：进程内限速、并发门与熔断；不改变默认引擎 |
| `forge/modules/httpclient/module.go`、`config.go`、`loader.go` | Forge 生命周期；公共/服务文件 schema、来源映射与装配计划 |
| `forge/modules/httpclient/provider.go`、`lifecycle.go` | 注册表发布、查找与关闭；桥接 Forge Logger |

Toolkit 不依赖 Forge、Gin、TOML 或观测 SDK。Forge 使用现有配置事务；拟议的受限「命名配置文件源」是 Loader/Forge 的集成改动，不是 HTTP Toolkit 公共 API，不引入通用插件系统。OAuth2、OpenTelemetry、Prometheus 先交付应用侧适配示例，不冻结第三方适配包接口。Transport Profile、运行时客户端注册、HTTP/3 和续传均不在本次签名中。

## B. 候选导出 API

下列声明省略包私有字段、实现和 import。`Option`、`RequestOption`、`CallOption`、`ModuleOption` 是不透明值，只能由构造函数产生，零值无效；不是允许业务修改内部配置的任意函数。零值 `Client/Registry/SSEStream/Module` 不可直接使用。函数名中的 `With*` 选项所属阶段由返回类型区分。

### B.1 配置、建造和原生访问

```go
type Client struct { /* 非导出字段 */ }
type Registry struct { /* 非导出字段 */ }
type Option struct { /* 非导出字段 */ }
type RequestOption struct { /* 非导出字段 */ }
type CallOption struct { /* 非导出字段 */ }

type Config struct {
    BaseURL           string
    Timeout           time.Duration
    StreamTimeout     time.Duration
    StreamIdleTimeout time.Duration
    DefaultHeaders    http.Header
    Transport         TransportConfig
    Limits            Limits
    Retry             RetryPolicy
    Redirect          RedirectPolicy
    Target            TargetPolicy
    Logging           LoggingConfig
}
type TransportConfig struct {
    DialTimeout, TCPKeepAlive, IdleConnTimeout time.Duration
    TLSHandshakeTimeout, ResponseHeaderTimeout, ExpectContinueTimeout time.Duration
    MaxIdleConns, MaxIdleConnsPerHost, MaxConnsPerHost int
    MaxResponseHeaderBytes int64
    HTTP2 bool
    Compression CompressionMode
    Proxy ProxyConfig
    TLS TLSConfig
}
type CompressionMode string
const (
    CompressionAutoGzip CompressionMode = "auto_gzip"
    CompressionIdentity CompressionMode = "identity"
)
type ProxyMode string
const (
    ProxyDirect ProxyMode = "direct"
    ProxyEnvironment ProxyMode = "environment"
    ProxyFixed ProxyMode = "fixed"
)
type ProxyConfig struct { Mode ProxyMode; URL string }
type TLSConfig struct {
    MinVersion uint16
    RootCAs *x509.CertPool
    Certificates []tls.Certificate
    ServerName string
    IdentityOrigins []string
}
type Limits struct {
    MaxRequestBodyBytes, MaxResponseBodyBytes, MaxStreamBodyBytes int64
    MaxDownloadBodyBytes, MaxErrorPreviewBytes int64
    MaxMultipartParts int
    MaxMultipartMetadataBytes int64
}
type RedirectMode string
const (
    RedirectNone RedirectMode = "none"
    RedirectSameOrigin RedirectMode = "same_origin"
    RedirectAllowlist RedirectMode = "allowlist"
)
type RedirectPolicy struct { Mode RedirectMode; MaxHops int; AllowedOrigins []string }
type TargetMode string
const (
    TargetTrusted TargetMode = "trusted"
    TargetPublicOnly TargetMode = "public_only"
)
type TargetPolicy struct {
    Mode TargetMode
    RequireHTTPS bool
    AllowedOrigins []string
    AllowedPorts []uint16
    DeniedCIDRs []netip.Prefix
}
type LoggingConfig struct {
    Enabled, LogRequest, LogResponse, LogBody bool
    MaxBodyLogBytes int64
    RedactHeaders, RedactQuery, RedactJSONPaths, BodyJSONAllowPaths []string
}

func DefaultConfig() Config
func ValidateConfig(cfg Config, opts ...Option) error
func New(cfg Config, opts ...Option) (*Client, error)
func WithTransport(template *http.Transport) Option
func WithRoundTripper(rt http.RoundTripper) Option
func WithDialContext(dial func(context.Context, string, string) (net.Conn, error)) Option
func WithResolver(resolver *net.Resolver) Option
func WithProxyFunc(proxy func(*http.Request) (*url.URL, error)) Option
func WithCookieJar(jar http.CookieJar) Option
func (c *Client) RoundTripper() (http.RoundTripper, error)
func (c *Client) UnsafeHTTPClient() (*http.Client, error)
func (c *Client) CloseIdleConnections()
func (c *Client) Shutdown(ctx context.Context) error

func NewRegistry(defaultClient *Client, named map[string]*Client) (*Registry, error)
func (r *Registry) Default() (*Client, error)
func (r *Registry) Get(name string) (*Client, error)
func (r *Registry) Names() []string
func (r *Registry) Shutdown(ctx context.Context) error
```

`DefaultConfig` 是程序化配置起点，不对传给 `New` 的零字段做猜测式补齐。`ValidateConfig` 与 `New` 用同一套纯校验及来源选择，不拨号或调用业务回调；不替代证书文件 I/O 或后续使用的网络校验。客户端默认复用其唯一连接池。

| 传输来源 | 生效配置与冲突处理 | 构造、共享、关闭责任 |
|---|---|---|
| **自建**：`Config.Transport`，无替代来源 | 唯一传输配置来源；可选 `WithDialContext` 或 `WithResolver`（互斥）。`WithProxyFunc` 仅可信模式并要求 `ProxyConfig` 仍为默认 `direct`；代理和 TLS 身份须通过额外组合安全校验。 | 每个 Client 自建一个标准 Transport，不使用可被进程修改的 `http.DefaultTransport`。Client 拥有，`CloseIdleConnections`/`Shutdown` 可关闭其空闲连接。 |
| **模板克隆**：`WithTransport(*http.Transport)` | 模板是传输设置唯一来源；传入的 `Config.Transport` 必须与 `DefaultConfig().Transport` 等效、不得另给 dial/resolver/proxy option。不能用配置悄悄覆盖模板或反向覆盖显式不同配置；拒绝已知 `TLSClientConfig.InsecureSkipVerify`。 | `Clone` 后用新池，每个 Client 单独拥有克隆。不关闭原模板；不把同一模板的两次 `New` 当作共享。模板在构造时不得被更改，引用的 TLS 回调、私钥和代理闭包须不可变/并发安全；已知可复制的引用深拷贝。仅可信模式。 |
| **借用**：`WithRoundTripper(http.RoundTripper)` | 借用对象是唯一传输来源，同样要求 `Config.Transport` 等效默认、无 dial/resolver/proxy option。该对象的 TLS、代理、头上限及阶段超时不由 Toolkit 默认强加；Toolkit 仍管理调用期限、URL、认证、限制、重试与返回体。仅可信应用使用。 | 不复制、不中途修改，也不调用借用对象的 `Close` / `CloseIdleConnections`；共享需由组合根明确决定，并在全部使用者停后统一清理。 |

自有传输仅在自动协商且完整 `Content-Encoding` 列表只有一个 `gzip` 时透明解压。高层 helper 检查传输实际返回的全部编码值；若借用传输已修改响应头，Toolkit 无法恢复原始编码列表，需由其所有者保证解码结果正确。
| **`WithHTTPClient`** | **删除，不接受外部 Client 模板。** managed Client 私有且冻结，`Timeout=0`，Toolkit 用 context 统一管理总期限；外部的 transport / jar 分别走明确入口。`WithTransport` 与 `WithRoundTripper` 同时出现、来源重复、nil/typed nil 均报错。 | 避免浅拷贝 `Jar`、`CheckRedirect` 和 `Transport` 后形成隐式共享或第二个策略来源。 |

`RoundTripper()` 是优先的原生入口，返回只暴露 `RoundTrip` 的不透明包装，不提供可向下断言并修改的 live `*http.Transport`。标准 `*http.Transport` 可在 `WithTransport` 注入时完整配置。`UnsafeHTTPClient()` **每次构造一个独立原生 Client**，初始借用同一底层包装、`Timeout=0`、无 Jar、默认不跟随重定向；修改它的字段不会修改 managed Client。两者都是逃生接口，请求不经过 Toolkit 的目标 URL 校验、默认头、认证/签名、幂等保留头、应用重试、托管重定向、总超时、尺寸限制与日志/指标；仍可能受原生传输与调用者 context 约束。底层 TLS 客户端证书、SNI 和代理设置依然在，不能将原生句柄当成可以随意请求任意目标的「无身份」客户端。新调用在核心停止接单后拒绝，已启动的原生 I/O 不算入 Managed Shutdown，调用方应先结束原生 I/O、关闭其 body、再关 owner。`public_only` 两个访问器均返回 `ErrNativeAccessDenied`，且禁止外部 transport、resolver、dial、代理、Jar、身份注入。访问器不授予可变 live 对象。

### B.2 请求、响应、文件和 SSE

```go
type Body struct { /* 非导出字段 */ }
type BodyFactory func(context.Context) (io.ReadCloser, error)
type Decoder func(context.Context, ResponseMeta, io.Reader, any) error

func JSON(v any) Body
func Form(values url.Values) Body
func Text(s string) Body
func Bytes(p []byte, contentType string) Body
func Reader(r io.Reader, contentType string) Body
func Replayable(open BodyFactory, contentType string, size int64) Body
func WithBody(body Body) RequestOption
func WithPathParams(params map[string]string) RequestOption
func WithQuery(values url.Values) RequestOption
func WithHeaders(headers http.Header) RequestOption
func WithTimeout(timeout time.Duration) CallOption
func WithResponseLimit(maxBytes int64) CallOption
func WithRoute(label string) CallOption
func WithRetry(policy RetryPolicy) CallOption
func WithIdempotencyKey(key string) CallOption
func WithLegacyIdempotencyKey(key string) CallOption

func (c *Client) NewRequest(ctx context.Context, method, target string, opts ...RequestOption) (*http.Request, error)
func (c *Client) Do(req *http.Request, opts ...CallOption) (*http.Response, error)
func (c *Client) Stream(req *http.Request, opts ...CallOption) (*http.Response, error)
func (c *Client) DoJSON(req *http.Request, out any, opts ...CallOption) (ResponseMeta, error)
func (c *Client) GetJSON(ctx context.Context, target string, out any, opts ...RequestOption) (ResponseMeta, error)
func (c *Client) PostJSON(ctx context.Context, target string, in, out any, opts ...RequestOption) (ResponseMeta, error)
func (c *Client) DoBytes(req *http.Request, opts ...CallOption) ([]byte, ResponseMeta, error)
func (c *Client) DoText(req *http.Request, opts ...CallOption) (string, ResponseMeta, error)
func (c *Client) DoDecode(req *http.Request, out any, dec Decoder, opts ...CallOption) (ResponseMeta, error)

type Progress struct { Attempt int; Part string; Transferred, Total int64 }
type ProgressFunc func(context.Context, Progress) error
type FilePart struct {
    Field, Filename, ContentType string
    Open BodyFactory
    Reader io.Reader
    Size int64
}
type MultipartSpec struct { Fields url.Values; Files []FilePart; Progress ProgressFunc }
type DownloadOptions struct { Progress ProgressFunc; Replace bool; SyncFile bool }
func Multipart(spec MultipartSpec) Body
func SuggestedFilename(header http.Header) (string, error)
func (c *Client) Download(req *http.Request, dst io.Writer, cfg DownloadOptions, opts ...CallOption) (ResponseMeta, error)
func (c *Client) DownloadFile(req *http.Request, path string, cfg DownloadOptions, opts ...CallOption) (ResponseMeta, error)

type Event struct { Type, ID, Data string }
type SSEState struct { LastEventID string; RetryAfter time.Duration; HasRetryAfter bool }
type SSEParserLimits struct { MaxLineBytes, MaxEventBytes int }
type SSEParser interface { Next() (Event, error); State() SSEState }
type SSEParserFactory func(io.Reader, SSEState, SSEParserLimits) (SSEParser, error)
type SSEOptions struct {
    ParserLimits SSEParserLimits
    HeartbeatTimeout time.Duration
    MaxReconnects int
    ReconnectDelay, MaxReconnectDelay time.Duration
    ParserFactory SSEParserFactory
}
type SSEStream struct { /* 非导出字段 */ }
func DefaultSSEOptions() SSEOptions
func (c *Client) OpenSSE(req *http.Request, cfg SSEOptions, opts ...CallOption) (*SSEStream, error)
func (c *Client) ReceiveSSE(req *http.Request, cfg SSEOptions, onEvent func(context.Context, Event) error, opts ...CallOption) error
func (s *SSEStream) Meta() ResponseMeta
func (s *SSEStream) Next() (Event, error)
func (s *SSEStream) Close() error
```

`NewRequest` 不联网，返回原生请求。`orders/{id}` 相对基址目录，`/orders/{id}` 从源根解析；非根 BaseURL 以 `/` 结束。不把基址路径当安全边界；占位符是单路径段，拒绝空、点、斜杠/反斜杠等歧义值。普通头按大小写无关合并，明确查询按键替换并保留多值。`Content-Type` 可显式设置但不能与生成的 multipart 边界矛盾。`Replayable`/`FilePart.Size` 的 `-1` 为未知长度；`FilePart.Open` 与 `Reader` 二选一。`Progress.Total=-1` 为未知；进度单次尝试内单调，不代表服务器已确认，也不跨尝试累加。

原始方法使用 `req.Context()`，不重复接收上下文；一次请求只执行一次，不并发复用。便捷 JSON 方法只收构建选项；需要单次重试、幂等键、流式上限或总期限覆盖时用 `NewRequest` + 对应方法。`WithTimeout` 仅缩短已有模式/调用方期限，长流模式可由它增加正的总期限；`WithResponseLimit` 只收紧当前模式上限。`WithRoute` 为组合根定义的低基数日志标签，不可传任意用户路径。

### B.3 认证、重试、扩展与诊断

```go
type TokenFunc func(context.Context) (string, error)
type AttemptInfo struct { Number int; Method, Origin string }
type AttemptResult struct { Attempt AttemptInfo; Meta ResponseMeta; Err error }
type Authenticator interface { Authenticate(*http.Request, AttemptInfo) error }
type AuthenticatorFunc func(*http.Request, AttemptInfo) error
func (f AuthenticatorFunc) Authenticate(req *http.Request, info AttemptInfo) error
type Signer interface { Sign(*http.Request, AttemptInfo) error }
type SignerFunc func(*http.Request, AttemptInfo) error
func (f SignerFunc) Sign(req *http.Request, info AttemptInfo) error
func Bearer(source TokenFunc) Authenticator
func Basic(username, password string) Authenticator
func HeaderAPIKey(name string, source TokenFunc) Authenticator
func QueryAPIKey(name string, source TokenFunc) Authenticator
func WithAuthenticator(a Authenticator) Option
func WithSigner(s Signer) Option
func WithCredentialOrigins(origins ...string) Option

type RetryCondition func(context.Context, AttemptResult) bool
type RetryDelay func(context.Context, AttemptResult) (time.Duration, error)
type RetryPolicy struct {
    Enabled bool
    MaxAttempts int
    InitialInterval, MaxInterval time.Duration
    Multiplier float64
    Jitter bool
    Statuses []int
    TransientNetworkErrors, RespectRetryAfter, AllowKeyedNonIdempotent bool
    Condition RetryCondition
    Delay RetryDelay
}
type RetryPhase string
const (
    RetryScheduled RetryPhase = "scheduled"
    RetryStarted RetryPhase = "started"
)
type RetryEvent struct { Phase RetryPhase; Previous AttemptResult; Next int; Delay time.Duration }
type RetryHook func(context.Context, RetryEvent)
func DefaultRetryPolicy() RetryPolicy
func WithRetryPolicy(policy RetryPolicy) Option
func WithRetryHook(h RetryHook) Option

type BeforeRequest func(*http.Request) error
type BeforeAttempt func(*http.Request, AttemptInfo) error
type AfterHeaders func(context.Context, AttemptResult) error
type BeforeDecode func(context.Context, ResponseMeta) error
type ErrorMapper func(context.Context, *Error) error
type AttemptFunc func(*http.Request, AttemptInfo) (*http.Response, error)
type AttemptMiddleware func(AttemptFunc) AttemptFunc
func WithBeforeRequest(h BeforeRequest) Option
func WithBeforeAttempt(h BeforeAttempt) Option
func WithCallBeforeAttempt(h BeforeAttempt) CallOption
func WithAfterHeaders(h AfterHeaders) Option
func WithBeforeDecode(h BeforeDecode) Option
func WithAttemptMiddleware(m ...AttemptMiddleware) Option
func WithErrorMapper(m ErrorMapper) Option

type LogFunc func(context.Context, slog.Level, string, ...slog.Attr)
type Redactor func(context.Context, string) bool
type ObservationPhase string
const (
    ObserveCallStart ObservationPhase = "call_start"
    ObserveAttemptStart ObservationPhase = "attempt_start"
    ObserveAttemptHeaders ObservationPhase = "attempt_headers"
    ObserveRetryScheduled ObservationPhase = "retry_scheduled"
    ObserveRetryStarted ObservationPhase = "retry_started"
    ObserveBodyDone ObservationPhase = "body_done"
    ObserveCallDone ObservationPhase = "call_done"
)
type Observation struct {
    Phase ObservationPhase
    Method, Origin, Route string
    StatusCode, Attempt int
    Kind ErrorKind
    Elapsed time.Duration
    Bytes int64
}
type Observer func(context.Context, Observation)
func WithLogFunc(log LogFunc) Option
func WithObserver(o Observer) Option
func WithRedactor(r Redactor) Option

type ErrorKind string
const (
    KindRequest ErrorKind = "request"
    KindEncode ErrorKind = "encode"
    KindDecode ErrorKind = "decode"
    KindDNS ErrorKind = "dns"
    KindConnect ErrorKind = "connect"
    KindTimeout ErrorKind = "timeout"
    KindTLS ErrorKind = "tls"
    KindCanceled ErrorKind = "canceled"
    KindTransport ErrorKind = "transport"
    KindHTTPStatus ErrorKind = "http_status"
    KindBodyRead ErrorKind = "body_read"
    KindBodyWrite ErrorKind = "body_write"
    KindLimit ErrorKind = "limit"
    KindAuth ErrorKind = "auth"
    KindPolicy ErrorKind = "policy"
    KindHook ErrorKind = "hook"
)
var (
    ErrRequestTooLarge error
    ErrResponseTooLarge error
    ErrRetryExhausted error
    ErrClientClosed error
    ErrClientNotFound error
    ErrNativeAccessDenied error
    ErrReservedHeader error
    ErrSSEStopped error
    ErrAtomicPublishUnsupported error
)
type ResponseMeta struct {
    StatusCode, Attempts, RetryCount int
    Protocol, Method, Origin, Route string
    Duration time.Duration
    // 非导出原始头
}
func (m ResponseMeta) Headers() http.Header
func (m ResponseMeta) String() string
func (m ResponseMeta) GoString() string
type AttemptSummary struct { Number, StatusCode int; Kind ErrorKind; Elapsed time.Duration }
type Error struct { /* 非导出字段 */ }
func (e *Error) Error() string
func (e *Error) GoString() string
func (e *Error) Unwrap() error
func (e *Error) Kind() ErrorKind
func (e *Error) Op() string
func (e *Error) Meta() ResponseMeta
func (e *Error) Preview() (body []byte, truncated bool)
func (e *Error) Attempts() []AttemptSummary
type RetryError struct { /* 非导出字段 */ }
func (e *RetryError) Error() string
func (e *RetryError) GoString() string
func (e *RetryError) Unwrap() error
func (e *RetryError) Is(target error) bool
```

`ResponseMeta.Headers` 与 `Error.Preview` 显式返回副本，可能含敏感数据；安全格式化不含这些内部数据或底层错误文本。`Error.Unwrap` 保留原因（必要时 `errors.Join`，如状态错误加读体被取消）。`RetryError` 仅表示本来有资格的重试耗尽，`Is(ErrRetryExhausted)` 为真、保留 `*Error` 和可检查链；不可重放或策略本来不允许，不算耗尽。Context 优先区分取消和 deadline，DNS/TLS/连接依赖有类型的原始原因与 I/O 阶段，不匹配字符串，不把网络错误当 HTTP 状态。

### B.4 Forge 适配和可选韧性接口

`forge/modules/httpclient` 的导出候选如下，类型 `client.*` 来自 Toolkit，模块可按已有 Forge `forge.WithModules` 注册。`New` 不执行 I/O，名称冲突、绑定错误在装配校验阶段报告；模块实例单次应用生命周期使用。

```go
type Module struct { /* 非导出字段 */ }
type ModuleOption struct { /* 非导出字段 */ }
type CredentialBinding struct {
    AllowedOrigins []string
    Authenticator client.Authenticator
    Signer client.Signer
}
func New(opts ...ModuleOption) *Module
func WithClientOptions(name string, opts ...client.Option) ModuleOption
func WithCredentialBinding(name string, binding CredentialBinding) ModuleOption
func RegistryFrom(app *forge.App) (*client.Registry, error)
func Get(app *forge.App, name string) (*client.Client, error)
func (m *Module) Name() string
func (m *Module) DependsOn() []string
func (m *Module) OptionalDependsOn() []string
func (m *Module) ConfigSpec() forge.ConfigSpec
func (m *Module) Init(ctx context.Context, app *forge.App) error
func (m *Module) Start(ctx context.Context) error
func (m *Module) Stop(ctx context.Context) error
```

`toolkit/httpclient/resilience` 为 P1 可选接口；不引入外部依赖。公共接口薄，限额状态留在包内。

```go
type Gate interface { Acquire(context.Context, client.AttemptInfo) (release func(), err error) }
type GateFunc func(context.Context, client.AttemptInfo) (release func(), err error)
func (f GateFunc) Acquire(ctx context.Context, info client.AttemptInfo) (func(), error)
type GateScope string
const (
    ScopeClient GateScope = "client"
    ScopeHostname GateScope = "hostname"
    ScopeOrigin GateScope = "origin"
)
type TokenBucketConfig struct {
    Rate float64
    Burst, MaxWaiters, MaxKeys int
    WaitLimit, IdleTTL time.Duration
    Scope GateScope
}
type ConcurrencyConfig struct {
    Limit, MaxWaiters, MaxKeys int
    WaitLimit, IdleTTL time.Duration
    Scope GateScope
}
func NewTokenBucket(cfg TokenBucketConfig) (Gate, error)
func NewConcurrencyGate(cfg ConcurrencyConfig) (Gate, error)
func WithGate(gate Gate) client.AttemptMiddleware
type BreakerState string
const (
    BreakerClosed BreakerState = "closed"
    BreakerOpen BreakerState = "open"
    BreakerHalfOpen BreakerState = "half_open"
)
type BreakerConfig struct {
    ConsecutiveFailures, WindowSize, MinSamples, HalfOpenMax int
    FailureRatio float64
    OpenFor time.Duration
    IsFailure func(client.AttemptResult) bool
    OnChange func(from, to BreakerState)
}
type Breaker struct { /* 非导出字段 */ }
func NewBreaker(cfg BreakerConfig) (*Breaker, error)
func (b *Breaker) State() BreakerState
func WithBreaker(b *Breaker) client.AttemptMiddleware
var (
    ErrAdmissionRejected error
    ErrCircuitOpen error
)
```

`Gate.Acquire` 只在成功时交回一次性释放函数，限速令牌不退还（可返回 nil）；并发令牌持有到失败、消费 EOF、关闭或取消，不能只算响应头。等待受 ctx、`WaitLimit`、`MaxWaiters` 限制；`WaitLimit=0` 不等待，动态目标状态有 `MaxKeys` 与惰性 TTL，不设常驻 goroutine。普通 breaker 实例只对一个客户端/明确指定的上游组使用；连续失败门槛或比例窗口二选一，开/半开用时钟惰性切换，状态变化回调在锁外执行。默认按尝试的传输和 5xx 头部结果判断，不统计调用方取消、准入拒绝、签名/解码错误；不会把 SSE 主动关闭计为失败。

### B.5 幂等头：区分 Go 1.26.11 的行为与 Toolkit 契约

**源码证据。** 以下适用于 Go **1.26.11** 的标准传输，不是 Toolkit 重试规则，也不是以后 Go 版本的承诺：

- **HTTP/1.1：** [`persistConn.shouldRetryRequest`](https://github.com/golang/go/blob/go1.26.11/src/net/http/transport.go#L815-L863) 对普通失败先排除 `errMissingHost` 和新连接。在**已复用连接**上，`nothingWrittenError` 分支先于幂等检查：`outgoingLength()==0 || GetBody!=nil` 时可重新尝试，方法不限。其他失败须通过 [`Request.isReplayable`](https://github.com/golang/go/blob/go1.26.11/src/net/http/request.go#L1534-L1559)，而且只对首个响应字节的特定读错误 `transportReadFromServerError` 或 `errServerClosedIdle` 允许重放。不是每次网络错误都重放，HTTP 状态码也不触发这段逻辑。
- `isReplayable` 要求空体（`nil`/`http.NoBody`）或 `GetBody != nil`，再要求方法恰为 GET（空 method 按 GET）、HEAD、OPTIONS、TRACE，**或** `Header` map 存在规范键 `Idempotency-Key` / `X-Idempotency-Key`；PUT/DELETE 不属于这组原生方法。 [`Header.has`](https://github.com/golang/go/blob/go1.26.11/src/net/http/header.go#L70-L75) 只查 map 的键是否出现，不检查值；正常 `Header.Set` 会规范化键。`[]string{}`/nil slice 的键可触发判定而不发出该头，`[]string{""}` 也会触发判定，后者是空值头而不是可靠业务键。不得把非规范大小写当成禁用重放的机制。
- **HTTP/2：** [`http2shouldRetryRequest` / `http2canRetryError`](https://github.com/golang/go/blob/go1.26.11/src/net/http/h2_bundle.go#L8058-L8106) 处理不可用连接、合格的 GOAWAY、`REFUSED_STREAM` 及对端特定 `PROTOCOL_ERROR`；这里**不查 method、幂等头或 H1 的复用条件**。无体可复用，有 `GetBody` 取新体；没 `GetBody` 的流体仅在该分支判定连接不可用、还未开始读体时复用，否则报不可回放。是否以及多少次进入该循环取决于协议接入路径；此外外层 [`Transport.roundTrip`](https://github.com/golang/go/blob/go1.26.11/src/net/http/transport.go#L718-L748) 对「无可用缓存 H2 连接」有单独重选分支，仍受 [`rewindBody`](https://github.com/golang/go/blob/go1.26.11/src/net/http/transport.go#L779-L812) 约束。不能把 H1 的注释当成 H2 保证。

| native 入参 | HTTP/1.1 已复用连接 | 符合 HTTP/2 恢复条件 |
|---|---|---|
| 无体（`nil` / `NoBody`） | 未写出可再试；首字节/空闲失败仍要符合方法或规范标记规则 | 可重选或重试请求，不以方法/标记为门槛 |
| 有体且有 `GetBody` | 未写出可再试，即使 POST 无标记；其他符合错误仍要满足方法/标记。`rewindBody` 仅在已读/关时调用工厂 | 可通过工厂取新体；工厂失败则返回错误 |
| 有体无 `GetBody` | 不通过上述普通 H1 判定。`ContentLength=0` 但 `Body` 非 nil/NoBody 时是未知长，不是「无体」 | 可能在尚未读体的连接不可用路径重选；已消耗或需回放的体不能由工厂恢复 |

**Toolkit 公共规则。**

1. 两个名字均为**保留头**，大小写不敏感。`DefaultHeaders`、TOML、`WithHeaders`、直接构造的 `req.Header`、钩子、中间件、认证与签名均**不得自行加、删、覆盖**它们。以 map 键扫描（包括空切片、非规范大小写和重复变体），不以 `Header.Get` 判断。前置传入就立即失败；最终发送门再比较仅由 Toolkit 注入的预期单值，污染时返回 `KindPolicy`、可 `errors.Is(err, ErrReservedHeader)`，不静默剥离、不发请求。自定义 `RoundTripper` 在该门之后，若自行改写就是应用越过契约，Toolkit 不能替其保证。
2. `WithIdempotencyKey` 显式写 `Idempotency-Key`，`WithLegacyIdempotencyKey` 显式写 `X-Idempotency-Key`；二选一且只出现一次。键必须非空、1–255 个可见 ASCII 字符、无空白/控制符，不自动 trim、生成、记录或在重试间更换。Key 在签名之前写入，签名只能读取；带键请求不自动跟随任何跳转，以免把键传到不同端点。使用任一选项都表示调用方了解服务端去重契约、同意发该头及其可能触发的原生语义；`Enabled=false` 依然会发这个头。若只想在无体 POST 发送标准幂等头却要求 Go H1 永不据其判断重放，默认引擎**不能**提供该组合；不通过非规范大小写或伪造空体实现。
3. 应用层非幂等重试必须同时满足 `Enabled`、`MaxAttempts>1`、`AllowKeyedNonIdempotent`、本次显式幂等选项、该目标的业务契约、可回放正文以及可重试错误/状态和剩余时间；否则至多一次 Toolkit 尝试。默认 Toolkit 方法集合是 GET/HEAD/OPTIONS/PUT/DELETE，允许条件回调收紧（比如有副作用的 PUT）；与 Go H1 集合不同。原始 `GetBody` 或 Toolkit 的工厂保留在操作私有状态，**所有有体的 managed native 尝试副本统一清除 `GetBody`**，也不自动跟随有体跳转；每次 Toolkit 尝试从工厂重新打开相同内容。不改变 Content-Length、不把有体伪成 `NoBody`。这一措施不关闭无体和协议层恢复分支，也不保证业务服务未处理上一次请求。
4. Toolkit `attempt` 只统计实际进入 native client 的逻辑尝试；重定向 hop、Transport 自己再次尝试、上游观察到的请求次数分别统计。每次 **Toolkit** 尝试重做 token、签名时间和 nonce，发生在该尝试内部的标准库重放不会重跑 Toolkit 钩子。操作预算仍涵盖 native I/O。没有 exactly-once 或绝对不重发承诺；服务端去重、私有幂等记录和对账是业务责任。需自定义线级策略时用专有可信 transport 并单独验证，不提供不起作用的「关闭一切原生重放」开关。

### B.6 状态、响应体和错误矩阵

| 方法 | 正常路径 | HEAD、空体及特殊状态 | 失败与响应体所有权 |
|---|---|---|---|
| `Do` / `Stream` | **同一种状态语义**：非 2xx 本身不报错；返回最终原生 `*http.Response`，正文由调用者关。差异只有预算：`Do` 普通；`Stream` 流式总时长、空闲和 byte limit。正常不跟随的跳转为最后一份 3xx + nil 错误。 | HEAD/204/205/304 空体，不能用 HEAD/304 的声明 Content-Length 判超限。空响应同样由调用方 `Close`。不承诺 101 升级后写入/双工，WebSocket 等使用原生逃生入口。 | 初始校验、传输、context、正文工厂失败或限额 preflight 等通常 `(nil, error)`。沿用 Go 的特例：`CheckRedirect` 策略/安全错误可返回上一份 `(res, err)`，Body **已关闭，不可读**；可检查状态/头。交付后超限、短读、超时、取消从 `Body.Read` 返回，不自动重试，仍须 `Close`。 |
| `DoJSON`、`GetJSON`、`PostJSON`、`DoBytes`、`DoText`、`DoDecode` | 检查最终 2xx；在普通限额内读体/解码。JSON 支持 `application/json`、`+json` 和缺失类型，严格单个 JSON 值；Text 不隐式转字符集；Bytes 原样交付已接受的编码（默认 Go 解压后的字节）。 | 成功 HEAD、204、205、真正空 2xx：不调用 decoder、不改 `out`，Bytes 为 nil、Text 为 `""`；只有空白但非零的 JSON 不是空体。304 和其他非 2xx 是 HTTP 状态错误，不提供缓存合并。 | 从不返回原生 Response；内部关体，状态错误有界预览。读失败 Bytes/Text 不返回部分成功；自定义/JSON decoder 可能已修改 `out`，失败时不得使用其内容。自定义 decoder 只借用 bounded reader，成功后核心仍在同一预算内读完/验证，不在失败后无界排空。 |
| `Download` / `DownloadFile` | 先校验状态和内容策略再触碰目标。V1 只接受非 HEAD 的最终 `200 OK`；P2 才允许经过校验的 206。成功的 200 零字节可写空流/发布空文件。 | HEAD 是请求用法错误，不发送；204、205、206、304 和其他状态是下载协议状态错误，不写 writer、不建目标文件。 | 内部关体，不返回原生 Response；writer 可能已部分写入，不回滚、不关外部 writer、不重试已交付数据。文件先写同目录临时文件，成功才提交；失败删除临时文件。 |
| `OpenSSE` / `ReceiveSSE` | 只接受无体 GET，`Accept: text/event-stream`；验证 `200` **且**媒体类型后才交付流/回调。合法 200 空流的首次 `Next` 为 EOF，可选择重连。 | HEAD/非 GET/带体属于请求错误；204 不重连，`OpenSSE` 返回 `ErrSSEStopped`（附状态元数据），`ReceiveSSE` 正常结束；205、304 及其他非 200 是状态错误。200 错误媒体类型是协议策略错误。 | 不返回原生 Response。`OpenSSE` 成功后调用方关 `SSEStream`，`ReceiveSSE` 内部关闭每条流；握手失败时助手关闭，状态/类型错误最多读取有界预览。读、解析、超限、超时和取消由 `Next` / `ReceiveSSE` 返回。只对可恢复断流按专用策略重连，不从错误位置续读或重放已交付事件。 |

所有发起执行的入口接管请求体；`NewRequest` 未交给执行时由调用方负责关闭已经接手的 reader（见 §F）。高层错误预览有 `MaxErrorPreviewBytes`，标明预览截断与原始原因；发现额外读/关闭错误时保留状态及 cause。应用重试停止后，若最后一份状态响应可用，`Do`/`Stream` 仍返回响应且状态不成为 error；高层助手可用 `RetryError` 包裹最终状态。如果等待已选中的重试时取消、旧响应已关，不返还它为可读响应；返回 ctx 错误及已有元数据/链。成功体检测实际溢出，不将 `io.LimitReader` 的 EOF 当真实结束；调用者提前关闭原生流则不保证验证未读部分。

### B.7 扩展顺序与 CookieJar

1. 逻辑调用进入后复制请求可变元数据并确定期限/限额；`BeforeRequest` 一次，允许加业务头或拒绝，不替换正文或绕过目标策略。`AttemptMiddleware` 按注册顺序由外到内，每次最多调用 `next` 一次（拒绝重复调用，不发第二次）；可拒绝或包裹响应 Close 作资源记账，不抢读/替换正文内容。准入先于打开正文。构造装配的公共中间件在各服务专用中间件之外；没有单次请求级 around 中间件。
2. 客户端 `BeforeAttempt` → `WithCallBeforeAttempt` → 注入稳定幂等头 → `Authenticator` → 目的地/头校验 → `Signer` → 最终安全、头和正文契约复核 → native 发送。目的源不能由钩子切换，签名不得改方法、URL、被保护头或消费原始一次性体；第三方签名需要摘要时使用预计算/可重读源。业务 token 或自定义函数透过 `req.Context()` 协作取消。延迟打开的正文源在需要时从该尝试 context 建立。
3. `AfterHeaders` 按序只看副本（不消费正文）；其错误、本地短路、认证签名、编码解码和 writer/进度错误不自动重试。重试仅在安全门和选定临时网络错误/HTTP 状态内；可选 `Condition` 收紧，`Delay` 仍受上限、ctx 和 `Retry-After` 下限约束。放弃的响应有界排空或关闭，再发 `RetryScheduled`；可取消等候后发 `RetryStarted`。最终高层正常解码才调用 `BeforeDecode`，失败仍关体；`ErrorMapper` 作用于最终对外错误，补充而非替换原始链。原始 `Read` 错误由有界正文返回，不允晚期 mapper 改写 `Read` 协议。
4. 观测事件区分调用、尝试、响应头、重试与流终止；`Redactor(ctx, fieldPath)==false` 只可删已安全字段，不能访问原始秘密或恢复默认遮盖。`LogFunc`、Observer、RetryHook 不返回错误，不得消费体，不承担业务控制流程。默认日志不输出查询值、任意 URL 路径或底层 cause，不记录幂等键、Cookie/Set-Cookie、Authorization、Proxy-Authorization、API Key 和凭据；仅可信已缓冲小 JSON 且字段明确允许才可能记录经过脱敏的正文。全部扩展在锁外同步调用，须并发安全、不保留请求引用、不重入 Shutdown；无额外 goroutine 强制打断不合作的扩展。单一 body 或事件 reader/writer 不承诺并发复用。
5. **CookieJar 默认 nil。** 每个 Client 可通过 `WithCookieJar(http.CookieJar)` 显式借入一个并发安全 Jar；业务应为每个会话边界创建独立 Jar（例见 §E），不从多个服务或 Transport 模板继承，也不自动克隆任意 Jar。相同 Jar 若被调用方手动复用会共享状态，不能通用地用 interface 比较判重；Forge 不隐式这么做。要求专用 `BaseURL` 的单一 HTTPS origin，且只允许同源或不跳转；禁止跨源 allowlist、`public_only`、自定义 `Request.Host`、额外手工 Cookie 头和 `WithSigner` 组合。Go [在 native send 内读写 Jar](https://github.com/golang/go/blob/go1.26.11/src/net/http/client.go#L173-L194)，并可按 `Request.Host` 而不只是 URL 选择 Cookie；因此 guard 按完整 scheme/host/port 约束，不能依赖 Jar 自己隔离端口，也不保证 Jar 注入的 Cookie 参与签名。自定义 Jar 须限制 cookie 范围并尊重可信 origin；HTTP 错误、重定向或被重试的响应也可能更新会话，不能视为事务回滚。关闭 Client/Registry **不关闭、不清空** Jar；若自定义 Jar 背后有文件、goroutine 或 Close，由提供者自行管理。原生逃生 Client 无 Jar。

## C. 默认配置与安全边界

| 配置 | `DefaultConfig()` / 默认规则 | 理由与验证 |
|---|---|---|
| `BaseURL`、`DefaultHeaders` | `""`、nil。`New` 未传 credential binding/Jar/签名器/观察器/回调。 | 无服务或秘密的隐式继承；Programmatic `New(DefaultConfig())` 可调用任意有效 HTTPS 目标，但不是 SSRF 防线。 |
| 调用期限 | `Timeout=10s`、`StreamTimeout=2m`、`StreamIdleTimeout=30s`。下载用流期限；`Do` 和 JSON 等用普通期限；原生 `http.Client.Timeout` 设 0。 | 普通 timeout 必须正；StreamTimeout 显式 0 表示无固定总限，仅在已有正空闲限的情况下允许，仍尊重外层 ctx 和关闭。空闲按阻塞读等待，不惩罚本地处理已读事件。 |
| 连接和协议 | dial `3s`、TCP keepalive `30s`、idle `90s`、TLS 握手 `5s`、响应头 `8s`、100-continue `1s`；MaxIdleConns 100、每 host 10、MaxConnsPerHost 50；头上限 `65536` 字节；HTTP/1.1 和 TLS HTTP/2（无 h2c）。 | 连接数不等于 HTTP/2 并发数；实际通过 `http.Protocols` 指定。连接上限显式 0 不限制，`MaxIdleConns=0` 明确定义为不限制总闲连接，`MaxIdleConnsPerHost=0` 表示 Go 默认的 2，不用 0 表示禁复用。时长默认须正；`ExpectContinueTimeout=0` 表示不等 100；`TCPKeepAlive=0` 走 Go 默认，负值仅允许显式 `-1s` 禁用。 |
| 代理、TLS、压缩 | `direct`，无固定 URL；TLS ≥1.2（可设 1.3），系统根、证书空、无 SNI override；`auto_gzip`。 | 不读环境代理，除非显式 `environment`；`fixed` 仅 HTTP/HTTPS/SOCKS5/5h 且无配置口令。`identity` 禁止自动解压；默认体限计返回的解压后字节，高层拒绝未支持的编码。HTTPS 代理与共享目标 mTLS/SNI 组合、无明文敏感凭据为硬门；模板/借用边界见 §B.1。 |
| 体与 multipart | 请求 `10 MiB`，普通响应 `10 MiB`，流 `100 MiB`，下载 `1 GiB`，错误预览 `4 KiB`，multipart 128 个 parts、元数据 `64 KiB`。 | 限额必须正；预览不得大于普通、流或下载限额，单次收紧后再取最小；计数加一及 duration 计算检查溢出。部件字段/文件名还须符合 MIME 规则，不为日志、算长或下载缓冲整文件。需要大上传显式增大服务 cap。 |
| 重试 | `Enabled=false`，`MaxAttempts=3`（禁用时有效次数 1），`200ms` 起、最大 `2s`、倍率 `2`、抖动开；状态 `{408,429,502,503,504}`、临时网络开、`RespectRetryAfter=true`、`AllowKeyedNonIdempotent=false`，Condition/Delay nil。 | 启用时最大尝试 1–10，非幂等需按 §B.5。`Retry-After` 支持秒数/HTTP-date，等候取合格值与本地 backoff 的较大者，超过上限或剩余时间时停止，不提前发。 |
| 重定向与目标 | 同源，最多 5 跳；无跨源列表。`trusted`、`RequireHTTPS=true`，AllowedOrigins/AllowedPorts/DeniedCIDRs 空。 | 默认仅跟随无体 GET/HEAD；`trusted` 允许已知私网服务，显式关闭 HTTPS 要求的客户端不能使用敏感凭据。基址存在时只对绑定目标开放；可信模式空端口列表允许可解析的合法端口，`public_only` 空列表只许 443（HTTPS）。严格模式走受控直连、验证解析到的全部 IP，再拨已验证字面 IP，验证每个跳转目标；拒绝私有/环回/链路本地/非公网及自定义禁止范围。 |
| 日志 | `Enabled=false`、`LogRequest=true`、`LogResponse=true`、`LogBody=false`、`MaxBodyLogBytes=2048`，自定义脱敏集合与正文允许清单空。 | 仅显式注入 logger；Forge 开启后用 `App.Log`。强制屏蔽秘密字段的基线不能关闭；允许清单空时无正文字段。 |
| `DefaultSSEOptions()` | 行 `64 KiB`、事件 `1 MiB`；`HeartbeatTimeout=0` 继承客户端 stream idle，`MaxReconnects=0`（关闭）；重连起始 `1s`、上限 `30s`，默认 parser。 | 非零 heartbeat 仅收紧客户端读空闲限；设 1–10 次才启用重连，节流服从同一逻辑流 deadline，服务端 `retry` 可在已验证区间内影响延时；204 停止。自定义 parser 仍经过 bounded reader，必须执行同等行/事件限额，核心再次约束输出事件和 ID。 |
| 文件下载 | `DownloadOptions{}` 无进度、不覆盖、不同步磁盘。 | 同目录临时文件，成功后提交。无覆盖必须用平台原子 no-replace，不支持时 `ErrAtomicPublishUnsupported`；明确 `Replace` 才原子替换，`SyncFile` 只同步该文件，不承诺目录 fsync 或断电恢复。 |

默认值可经 §D 配置或 `Config` 覆盖，必要的跨字段约束不变。`public_only` 不是对所有拓扑的 SSRF 保证，需配合可信 DNS 与出口 ACL；拒绝不受控 Host/SNI/代理/Dial/TLS 自定义，按可信服务和公网址分离。Go 1.26.11 用于主 CI 和协议专项验证。最低 Go 1.26.0 的独立验证见[实施记录](../IMPLEMENTATION.md#最低-go-版本与业务入门验证2026-12-02)。

## D. 公共 HTTP 与命名服务的多文件配置

### D.1 物理布局与示例

业务视角是公共 `conf/httpclient.toml` 与同层的 `conf/services/*.toml`；**在 Forge 中 `conf` 是传给 `forge.WithConfigDir("conf")` 的根，实际文件放在 `base` 与选中环境子目录**。若项目已使用 `configs`，仍用该根和原有环境。不能在根目录再放一份同名文件作为第二套自动回退，生产不会读 development 或 test。只发现本层 `services`，不把它当通用租户或服务发现注册中心。

```text
conf/
├── base/
│   ├── httpclient.toml
│   └── services/
│       ├── payment.toml
│       ├── ai.toml
│       ├── storage.toml
│       └── sms.toml
├── development/                # 推荐同构；可省略相同字段及不存在的文件
├── test/
└── production/
    ├── httpclient.toml
    └── services/
        └── payment.toml
```

**公共文件：`conf/base/httpclient.toml`。** 只含启用状态与公共策略；`[httpclient.services.*]` 不是文件格式，未知字段报错。以下是完整公共 schema 的示例（列出的值取自 §C，唯模块和元数据日志在示例中开启）。

```toml
[httpclient]
enabled = true

[httpclient.defaults]
timeout = "10s"
stream_timeout = "2m"
stream_idle_timeout = "30s"

[httpclient.headers]
User-Agent = ["forge-example/1"]

[httpclient.transport]
dial_timeout = "3s"
tcp_keep_alive = "30s"
max_idle_conns = 100
max_idle_conns_per_host = 10
max_conns_per_host = 50
idle_conn_timeout = "90s"
tls_handshake_timeout = "5s"
response_header_timeout = "8s"
expect_continue_timeout = "1s"
max_response_header_bytes = 65536
http2 = true
compression = "auto_gzip"

[httpclient.transport.proxy]
mode = "direct"

[httpclient.transport.tls]
min_version = "1.2"

[httpclient.limits]
max_request_body_bytes = 10485760
max_response_body_bytes = 10485760
max_stream_body_bytes = 104857600
max_download_body_bytes = 1073741824
max_error_preview_bytes = 4096
max_multipart_parts = 128
max_multipart_metadata_bytes = 65536

[httpclient.retry]
enabled = false
max_attempts = 3
initial_interval = "200ms"
max_interval = "2s"
multiplier = 2.0
jitter = true
statuses = [408, 429, 502, 503, 504]
transient_network_errors = true
respect_retry_after = true
allow_keyed_non_idempotent = false

[httpclient.redirect]
mode = "same_origin"
max_hops = 5

[httpclient.target]
mode = "trusted"
require_https = true

[httpclient.logging]
enabled = true
log_request = true
log_response = true
log_body = false
max_body_log_bytes = 2048
redact_json_paths = ["$.customer.email"]
body_json_allow_paths = []
```

`redact_headers` 和 `redact_query` 已弃用，旧 TOML 仍可读取。这两个字段对日志没有影响。默认日志只使用已选定的请求元数据，不输出请求头、响应头或 URL 查询参数。启用正文日志时，仍使用 `body_json_allow_paths` 和 `redact_json_paths` 控制 JSON 字段。

**命名文件是平铺 schema，没有包裹表。** 一个文件对应一个逻辑 Client，而非一个 API endpoint。`payment.toml` 同时服务 `POST /orders`、`GET /orders/{id}`、`POST /refunds` 等。认证、目标/代理/TLS 或资源预算确有不同才拆客户端。

`conf/base/services/payment.toml`：

```toml
base_url = "https://payment.example.com/v1/"
timeout = "5s"
credential_binding = "payment"

[retry]
enabled = true
max_attempts = 3
statuses = [429, 502, 503, 504]
allow_keyed_non_idempotent = false

[redirect]
mode = "none"
```

非幂等 Payment 下单需要重试时，建议仅对经过确认的端点用 `WithRetry` + `WithIdempotencyKey` 授权，不默认给整个支付 Client 的 POST 开启应用重试。掌握相关端点的去重契约后才考虑服务级选开；仍须逐调用显式提供键。

`conf/base/services/ai.toml`：

```toml
base_url = "https://ai.example.com/v1/"
timeout = "60s"
stream_timeout = "0s"
stream_idle_timeout = "45s"
credential_binding = "ai"

[retry]
enabled = false

[redirect]
mode = "none"
```

`conf/base/services/storage.toml`：

```toml
base_url = "https://storage.example.com/v1/"

[limits]
max_request_body_bytes = 1073741824
```

`conf/production/httpclient.toml`：

```toml
[httpclient.defaults]
timeout = "8s"
```

`conf/production/services/payment.toml`：

```toml
timeout = "4s"
```

此例 production 默认及没有再设普通超时的 AI 均为 `8s`（环境公共层有意优先于 base 的单服务值）；Payment 由环境服务层再覆盖到 `4s`。若 AI 要保留 `60s`，在 `production/services/ai.toml` 中显式注明。AI 长流设置不被普通 `timeout` 覆盖。

### D.2 字段归属与合并

| 字段组 | 公共文件 | 服务文件与约束 |
|---|---|---|
| 启用、期限、默认头 | `enabled` 与 `defaults.{timeout,stream_timeout,stream_idle_timeout}`、`headers`；模块默认禁用 | 扁平的时长和 `[headers]`；没有 `enabled`（服务成员来自扫描，不支持环境删除单个成员，见下）。普通头值用字符串数组；校验名称、控制字符、保留头和大小写折叠。 |
| Transport/TLS/代理 | §D.1 的共有字段；可选 `proxy.url`（模式必须 fixed、无 userinfo）、`tls.root_ca_file`（追加可信根） | 同组覆盖；额外 `tls.server_name`、`tls.client_cert_file`、`tls.client_key_file`、`tls.identity_origins`，不可写公共文件。路径绝对、指向部署授权的本地材料，不是密钥内容；空 CA 路径明确退回系统根。证书和私钥视为同一来源/同一层替换的原子对，两者同时空明确清除；有身份或 SNI 覆盖时要求独立的精确 HTTPS 源列表，限制与 BaseURL 的结合。 |
| 身份与目标 | 无 `base_url`、`credential_binding` 或目标源 allowlist；公共 `target` 仅可配置模式、HTTPS 要求、`allowed_ports`、`denied_cidrs`，公共 `redirect` 不得开启跨源解析 | `base_url` 是服务私有；可信命名服务必填，专用 `public_only` 允许无基址的绝对 URL。`credential_binding` 非空引用代码绑定；`target.allowed_origins` 和 `redirect.allowed_origins` 是服务专用的 `scheme://host[:port]` 数组。跨源需两份目标策略允许，并满足无凭据限制，不能把允许目标误作允许发送凭据。 |
| 字节、重试、日志 | §D.1 中的已知字段；不提供关闭强制脱敏的开关 | 按字段覆盖；`statuses=[]` 显式清空状态重试（不等于关闭临时网络重试）；日志清单为空只清自定义项。诊断不得打印配值或库异常文本。 |
| 只允许由代码注入 | CookieJar、本机自定义拨号器/代理回调/Transport、认证器、签名器、用户中间件和回调、环境或密钥系统取密钥的方法 | 不为这些实例设计 TOML 字段；不得在任何层存明文口令、token/API Key、`Authorization`、`Cookie`、签名、代理认证、私钥字节或带凭据/查询/片段的 BaseURL。已知敏感头、幂等保留头及 hop-by-hop 头拒绝；任意自定义名字不能被程序可靠识别，**配置只允许写非密普通头**。 |

严格的优先级（从低到高）为：**Go 默认 → base 公共 → base 该服务 → 环境公共 → 环境该服务 → 显式环境变量绑定 → 程序显式覆盖 → 单次请求选项**。公共默认 Client 不应用服务层。每个服务都从独立默认副本开始，逐层应用，绝不将前一个服务当模板。公共层根本不能表示服务身份字段；服务在自己的 base/环境之间可以继承身份，但若基址变更不在凭据或 mTLS 明确允许的源内，整份配置失败，不跟着新地址注入旧身份。

| 形态 | 精确语义 |
|---|---|
| 字段不存在 vs `false`、`0` | 保存原始字段存在性（逐层键映射 / pointer patch）；只赋值出现的字段。`false` 生效，数值 `0` 只有 §C 允许才生效，否则是验证错误，不能回退至默认。 |
| 嵌套表、map | 递归按键合并；空表不抹消继承。保留每个生效叶的文件名和字段路径。 |
| Header | 先校验本层大小写重复（即使值相同），再以规范键合并。`Name=[]` 是删除该继承头；明确空字符串值 `[""]` 仅允许在非保留且标准支持该头时设置，不等同于删除。 |
| 数组 | 整体替换、不隐式追加；`[]` 明确清空清单。清空后仍遵守模式最低安全限制（如公网空端口仍只有 443）。 |
| 空字符串 | 时长、枚举及要求非空的字段非法；可信服务 `base_url=""` 非法。明确允许清空可选的绑定名、代理 URL（模式须不再 fixed）、CA 路径、SNI 及整个 TLS 证书对；均不退回旧值。MIME、URL 和凭据引用不做无声明的空值推断。 |

复用 Forge 现有 `EnvBinding` / `forge.WithBindings` 和 `forge.WithOverrides`（Go 标量/表补丁）。例：`FORGE_HTTPCLIENT_TIMEOUT` 显式绑定 `httpclient.defaults.timeout`；`PAYMENT_BASE_URL` 显式绑定 `httpclient.services.payment.base_url`。`httpclient.services.*` **仅是归并后 snapshot 与绑定/覆盖的逻辑路径**，不是公共文件写法。环境变量与代码各自一层：先应用该层公共补丁到所有客户端，再施各自命名补丁；同层冲突按「命名胜公共」，同字段重复绑定报错。外部输入只覆盖已发现名字，不可凭 env/override 偷增服务。不存在的显式 env 变量不生效。`WithClientOptions` 是最后的构造选项，例如注入独立 Jar 或用 `WithRetryPolicy` 明确代替该客户端有效重试策略；无静默的不同 transport 来源互相覆盖（见 §B.1）。`WithTimeout`/`WithResponseLimit` 只收紧；`WithRetry` 只替换本次逻辑调用策略，不能越过安全门。

`credential_binding` 只引用 `WithCredentialBinding` 注册的稳定名字。绑定明确列出 HTTPS 允许源，且其 `Authenticator` / `Signer` 至少其一有效；对各有效服务检查 BaseURL，装配为 Toolkit 的 `WithCredentialOrigins` 等选项。不能再用直接身份 option 与绑定冲突或扩大绑定范围。令牌可由业务从明确的环境变量或密钥管理器获得；解析和 `Init` **不调用** token/鉴权函数、不探测下游；执行时取密钥，失败保持可分类且脱敏。Cookie session、代理认证、TLS 私钥都不从公共配置或其他服务继承。应用使用 `WithClientOptions` 注入某个服务独立 Jar/代理时，凭据约束仍成立。

### D.3 文件发现、来源与装配事务

1. **选层。** 先沿用 Forge 的 `BaseDir` 与环境选择，不自行读 `FORGE_ENV`。配置根必须存在；`base` 与选中的环境层目录不存在视为无该层，同层 `httpclient.toml` 不存在时不添加公共补丁（若所有层都不存在，模块仍默认禁用，显式启用覆盖仍可创建默认 Client）。`services` 不存在或为空不是错误；只有默认 Client 也合法。服务只出现在所选环境层也可定义新名字，合并后必须完整。不能通过删除同名环境文件禁用 base 服务；它仅撤销该环境覆盖，真正删除服务定义需从起始层删除并重启。
2. **扫描并定名。** 每层以非递归方式列举扩展名大小写不敏感为 `.toml` 的候选，必须实际用小写 `.toml`，文件名基干严格匹配 ASCII `^[a-z][a-z0-9_-]{0,62}$`，`default` 保留。`.hidden.toml`、`Foo.toml`、`foo.TOML`、带点前缀/路径字符、同层 Fold 后重名均报错，不静默跳过；报告排序后的第一个确定性错误。不同层相同合法文件名是有意覆盖，不是冲突；大小写变体始终非法。先收集候选并按字节序排序，再读取解析。非 TOML 条目/不匹配的子目录不扫描；若目录名恰是 TOML 候选则报类型错误。上限拟定为 256 个不同服务、每个 HTTP TOML 256 KiB；不依赖目录迭代顺序。
3. **限制文件系统。** 只读取可信配置根下当前层的普通文件；`services`、公共 TOML 和候选服务 TOML 都不允许是符号链接或特殊文件，即使链接没越界也拒绝。复用 [`toolkit/config`](../../toolkit/config/loader.go) 的 `os.Root`、`Lstat`/打开后身份校验和 Unix `O_NOFOLLOW/O_NONBLOCK` 路径；给 HTTP 文件加限量读取。不拼接来自 TOML/环境的任意文件名；候选列出后消失/替换、权限错误、不可信类型、越界均视为加载失败，不当作空目录或覆盖回退。配置根及其父路径由部署方管理，不承诺在敌对可写配置目录中安全运行。
4. **归并并校验。** 扩展现有 Loader 的一个受限命名文件源，登记到 `httpclient` 段。当前 [`readDir`](../../toolkit/config/loader.go) 跳过子目录，不能靠旧 Loader 自动完成。新路径在同一次 `Load` 的文件阶段先收集两层源和名字；复用 TOML 严格逐层解码、字段存在性、安全错误和来源记录。公共文件只能含 `[httpclient]`；将 `defaults` 下三个时长与同级公共表投影到服务可继承的补丁形状。服务文件以平铺 schema 解码并在内存归入 `httpclient.services.<name>`。已知名字并集先建空项，然后每层先公共 fan-out，再命名 overlay；随后将该段的 env/程序输入按同顺序投影，非 HTTP 段保留原算法。输出一个有效 snapshot，`Files()` 覆盖所有源文件且叶节点记录真实来源（例如 `conf/base/services/payment.toml:retry.max_attempts`），不用临时合成 TOML 或第二轮环境选择。文件语法、未知字段、非法策略组合均使候选快照失败；包括后来被覆盖的未知字段。格式错误只能安全指出文件与行列（字段无法可靠识别时不猜）。
5. **初始化。** 在 Forge 注册模块时提供 schema/来源声明，未注册时：仅公共 `enabled=false` 且没有服务声明可接受；启用、其他 HTTP 配置或递交服务文件均明确报 `ErrModuleNotRegistered`。已注册但禁用仍做配置源、schema 和纯配置合法性检查，不读证书/密钥、不解析运行时绑定、不创建资源。启用后先校验**所有**服务及代码选项（含未知/重复服务名、绑定、组合、证书路径、`ValidateConfig`），本地读证书并准备全部配置后才创建。默认 Client 先创建，其余按稳定名字；任一失败/ctx 取消清理已创建的自有客户端池，不关闭借用资源，保留最初错误。Registry 构造或 `app.Provide` 失败也回滚，模块 `Stop` 对部分 Init 安全。必须一次性发布不可变 Registry；不部分成功、不执行外部请求、DNS/鉴权探测或启动 ping。

### D.4 Transport Profile 取舍

**第一版不提供 TOML `transport_profiles` 或 `transport_profile` 字段，不维护隐式共享池。** 没有 Profile 时确定地按服务有效 `TransportConfig` 各建一个拥有池；继承相同数值不等于共享。配置文件数不强制一律不同物理池：有明确 owner 的代码可以用 `WithRoundTripper` 把同一 transport 显式借给几个可信 Client，此处不承诺独立 `CloseIdleConnections`；owner 只在所有借用 Client/逃生调用结束后统一关池。

共享对**同一目标/同一路由**的热连接与 TLS 握手最有收益，不同外站只共享全局配额和基础对象，通常不能共享同一连接；还会产生连接/队列争用，SSE 可能占掉普通请求资源。代理/代理凭据、TLS 根/客户端身份/SNI、DNS/拨号、目标信任或 SSRF 校验不同必须隔离，不用参数表面相同自动判等。未来如实际有池/握手瓶颈，才考虑 App 范围命名 Profile：单一池 owner、严格等效安全约束、客户端只借用、统一销毁；不按配置文件名偷偷共享、不用动态注册或全局单例。

### D.5 重载与监控现有缺口

初版所有 HTTP 配置均为静态。生产没有 HTTP 动态替换。开发时复用 `forge/dev.Enable` 和 `App.ReloadConfig`，扩充现有 watcher 的目标规划，加入两个活动层的 `services` 子目录和公共文件父目录；不存在/空目录时监听最近存在的受控祖先，在目录创建/替换后接上非递归监听，能检测首个新增文件。不因当前 `Snapshot.Files()` 没有该目录而漏掉它，不启动独立 HTTP watcher，也不扫未选环境。

`ReloadConfig` 当前先拒绝旧文件缺失、再比较生效配置。HTTP 应在该通用判断前比较所属源集合和逐文件规范化补丁，与有效 `httpclient` 一起判断：增删、有效字段改动（即使被更高层遮蔽）、环境/程序有效配置改变均给 `forge.ErrRestartRequired`；纯注释/等价格式不视为策略变化。变更造成 HTTP 配置非法时返回带脱敏来源诊断且 `errors.Is(err, forge.ErrRestartRequired)` 的错误；对其他非 HTTP 配置沿用既有诊断。任一 HTTP 变化拒绝整个开发重载事务，旧 snapshot、Registry、池与已注入 Client 完全不变。以后若支持热换，须另设计准备、原子切换、在途排空及新旧 transport 所有权，不能简单替换指针。

## E. 典型使用示例

下面第一个 Go 块是一份完整的候选包示例，所有本地帮助函数均在块内。参数由调用者提供，可用受信本地 HTTPS fixture 验证 JSON、认证/签名、错误/重试、文件和 SSE；自签测试服务通过专用根池或 `readClonedTransport` 传入受信模板，不跳过证书验证。基址以 `/` 结尾，文件目标放在受信临时目录。令牌、签名材料只是参数，不提交真实秘密；示例签名只用于具备相同约定的 fixture，不代替支付协议。

```go
package examples

import (
    "context"
    "crypto/hmac"
    "crypto/sha256"
    "crypto/x509"
    "encoding/hex"
    "errors"
    "fmt"
    "io"
    "log/slog"
    "net/http"
    "net/http/cookiejar"
    "net/url"
    "os"
    "strings"
    "time"

    hc "github.com/RongStudy/forgeGo/toolkit/httpclient"
)

type item struct {
    ID string `json:"id"`
}

func shutdown(ctx context.Context, stop func(context.Context) error) error {
    end, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
    defer cancel()
    return stop(end)
}

// 默认客户端、原生 context 和 GET JSON；target 是绝对 HTTPS URL。
func readDefault(ctx context.Context, target string) (out item, err error) {
    c, err := hc.New(hc.DefaultConfig())
    if err != nil { return out, err }
    defer func() { err = errors.Join(err, shutdown(ctx, c.Shutdown)) }()
    _, err = c.GetJSON(ctx, target, &out)
    return out, err
}

// Toolkit 拥有新池，不取得注入模板的所有权。
func readClonedTransport(ctx context.Context, target string, template *http.Transport) (out item, err error) {
    c, err := hc.New(hc.DefaultConfig(), hc.WithTransport(template))
    if err != nil { return out, err }
    defer func() { err = errors.Join(err, shutdown(ctx, c.Shutdown)) }()
    _, err = c.GetJSON(ctx, target, &out)
    return out, err
}

func traceHeader(next hc.AttemptFunc) hc.AttemptFunc {
    return func(req *http.Request, info hc.AttemptInfo) (*http.Response, error) {
        req.Header.Set("X-Client-Example", "forge")
        return next(req, info)
    }
}

func fixtureSigner(secret []byte, now func() time.Time) hc.Signer {
    key := append([]byte(nil), secret...)
    return hc.SignerFunc(func(req *http.Request, _ hc.AttemptInfo) error {
        stamp := now().UTC().Format(time.RFC3339Nano)
        mac := hmac.New(sha256.New, key)
        _, _ = io.WriteString(mac, req.Method+"\n"+req.URL.EscapedPath()+"\n"+
            req.Header.Get("Idempotency-Key")+"\n"+stamp)
        req.Header.Set("X-Signature-Time", stamp)
        req.Header.Set("X-Signature", hex.EncodeToString(mac.Sum(nil)))
        return nil
    })
}

// 独立支付、AI 客户端，自定义回调、签名和中间件，及显式重试。
func useServices(ctx context.Context, payURL, aiURL string, bearer, apiKey hc.TokenFunc,
    signingKey []byte, operationKey string, roots *x509.CertPool) (err error) {
    cfg := hc.DefaultConfig()
    common, err := hc.New(cfg)
    if err != nil { return err }
    created := []*hc.Client{common}
    var registry *hc.Registry
    defer func() {
        if registry != nil {
            err = errors.Join(err, shutdown(ctx, registry.Shutdown))
            return
        }
        for _, c := range created { err = errors.Join(err, shutdown(ctx, c.Shutdown)) }
    }()

    payCfg := hc.DefaultConfig()
    payCfg.BaseURL = payURL
    payCfg.Redirect.Mode = hc.RedirectNone
    payCfg.Transport.TLS.RootCAs = roots
    payment, err := hc.New(payCfg,
        hc.WithAuthenticator(hc.Bearer(bearer)),
        hc.WithSigner(fixtureSigner(signingKey, time.Now)),
        hc.WithAttemptMiddleware(traceHeader),
        hc.WithBeforeRequest(func(req *http.Request) error {
            req.Header.Set("Accept", "application/json")
            return nil
        }),
        hc.WithAfterHeaders(func(_ context.Context, a hc.AttemptResult) error {
            if a.Meta.Headers().Get("X-Protocol-Version") == "unsupported" {
                return errors.New("不支持的上游版本")
            }
            return nil
        }),
        hc.WithBeforeDecode(func(ctx context.Context, _ hc.ResponseMeta) error { return ctx.Err() }),
        hc.WithObserver(func(ctx context.Context, e hc.Observation) {
            if e.Phase == hc.ObserveCallDone { slog.DebugContext(ctx, "出站调用完成", "status", e.StatusCode) }
        }),
        hc.WithRedactor(func(_ context.Context, field string) bool { return field != "route" }),
        hc.WithRetryPolicy(hc.DefaultRetryPolicy()),
    )
    if err != nil { return err }
    created = append(created, payment)

    aiCfg := hc.DefaultConfig()
    aiCfg.BaseURL, aiCfg.Timeout = aiURL, time.Minute
    aiCfg.Transport.TLS.RootCAs = roots
    ai, err := hc.New(aiCfg, hc.WithAuthenticator(hc.HeaderAPIKey("X-API-Key", apiKey)))
    if err != nil { return err }
    created = append(created, ai)
    registry, err = hc.NewRegistry(common, map[string]*hc.Client{"payment": payment, "ai": ai})
    if err != nil { return err }

    pay, err := registry.Get("payment")
    if err != nil { return err }
    var out item
    if _, err := pay.GetJSON(ctx, "orders/{id}", &out,
        hc.WithPathParams(map[string]string{"id": "existing"})); err != nil { return err }
    models, err := registry.Get("ai")
    if err != nil { return err }
    if _, err := models.PostJSON(ctx, "jobs", item{ID: "preview"}, &out); err != nil { return err }

    // 只在此端点确认服务端去重时允许重试 keyed POST。
    req, err := pay.NewRequest(ctx, http.MethodPost, "orders", hc.WithBody(hc.JSON(item{ID: "new"})))
    if err != nil { return err }
    retry := hc.DefaultRetryPolicy()
    retry.Enabled, retry.AllowKeyedNonIdempotent = true, true
    _, err = pay.DoJSON(req, &out, hc.WithRetry(retry), hc.WithIdempotencyKey(operationKey),
        hc.WithCallBeforeAttempt(func(req *http.Request, _ hc.AttemptInfo) error {
            req.Header.Set("X-Operation", "create-order")
            return nil
        }), hc.WithRoute("payments.create_order"))
    return err
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

// 定制 RoundTripper；mock 必须遵守 Go 的请求体 close 和返回体契约。
func readStub(ctx context.Context) (out item, err error) {
    rt := roundTripFunc(func(req *http.Request) (*http.Response, error) {
        if req.Body != nil { defer req.Body.Close() }
        if err := req.Context().Err(); err != nil { return nil, err }
        const payload = `{"id":"from-stub"}`
        return &http.Response{
            StatusCode: http.StatusOK, Status: "200 OK", Request: req,
            Header: http.Header{"Content-Type": {"application/json"}},
            ContentLength: int64(len(payload)), Body: io.NopCloser(strings.NewReader(payload)),
        }, nil
    })
    c, err := hc.New(hc.DefaultConfig(), hc.WithRoundTripper(rt))
    if err != nil { return out, err }
    defer func() { err = errors.Join(err, shutdown(ctx, c.Shutdown)) }()
    _, err = c.GetJSON(ctx, "https://example.com/info", &out)
    return out, err
}

// 由调用者提供 HTTPS 账号源；每次构造创建独立的 CookieJar。
func useSession(ctx context.Context, baseURL string, roots *x509.CertPool) (out item, err error) {
    jar, err := cookiejar.New(nil)
    if err != nil { return out, err }
    cfg := hc.DefaultConfig()
    cfg.BaseURL = baseURL
    cfg.Transport.TLS.RootCAs = roots
    c, err := hc.New(cfg, hc.WithCookieJar(jar))
    if err != nil { return out, err }
    defer func() { err = errors.Join(err, shutdown(ctx, c.Shutdown)) }()
    if _, err := c.PostJSON(ctx, "session", item{ID: "fixture-account"}, nil); err != nil { return out, err }
    _, err = c.GetJSON(ctx, "profile", &out)
    return out, err
}

// 此处 c 已显式注入；组合根管理 c 的关停，业务函数不关闭它。
func uploadAndDownload(ctx context.Context, c *hc.Client, source, destination string) error {
    upload, err := c.NewRequest(ctx, http.MethodPost, "imports", hc.WithBody(hc.Multipart(hc.MultipartSpec{
        Fields: url.Values{"mode": {"append"}},
        Files: []hc.FilePart{{Field: "file", Filename: "records.csv", Size: -1, ContentType: "text/csv",
            Open: func(ctx context.Context) (io.ReadCloser, error) {
                if err := ctx.Err(); err != nil { return nil, err }
                return os.Open(source)
            }}},
        Progress: func(ctx context.Context, _ hc.Progress) error { return ctx.Err() },
    })))
    if err != nil { return err }
    if _, err := c.DoJSON(upload, nil); err != nil { return err }
    download, err := c.NewRequest(ctx, http.MethodGet, "exports/latest")
    if err != nil { return err }
    _, err = c.DownloadFile(download, destination, hc.DownloadOptions{})
    return err
}

// 保留原生状态义务；Stream 不自动把 4xx/5xx 变成 error。
func copyStream(ctx context.Context, c *hc.Client, dst io.Writer) (err error) {
    req, err := c.NewRequest(ctx, http.MethodGet, "stream")
    if err != nil { return err }
    res, err := c.Stream(req)
    if err != nil { return err }
    defer func() { err = errors.Join(err, res.Body.Close()) }()
    if res.StatusCode < 200 || res.StatusCode >= 300 { return fmt.Errorf("HTTP 状态 %d", res.StatusCode) }
    _, err = io.Copy(dst, res.Body)
    return err
}

func firstEvent(ctx context.Context, c *hc.Client) (event hc.Event, err error) {
    req, err := c.NewRequest(ctx, http.MethodGet, "events")
    if err != nil { return event, err }
    stream, err := c.OpenSSE(req, hc.DefaultSSEOptions())
    if err != nil { return event, err }
    defer func() { err = errors.Join(err, stream.Close()) }()
    return stream.Next()
}

func subscribe(ctx context.Context, c *hc.Client, handler func(context.Context, hc.Event) error) error {
    req, err := c.NewRequest(ctx, http.MethodGet, "events")
    if err != nil { return err }
    opts := hc.DefaultSSEOptions()
    opts.MaxReconnects = 2
    return c.ReceiveSSE(req, opts, handler)
}

func describeFailure(err error) string {
    if err == nil { return "成功" }
    if errors.Is(err, hc.ErrResponseTooLarge) { return "响应超限" }
    if errors.Is(err, context.Canceled) { return "已取消" }
    if errors.Is(err, hc.ErrRetryExhausted) { return "已用完符合条件的重试" }
    var typed *hc.Error
    if errors.As(err, &typed) {
        return fmt.Sprintf("类别 %s，状态 %d", typed.Kind(), typed.Meta().StatusCode)
    }
    return "请求失败"
}
```

Forge 装配示例对应 §D 的两个绑定，`WithEnvironment` 用现有机制明确选择配置层。返回业务服务时同时返回 App owner；调用者最终调用 `app.Shutdown(ctx)`，业务服务不要调用其 HTTP Client 的 Shutdown。

```go
package composition

import (
    "context"
    "errors"
    "time"

    "github.com/RongStudy/forgeGo/forge"
    hm "github.com/RongStudy/forgeGo/forge/modules/httpclient"
    "github.com/RongStudy/forgeGo/toolkit/config"
    hc "github.com/RongStudy/forgeGo/toolkit/httpclient"
)

type Payments struct { Client *hc.Client }

func build(ctx context.Context, root string, paymentToken, aiKey hc.TokenFunc) (*forge.App, *Payments, error) {
    app, err := forge.NewContext(ctx, forge.WithConfigDir(root), forge.WithEnvironment(config.Production),
        forge.WithModules(hm.New(
            hm.WithCredentialBinding("payment", hm.CredentialBinding{
                AllowedOrigins: []string{"https://payment.example.com"}, Authenticator: hc.Bearer(paymentToken),
            }),
            hm.WithCredentialBinding("ai", hm.CredentialBinding{
                AllowedOrigins: []string{"https://ai.example.com"}, Authenticator: hc.HeaderAPIKey("X-API-Key", aiKey),
            }),
        )),
    )
    if err != nil { return nil, nil, err }
    if err := app.Start(ctx); err != nil { return nil, nil, err }
    pay, err := hm.Get(app, "payment")
    if err != nil {
        end, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
        defer cancel()
        return nil, nil, errors.Join(err, app.Shutdown(end))
    }
    return app, &Payments{Client: pay}, nil
}
```

## F. 生命周期和资源所有权

| 资源 | 所有者与关闭 |
|---|---|
| `*http.Transport` | 自建/克隆时 Client 独自拥有，`CloseIdleConnections` 只清空本 Client 自有空闲连接，不关在途也不拒绝新调用。显式借用则外部 owner 关闭。全局共享和由配置隐式合并均禁止；不能运行中改 transport、共享 TLS 回调状态、证书或拨号配置。 |
| Client、Registry、Forge | 独立 Client 由创建者关；`NewRegistry` 成功后接管传入的全部不同 Client 的 shutdown 责任（失败不转移，map 复制，拒绝 nil、重名/default 保留名、同实例重复或已有其他 owner 的注册）；`Get("default")` 与 `Default` 等价，`Names` 返回稳定排序副本。停收后查找/调用返回 `ErrClientClosed`；未知名字 `ErrClientNotFound`。Forge 独占其 Registry，业务不关闭注入资源。 |
| 管理的关停 | `Shutdown(ctx)` 幂等、可并发：先停收；Registry 一次给**所有** Client 停收，再按共享期限等候在途请求和流；期限到后取消在途、清理所有自有空闲池，返回可识别的超时/取消，不等待不合作扩展。空闲池最终清理不得阻塞在用户 I/O；需要协作的资源可能晚于返回才退出。效率上只用操作 context、结束信号与有界 timer，不为每个 I/O 启动永久后台线程。 |
| Request / Body | 构造 Body 参数不会打开文件。`NewRequest` 成功后调用方拥有请求，未执行时关闭 `req.Body`；构造失败时仍由调用者关传入的一次性 reader。进入任一执行 API 时转移请求体，核心在校验早退（包括已关闭 Client 或非法状态用途）、重试/取消时关接手的体；一旦提交 native，由满足 Go 契约的 `RoundTripper` 关闭，可能异步。核心用一次性收尾防重复关；不重复使用已提交的 request/body。每次重试获新的 body，工厂返回体和 error 时丢弃并关该体；不回放不可重读源。 |
| Response / writer | 原生 `Do`/`Stream` 成功时由调用方关闭体，EOF 可结束并发布观测，不免除 Close；`(res, err)` 的重定向例外响应已经关闭。高层助手拥有临时体并在所有分支关闭，读限额/超时/取消原链可查；不会关闭外部 `io.Writer` 或为重试回滚任意 writer。文件助手拥有并关闭临时文件，成功才发布；清理失败不得丢弃原先错误。 |
| Multipart Producer | 每个需要的尝试最多一个 `io.Pipe` writer goroutine；一侧失败、提前响应、网络取消、早退、Close 时关闭 pipe 和已打开源，停止进度；延迟打开避免漏文件。任意阻塞的来源无法由 Go 强制中断，注入的 `ReadCloser` 要能被 Close/ctx 解阻塞。 |
| SSE Stream | `OpenSSE` 成功后由调用方关闭。`Next` 单 reader，首次错误终止读取，后续调用返回同一错误。`Close` 可与待定 `Next` 协作并使其退出。定时器随 body 生命周期清理。`ReceiveSSE` 由调用 goroutine 驱动并关闭各次流。首次建连失败由常规 HTTP 重试策略处理。成功建立过流后，重连时未收到响应头的临时网络错误消耗同一重连配额并保留游标。用总期限、空闲限制、每连接字节上限、重连次数和延时约束资源。 |
| CookieJar、回调、原生逃生 | Jar、callback、exporter 均借用，框架不清空/关闭；不同服务不隐式共享。原生逃生的在途请求/响应由调用方起停，与 managed drain 无关；严格公网模式不给逃生能力。 |

## G. 编码前的冻结与后续验收清单

- [x] 策略 A 不变；没有 Resty/Req 默认引擎，Go 1.26.0/1.26.11 的双基线，原生访问不暴露 live Client/Transport。
- [x] 分离公开状态语义与 helper 协议语义、关闭责任、CookieJar 单源与借用、默认配置来源/冲突、幂等头保留与业务去重边界。
- [x] 公共/服务/环境文件结构、缺失/冲突/非法发现、继承优先级、零值与清空、静态重载和 owner 决议已列明；Profile 暂缓。样例 API 名称以 §B 为准。
- [x] 用户已明确批准开始编码并继续 2B–2D；具体执行结果以实施说明为准，下面是设计上需要覆盖的验收矩阵，不是逐项通过声明。

**完整组件的重放与集成验收计划。** 2A 已有针对保留头、移除 native `GetBody`、本地 H1/H2 和托管资源的测试，下表仍包含未执行的后续用例：

| 验证层 | 场景及必须分开记录的信号 |
|---|---|
| 纯应用策略（fake `RoundTripper`） | 用 fake 计 Toolkit 到 native 的次数；503 和临时错误不会被 fake 私自重放。表测 `Enabled=false`、POST 无键/普通头非法/option 键但禁重试、允许键与工厂才重试、不可回放、取消退避、`Retry-After`、签名与工厂每次尝试次数。有体的 native 副本 `GetBody` 必须为 nil，同时下一 Toolkit 尝试仍读到同样字节。原始状态返回与 helper `RetryError` 分开断言。 |
| 真实 H1（本地可控连接，强制关闭 H2） | 先预热 keep-alive，再用确定性 `net.Conn` 写错误模拟零字节、用复用连接的可控首字节读失败模拟模糊失败；对新连接做负例。脚本化记录 TCP 读到的完整请求数量、工厂/`httptrace.GotConn` 计数和 Toolkit 钩子次数，避免靠竞态 sleep 或只看 handler 计数。已写后测试 GET 与 POST 无键/标准键/X 键/零长度 map 标记（后者仅直接 stdlib 对照）、无体/有体 `GetBody`/一次性体。无体 POST 可能只有一次 Toolkit 尝试但多次底层尝试；H1 零字节重选不要误报为两次服务器执行。 |
| 真实 H2（本地 TLS/ALPN，受控协议故障） | 用协议级 fixture 记录 stream/连接，覆盖不接受的流或合格 GOAWAY 及可回放体；同时验证 managed `*http.Transport` 在 Go 1.26.11 的实际路径，不把直接 H2 transport 函数的 gate 当必然由外层触发。对不能保证重放的分支确认不宣称固定次数；验证请求方法/键与 H2 流恢复不等价、未消费的一次性体可重选、不反复读已消费的有体请求；以 Toolkit 次数、线级流计数和服务业务计数三层验证。 |
| 保留头与安全回归 | 所有普通入口、大小写、空值/空 slice、钩子/中间件和 signer 后置插入都应在最终门阻断；验证两种显式选项线上只发一个稳定键、日志/预览格式化不泄露；公开 URL 不给 native/Jar，Jar 隔离、Host/跨端口重定向拦截、不同会话及借用关闭有测试。 |
| 多文件、关闭与文档 | 覆盖 base 服务 → 环境公共 → 环境服务实际覆盖、显式零值/清空、非法文件/未知字段、链接/非普通文件和竞态消失、空目录、新目录、回滚/未注册/禁用、开发首文件/删除与整个事务拒绝、两个 App 不串状态；所有 §E 示例后续须可编译并以本地 fixture 验证。 |
