# Toolkit HTTP Client

独立包 `github.com/RongStudy/forgeGo/toolkit/httpclient` 使用 Go 标准库 `net/http`，无需 Forge 或新增第三方依赖。用 `DefaultConfig()` 取得显式默认值，再用 `New` 构造并复用客户端；构造不发网络请求。

```go
package example

import (
	"context"
	"errors"
	"time"

	"github.com/RongStudy/forgeGo/toolkit/httpclient"
)

// 一次性命令的完整生命周期。常驻应用在启动时构造一次，将 client
// 注入业务服务并复用，退出时再调用 Shutdown。
func catalog(ctx context.Context) (out map[string]any, err error) {
	cfg := httpclient.DefaultConfig()
	cfg.BaseURL = "https://catalog.example.com/v1/"
	client, err := httpclient.New(cfg)
	if err != nil {
		return nil, err
	}
	defer func() {
		stop, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
		defer cancel()
		err = errors.Join(err, client.Shutdown(stop))
	}()
	_, err = client.GetJSON(ctx, "items/{id}", &out,
		httpclient.WithPathParams(map[string]string{"id": "42"}))
	return out, err
}
```

- `Do` 与 `Stream` 返回原生 Response，非 2xx 不单独报错；调用者关闭正文。拒绝跳转时可能返回已经关体的 Response 和错误。`Stream` 使用独立时间、读空闲和字节预算。`DoJSON`、`DoBytes`、`DoText` 与 `DoDecode` 检查状态并在内部关闭正文，错误可用 `errors.Is/As` 检索。
- 默认 HTTPS、验证证书、直连，允许可信私网。处理不可信目标时使用独立 `TargetPublicOnly` 客户端；仍要配合可信 DNS、出口 ACL 与业务允许列表。公网模式禁用原生逃生接口。托管请求不提供 CONNECT 隧道、协议升级或自定义 Host；有这些需求时使用可信项目自管的原生传输。
- `WithTransport` 克隆标准模板且独占新池；`WithRoundTripper` 借用，Client 不关其池。`UnsafeHTTPClient` 返回独立外壳，和 `RoundTripper` 一样绕过 Toolkit 策略和在途追踪。不要在自定义传输运行中修改其配置或在拥有者关闭后使用它。
- `NewRegistry` 成功后负责关闭所有注册客户端；普通业务只借用。`Shutdown(ctx)` 停止接单，等待在途操作，超时则发出取消并清理自有闲连接。
- 应用层重试默认关闭；Go 传输仍可能进行协议层恢复，不能承诺 exactly-once。普通 Header 入口拒绝 `Idempotency-Key` 与 `X-Idempotency-Key`，只能通过对应的显式 CallOption 设置。非幂等方法还要求服务端去重契约、`AllowKeyedNonIdempotent` 和可回放正文。
- 在 `New` 时注册 `WithAuthenticator`、`WithSigner`、`WithObserver` 或 `WithAttemptMiddleware`。`WithCookieJar` 默认关闭，只能借入专用 HTTPS 同源 Jar；不要跨会话共用。可选的 [`resilience`](resilience) 包提供进程内限速、并发限制与熔断。
- `Multipart` 流式读取文件；`Download` 校验 200 后写入调用者的 writer，`DownloadFile` 先写同目录临时文件再原子发布（默认不覆盖）。`OpenSSE` 返回调用者关闭的流；`ReceiveSSE` 可按显式策略重连。下载断点续传、并行分段下载、HTTP/3 不属于本版。

普通请求、JSON／字节／文本响应和客户端生命周期属于首个稳定版的计划范围。流式传输、上传、下载、SSE、可插拔扩展、自定义 Transport、原生访问和熔断属于实验范围。 [HTTP Client 接口稳定性](../../docs/guides/httpclient.md#接口稳定性)

Forge 集成、应用侧 OAuth2 / OTel / Prometheus 接入方式与测试结果见 [实施说明](../../docs/toolkit/httpclient-implementation.md)，完整行为契约见 [API 设计](../../docs/toolkit/httpclient-api-design.md)。
