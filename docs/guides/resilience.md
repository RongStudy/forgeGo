# HTTP 限速与熔断

[返回使用指南](README.md)

`toolkit/httpclient/resilience` 提供进程内的限速、并发门控和熔断，三个能力可以单独使用。通过 `httpclient.WithAttemptMiddleware` 安装到独立客户端。Forge 使用 `httpmodule.WithClientOptions(name, option)` 将同一选项配置给命名服务。

这些接口在 `v1.0.0` 属实验范围，计划自包含这些变更的后续版本起纳入稳定兼容承诺。 [HTTP Client 接口稳定性](httpclient.md#接口稳定性)

```go
package downstream

import (
	"time"
	"github.com/RongStudy/forgeGo/toolkit/httpclient"
	"github.com/RongStudy/forgeGo/toolkit/httpclient/resilience"
)

func Guard() (httpclient.Option, error) {
	limit, err := resilience.NewConcurrencyGate(resilience.ConcurrencyConfig{
		Limit: 16, MaxWaiters: 32, WaitLimit: 200 * time.Millisecond,
	})
	if err != nil {
		return httpclient.Option{}, err
	}
	breaker, err := resilience.NewBreaker(resilience.BreakerConfig{
		ConsecutiveFailures: 5, OpenFor: 10 * time.Second, HalfOpenMax: 1,
	})
	if err != nil {
		return httpclient.Option{}, err
	}
	return httpclient.WithAttemptMiddleware(resilience.WithBreaker(breaker), resilience.WithGate(limit)), nil
}
```

每个下游在组合根调用一次 `Guard`，按服务隔离故障窗口和并发配额。`WithAttemptMiddleware` 按注册先后进入中间件。重试会重新经过中间件，占用新的尝试预算。

## 按负载选择策略

| 入口 | 计数对象 | 参数 |
|---|---|---|
| `NewTokenBucket` + `WithGate` | 对一定时段内发送的尝试限速 | `Rate` 为每秒令牌数，`Burst` 控制突发容量 |
| `NewConcurrencyGate` + `WithGate` | 在途尝试数，含已收到响应头但尚未消费完的响应体 | `Limit` 为并发容量，`WaitLimit` 和 `MaxWaiters` 控制排队 |
| `NewBreaker` + `WithBreaker` | 下游尝试的结果 | `ConsecutiveFailures` 或 `WindowSize`、`MinSamples`、`FailureRatio` 二选一，`OpenFor` 和 `HalfOpenMax` 控制恢复探测 |

两种 Gate 默认按 Client 共享容量。可切换到 `ScopeHostname` 或 `ScopeOrigin`。按地址建状态时还须提供正数 `MaxKeys` 与 `IdleTTL`。Gate 满载、超过排队预算或无法接纳新键时用 `errors.Is(err, resilience.ErrAdmissionRejected)` 分类。并发许可在响应体读完、关闭或 Context 结束时释放。处理 `Do` 和 `Stream` 时及时关闭响应体，长流也会占用配额。

## 观察熔断行为

熔断器从 `closed` 开始，达到失败阈值后进入 `open`，之后的尝试会收到 `ErrCircuitOpen`，包括同一调用的下一次应用层重试。达到 `OpenFor` 后进入 `half_open` 并允许有限并发探测。每次 Toolkit 尝试在响应头阶段判断结果，默认将下游传输错误（含下游超时）和 HTTP `5xx` 计为失败。调用方取消或超时、门控拒绝和策略类错误会被排除。需要业务判定时提供 `IsFailure`，用 `State()` 或 `OnChange` 观察状态。状态通知在锁外执行，回调需支持并发，并发通知可能乱序到达。

例如阈值允许重试时，`503 → 503 → 200` 产生两个失败样本和一个成功样本。Go Transport 在一次尝试内部执行的恢复不单独采样。之后的响应体读取、JSON 解码和 `AfterHeaders` 回调也不影响该样本。面向多个副本的限额和故障控制由部署架构另行处理。验证可运行 `go test -race ./toolkit/httpclient/resilience`。[出站 HTTP 调用所有权](httpclient.md#请求类型和响应所有权)
