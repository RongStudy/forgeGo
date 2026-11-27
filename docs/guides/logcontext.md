# 请求与追踪关联

[返回使用指南](README.md)

`toolkit/logcontext` 提供 `IDs{Request, Trace, Span}`、`WithIDs` 和 `From`。它把这三个字符串放进新的 Go Context。Gin 在请求中间件里填入 `Request` 并保留已有的 `Trace` 和 `Span`。日志使用同一 Context 添加非空字段。

```go
package tracing

import (
	"context"

	"github.com/RongStudy/forgeGo/toolkit/logcontext"
)

func AttachTrace(ctx context.Context, traceID, spanID string) context.Context {
	ids := logcontext.From(ctx)
	ids.Trace = traceID
	ids.Span = spanID
	return logcontext.WithIDs(ctx, ids)
}
```

`WithIDs` 整体替换 IDs。只修改其中一个字段时，先 `From` 读取值再更新。未设置的 Context 返回零值。`toolkit/logger.WithIDs(ctx, request, trace, span)` 是便捷入口，`Logger.WithContext(ctx)` 生成带非空 `request_id`、`trace_id`、`span_id` 的 logger。也可直接把 Context 给 `app.Log`。

服务间传播协议由业务或追踪 SDK 实现。出站 HTTP 用同一个 Context 保留取消和关联字段，如需在网络上传递 ID，可在服务专属请求选项或受控的发送前 hook 中注入已选定的 header。接入可信代理后才开启对上游 `X-Request-ID` 的信任。链接中列出了可信来源规则与出站扩展点。[Gin 配置](gin.md#配置-servertoml) · [出站 HTTP](httpclient.md)
