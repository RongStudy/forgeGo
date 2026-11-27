# Forge Toolkit — Full-Featured HTTP Client Research & Architecture Design

## 1. Project Background

You are working on a Go application framework named **Forge** and its independent infrastructure library named **Toolkit**.

Project technical baseline:

- Go 1.26.
- Gin.
- GORM.
- Redis.
- TOML configuration.
- Modular architecture.
- Explicit dependency injection.
- Module lifecycle management.

Architecture responsibilities:

- **Toolkit**: Provides reusable, independently usable infrastructure components.
- **Forge Framework**: Handles application assembly, Module registration, configuration integration, dependency management, and lifecycle orchestration.
- **Business Applications**: Import and use Toolkit and Forge through Go Modules.

The project does not need:

- CLI tools.
- Code generators.
- Automatic API SDK generation.
- Over-engineered request-construction DSLs.
- Unnecessary global singletons.

## 2. Main Objective

Design a comprehensive, production-ready HTTP Client component for Forge Toolkit.

This component will handle all common outbound HTTP communication requirements in business applications.

Typical use cases:

- REST API calls.
- Third-party services.
- Payment and order systems.
- AI model APIs.
- Internal microservices.
- File uploads and downloads.
- Webhooks.
- APIs requiring authentication, signatures, and custom protocols.
- Streaming responses and SSE.

### Core requirement

The HTTP Client must be sufficiently feature-complete that developers do not frequently need to implement common HTTP functionality themselves because Toolkit lacks it.

Do not deliberately reduce the feature scope just to minimize initial development effort.

At the same time, maintain a simple, idiomatic Go API.

**Required design principles:**

1. Comprehensive common functionality out of the box.
2. Simple and predictable public APIs.
3. Strong extensibility.
4. Explicit configuration.
5. Concurrency safety.
6. Resource lifecycle management.
7. Security by design.
8. Minimal unnecessary dependencies.
9. Compatibility with Go 1.26.
10. No unnecessary abstraction.

## 3. Mandatory Technical Comparison

Before designing the final architecture, compare the following three solutions in detail.

### 3.1 Go Standard Library: net/http

Official documentation:

https://pkg.go.dev/net/http

Research:

- `http.Client`.
- `http.Transport`.
- `http.RoundTripper`.
- `http.Request`.
- `http.Response`.
- `context.Context`.
- `httptrace`.
- HTTP/1.1 and HTTP/2.
- TLS and Proxy.
- Connection pooling.
- Redirect handling.
- Request body replay.
- Streaming.
- Multipart.
- Response body lifecycle.

Evaluate its strengths, limitations, and the amount of additional implementation required to achieve a full-featured HTTP Client.

### 3.2 Resty

Repository:

https://github.com/go-resty/resty

Documentation:

https://resty.dev/

Research the current stable versions and development versions separately.

Evaluate:

- Request construction.
- JSON serialization and deserialization.
- Query parameters and headers.
- Authentication.
- Retry.
- Middleware.
- Hooks.
- Multipart uploads.
- File downloads.
- Streaming.
- SSE.
- Proxy and TLS.
- Connection management.
- Logging.
- Error handling.
- Circuit breaker.
- Rate limiting.
- Custom Transport.
- Concurrency safety.
- Dependency footprint.
- API stability.
- Maintenance activity.

Pay special attention to the differences between Resty v2 and v3.

Do not assume that v3 release candidates are suitable as production dependencies.

### 3.3 Req

Repository:

https://github.com/imroc/req

Documentation:

https://req.cool/

Research the current v3 version and its implementation.

Evaluate:

- Request construction.
- JSON and other response decoding.
- Middleware.
- Authentication.
- Retry.
- Rate limiting.
- File uploads.
- File downloads.
- Parallel downloads.
- Streaming.
- SSE.
- HTTP/2.
- Proxy and TLS.
- Custom DNS.
- Custom Transport.
- Logging and debugging.
- Error handling.
- Concurrency safety.
- Dependency footprint.
- API stability.
- Maintenance activity.

Pay particular attention to implicit behavior, high-level abstractions, and whether its design is appropriate for an infrastructure component intended for long-term reuse.

### 3.4 Additional Candidate Libraries

You may investigate other mature Go HTTP Client libraries if they offer meaningful advantages.

Do not expand the comparison merely to increase the number of candidates.

### 3.5 Required Comparison Matrix

Create a detailed comparison table covering at least:

| Capability | net/http | Resty | Req |
|---|---|---|---|
| Basic HTTP methods | | | |
| JSON request/response | | | |
| Query and headers | | | |
| Multiple clients | | | |
| Connection pool | | | |
| Authentication | | | |
| Custom signing | | | |
| Retry and backoff | | | |
| Idempotency support | | | |
| Middleware and hooks | | | |
| Multipart upload | | | |
| Streaming upload | | | |
| File download | | | |
| Large file handling | | | |
| SSE | | | |
| Proxy and TLS | | | |
| Custom DNS | | | |
| HTTP/2 | | | |
| Error handling | | | |
| Logging and redaction | | | |
| OpenTelemetry integration | | | |
| Metrics | | | |
| Rate limiting | | | |
| Concurrency limiting | | | |
| Circuit breaker | | | |
| Custom Transport | | | |
| Custom functions | | | |
| Go 1.26 compatibility | | | |
| Dependency footprint | | | |
| API stability | | | |

Use the following classifications:

- Native: Directly supported.
- Built-in: Provided by the library.
- Extension: Requires middleware, hooks, or custom implementation.
- External: Requires another dependency.
- Unsupported: Not supported.

Do not mark a feature as supported merely because it is theoretically possible to implement.

Distinguish built-in functionality from functionality that requires custom code.

## 4. Architecture Selection

Evaluate three implementation strategies.

### Strategy A: Pure net/http

Build the complete component on the standard library.

Advantages:

- Maximum control.
- Minimal dependencies.
- Stable underlying APIs.
- Full control over public API.
- No dependency on third-party request abstractions.

Disadvantages:

- More implementation work.
- More responsibility for edge cases.
- Greater maintenance burden.
- Need to implement or integrate many common features.

### Strategy B: Resty as Internal Engine

Use Resty internally and provide a Toolkit-owned public API.

Advantages:

- Rich HTTP Client functionality.
- Less duplicated implementation.
- Mature request and response handling.
- Existing retry and middleware capabilities.

Disadvantages:

- Additional dependency.
- Potential API and version coupling.
- Need to evaluate v2 versus v3.
- Need to ensure the abstraction does not expose Resty-specific types.

### Strategy C: Req as Internal Engine

Use Req internally and provide a Toolkit-owned public API.

Evaluate its feature completeness, API design, extensibility, and long-term maintenance suitability.

### Strategy D: Hybrid Architecture

Evaluate a hybrid architecture using:

- `net/http` as the fundamental transport layer.
- A mature library for suitable high-level functionality.
- Toolkit-owned abstractions for stable public APIs.
- Optional adapters for advanced capabilities.

### Mandatory Final Recommendation

Choose one strategy and justify it.

Do not automatically choose the standard library merely because it is official.

Do not automatically choose Resty or Req merely because they have more built-in functionality.

The decision must consider:

1. Feature completeness.
2. Implementation cost.
3. Long-term maintenance cost.
4. API stability.
5. Extensibility.
6. Dependency footprint.
7. Performance.
8. Concurrency safety.
9. Go 1.26 compatibility.
10. Suitability for Forge Toolkit.

The final architecture must preserve access to the underlying standard HTTP primitives.

At minimum, provide an escape hatch for:

- `*http.Client`.
- `*http.Transport`.
- `http.RoundTripper`.
- `http.Request`.
- `http.Response`.

Avoid exposing third-party library types as mandatory public API types.

## 5. Functional Requirements

Research and design the following capabilities.

### 5.1 Basic HTTP Requests

Support:

- GET.
- POST.
- PUT.
- PATCH.
- DELETE.
- HEAD.
- OPTIONS.
- Custom HTTP methods.

Provide:

- BaseURL.
- Path parameters.
- Query parameters.
- Request headers.
- Default headers.
- Context propagation.
- Request timeout.
- JSON request and response.
- Form URL-encoded requests.
- Multipart requests.
- Plain text.
- Binary data.
- Raw `io.Reader`.
- Custom Content-Type.
- Custom request construction.

The public API should be idiomatic Go.

Do not create an overly complicated request DSL.

Evaluate both a fluent API and a conventional Go API.

### 5.2 Multiple Independent Clients

Support multiple independently configured Clients:

- Default.
- Payment.
- AI.
- Internal service.
- Third-party service.

Each Client must independently configure:

- BaseURL.
- Timeout.
- Transport.
- TLS.
- Proxy.
- Authentication.
- Default headers.
- Retry.
- Middleware.
- Logging.
- Response limits.
- Connection pool.
- Redirect policy.

Provide named Client registration and retrieval.

Avoid global mutable singleton dependence.

### 5.3 Connection and Transport Management

Support:

- MaxIdleConns.
- MaxIdleConnsPerHost.
- MaxConnsPerHost.
- IdleConnTimeout.
- TLSHandshakeTimeout.
- ResponseHeaderTimeout.
- ExpectContinueTimeout.
- Proxy.
- Custom DialContext.
- TLS configuration.
- Custom Root CA.
- Client certificates and mTLS.
- Custom Transport.
- Custom RoundTripper.
- HTTP/2.
- Connection reuse.

Do not create a Transport per request.

Provide explicit idle connection cleanup and lifecycle management.

### 5.4 Authentication and Signing

Support or provide extension points for:

- Bearer Token.
- Basic Auth.
- API Key.
- Custom authentication headers.
- Query API Key.
- OAuth 2.0 integration.
- Token refresh.
- HMAC signatures.
- Timestamp and nonce.
- Custom request signing.

Provide a clean custom authenticator mechanism.

Credentials must not be stored directly in ordinary TOML configuration.

### 5.5 Retry

Support:

- Maximum attempts.
- Exponential backoff.
- Initial interval.
- Maximum interval.
- Jitter.
- Retryable status codes.
- Retryable network errors.
- Retry-After.
- Per-client policy.
- Per-request override.
- Custom retry conditions.
- Custom retry delay function.
- Retry hooks.

Safety requirements:

- Do not blindly retry POST.
- Respect idempotency.
- Support idempotency keys.
- Ensure request bodies are replayable before retrying.
- Respect context cancellation and deadlines.
- Do not retry arbitrary application errors.
- Preserve original errors and attempt information.

### 5.6 Error Model

Distinguish:

- DNS errors.
- Connection errors.
- Timeout.
- TLS errors.
- Context cancellation.
- Request construction errors.
- Serialization errors.
- Response decoding errors.
- HTTP 4xx and 5xx.
- Response body read errors.
- Retry exhaustion.
- Authentication errors.

Provide:

- Status code.
- Response headers.
- Bounded response body.
- Original error.
- Request metadata.
- Retry count.
- Error category.

Support `errors.Is` and `errors.As`.

### 5.7 Response Handling

Support:

- JSON.
- Text.
- Binary.
- Raw response.
- Custom decoder.
- Empty response.
- HEAD.
- 204 No Content.
- Streaming.
- Large responses.
- Configurable maximum response size.

Document response body ownership and closing rules.

Prevent unbounded response reads.

Do not silently truncate responses.

### 5.8 File Upload

Support:

- Multipart.
- Single file.
- Multiple files.
- Additional form fields.
- Custom filename.
- MIME type.
- Streaming.
- `io.Reader`.
- Progress callback.
- Context cancellation.

Large files must not need to be loaded entirely into memory.

### 5.9 File Download

Support:

- Download to local file.
- Download to `io.Writer`.
- Streaming.
- Large files.
- Progress callbacks.
- Context cancellation.
- Response size limits.
- Content-Disposition filename handling.
- Temporary file and atomic rename.
- Optional resume / Range requests.

### 5.10 Middleware and Hooks

Provide a clear extension pipeline.

Consider:

- Before request.
- Before execution.
- After response.
- On error.
- Around execution.
- Before retry.
- After retry.
- Before decoding.

Support authentication, signing, logging, metrics, tracing, header injection, request transformation, response validation, and custom error conversion.

Define middleware execution order.

Support global, Client-level, and request-level registration where justified.

### 5.11 Logging

Integrate with Forge Logger.

Support:

- Request logging.
- Response logging.
- Duration.
- Method.
- URL.
- Status.
- Retry count.
- Error information.
- Trace ID.

Provide configurable redaction for:

- Authorization.
- Proxy-Authorization.
- Cookie.
- Set-Cookie.
- API Keys.
- Secret query parameters.
- Sensitive JSON fields.

Body logging should be disabled by default.

Logging must not consume or corrupt request or response bodies.

### 5.12 Observability

Provide optional integration points for:

- OpenTelemetry.
- Distributed tracing.
- Metrics.
- Prometheus adapters.
- Request duration.
- Request counts.
- Status distribution.
- Retry counts.
- Network errors.

Do not force every Toolkit user to install or initialize these dependencies.

### 5.13 Proxy and TLS

Support:

- HTTP proxy.
- HTTPS proxy.
- SOCKS5 where justified.
- Custom TLS configuration.
- Root CA.
- mTLS.
- ServerName override.
- Redirect policy.
- Custom DNS resolver.
- Custom DialContext.
- HTTP/2.

Prevent sensitive credentials from being unintentionally forwarded to unrelated redirect destinations.

### 5.14 Rate Limiting and Concurrency

Evaluate:

- Per-client rate limits.
- Per-host rate limits.
- Concurrency limits.
- Request throttling.
- Token bucket.
- Custom rate limiter.

Decide what belongs in the core Client and what should be an optional middleware or adapter.

### 5.15 Circuit Breaker

Evaluate:

- Closed / Open / Half-Open.
- Failure thresholds.
- Recovery timeout.
- Per-client isolation.
- Custom failure classification.
- State change hooks.

Choose whether it belongs in the core, optional middleware, or a separate Toolkit component.

### 5.16 SSE and Streaming

Investigate and design support for:

- Server-Sent Events.
- Long-lived HTTP responses.
- Streaming request bodies.
- Streaming response bodies.
- Context cancellation.
- Reconnection where appropriate.
- Custom event parsing.
- Heartbeat handling.

Do not force SSE support into the ordinary JSON request API.

## 6. Custom Function and Extension Mechanism

This is a mandatory architectural requirement.

Business developers must be able to register their own functions and implementations without modifying Toolkit source code.

Consider:

- Interfaces.
- Function types.
- Middleware.
- Hooks.
- Functional options.
- Custom RoundTripper.
- Custom Transport.
- Custom Authenticator.
- Custom Signer.
- Custom RetryPolicy.
- Custom Decoder.
- Custom ErrorMapper.
- Custom Logger redaction.
- Custom rate limiter.
- Custom circuit breaker.
- Upload/download callbacks.

Provide practical examples of registration and invocation.

Illustrative example:

```go
client := httpclient.New(
    httpclient.WithBaseURL("https://api.example.com"),
    httpclient.WithAuthenticator(customAuthenticator),
    httpclient.WithRequestHook(customRequestHook),
    httpclient.WithResponseHook(customResponseHook),
    httpclient.WithRetryPolicy(customRetryPolicy),
    httpclient.WithTransport(customTransport),
)
```

The actual API must be researched and designed.

Requirements:

- Type-safe where practical.
- Explicit registration.
- No global mutable state.
- Concurrency-safe.
- Easy to test.
- No generic plugin framework without a clear need.

## 7. Configuration

Support both programmatic configuration and Forge TOML configuration.

Illustrative configuration:

```toml
[httpclient]
enabled = true

[httpclient.default]
timeout = "10s"
max_idle_conns = 100
max_idle_conns_per_host = 10
max_conns_per_host = 50
idle_conn_timeout = "90s"
tls_handshake_timeout = "5s"
response_header_timeout = "10s"
max_response_body_size = 10485760

[httpclient.retry]
enabled = false
max_attempts = 3
initial_interval = "200ms"
max_interval = "2s"
multiplier = 2.0
jitter = true

[httpclient.logging]
enabled = true
log_request = true
log_response = true
log_body = false
redact_sensitive_headers = true

[httpclient.services.payment]
base_url = "https://payment.example.com"
timeout = "5s"

[httpclient.services.ai]
base_url = "https://api.example.com"
timeout = "60s"
```

This is illustrative, not a final schema.

Review existing Forge configuration conventions.

Do not put secrets in TOML.

Validate configuration before initialization.

Explain hot-reload limitations, especially when Transport recreation is required.

## 8. Forge Integration

Separate the core Toolkit component from the Forge adapter.

Suggested structure:

```text
toolkit/
  httpclient/
    client.go
    config.go
    options.go
    request.go
    response.go
    errors.go
    transport.go
    auth.go
    retry.go
    middleware.go
    upload.go
    download.go
    hooks.go
    interfaces.go
    sse.go
    internal/

modules/
  httpclient/
    module.go
    provider.go
    config.go
    lifecycle.go
```

Follow the actual repository structure rather than blindly adopting this example.

### Toolkit

- Independent of Forge.
- Usable without Forge.
- Owns the core HTTP Client APIs.
- Supports programmatic configuration.
- Provides extension points.
- Does not depend on Forge lifecycle.

### Forge Module

- Reads TOML.
- Validates configuration.
- Creates default and named Clients.
- Registers dependencies.
- Integrates with logging and observability.
- Manages initialization and shutdown.
- Closes idle connections.

### Business Layer

Business Services receive required Clients through explicit dependency injection.

Avoid global mutable clients.

## 9. Security

Security must be included in the initial design.

Investigate:

- SSRF.
- URL validation.
- DNS rebinding.
- Private IP and loopback restrictions.
- Redirect destination validation.
- Credential forwarding.
- TLS verification.
- Secret redaction.
- Response size limits.
- Request size limits.
- Timeout enforcement.
- Context cancellation.
- Decompression limits.
- Malformed responses.
- Multipart validation.

Do not block private-network requests unconditionally because internal service communication is a legitimate use case.

Provide configurable policies.

Clearly distinguish general HTTP Client security from SSRF protection for untrusted user-provided URLs.

Do not claim URL validation alone completely prevents SSRF.

## 10. Concurrency and Resource Management

Define:

- Client concurrency safety.
- Transport reuse.
- Request state isolation.
- Middleware safety.
- Hook safety.
- Authenticator safety.
- Retry state isolation.
- Response body ownership.
- Goroutine lifecycle.
- Idle connection cleanup.
- Shutdown behavior.

Avoid unbounded Goroutines, unbounded body reads, global mutable configuration, and hidden background workers.

Every long-lived Goroutine must have an explicit shutdown mechanism.

## 11. Testing Requirements

Design a complete test matrix.

Include:

- Unit tests.
- `httptest.Server`.
- TLS tests.
- Proxy tests.
- Authentication tests.
- Retry tests.
- Context cancellation.
- Timeout.
- Concurrent requests.
- Middleware ordering.
- Upload.
- Download.
- Streaming.
- SSE.
- Large responses.
- Response body cleanup.
- Redirect security.
- Error classification.
- Configuration validation.
- Module lifecycle.
- Race testing.
- Fuzz testing.
- Benchmarks.
- Resource leak testing.

Do not write tests during the research phase.

## 12. Go 1.26 Requirements

- Minimum Go version: 1.26.0.
- Development and CI baseline: Go 1.26.11.
- Do not use Go 1.27+ APIs or language features.
- Do not silently raise the project's Go requirement through dependencies.
- Evaluate relevant Go 1.26 features without adopting them merely for novelty.

Respect the existing repository's module structure.

Do not modify go.mod or go.sum during research.

## 13. Required Research Report

Create:

`docs/toolkit/httpclient-research.md`

The report must include:

### A. Existing Repository Analysis

Inspect Forge and Toolkit and identify reusable components and integration points.

### B. Library Comparison

Compare net/http, Resty, Req, and any justified additional candidates.

Include:

- Feature matrix.
- Version status.
- Go compatibility.
- Dependencies.
- Maintenance.
- API stability.
- Strengths and weaknesses.

### C. Architecture Strategy Comparison

Compare pure net/http, Resty internal engine, Req internal engine, and hybrid architecture.

Explain implementation and maintenance costs.

### D. Final Technical Recommendation

Choose one architecture and justify it.

### E. Complete Feature Matrix

Classify features:

- P0: Essential for a production-ready first release.
- P1: Important capabilities to include in the initial complete component.
- P2: Advanced optional capabilities.
- Deferred: Explicitly outside the current scope.

Do not classify common functionality as Deferred merely to reduce implementation effort.

### F. Public API Proposal

Provide concrete candidate Go signatures and examples for:

- Client creation.
- Client configuration.
- Named clients.
- GET and POST JSON.
- Authentication.
- Retry.
- Middleware.
- Custom hooks.
- Custom transport.
- File upload.
- File download.
- Streaming.
- SSE.
- Error handling.

Clearly mark proposed APIs as unimplemented.

### G. Configuration Proposal

Provide a complete TOML proposal and explain the fields.

### H. Forge Integration

Explain registration, injection, configuration, lifecycle, and shutdown.

### I. Extension Design

Explain custom functions, interfaces, hooks, middleware, and adapters.

### J. Security Analysis

List risks and recommended default policies.

### K. Concurrency and Resource Management

Explain thread safety, Transport reuse, response body ownership, and cleanup.

### L. Testing Strategy

Provide the test matrix and acceptance criteria.

### M. Implementation Roadmap

Divide implementation into stages, each with:

- Scope.
- Dependencies.
- Deliverables.
- Acceptance criteria.
- Risks.

### N. Final Conclusion

Answer explicitly:

1. Which underlying library should be used?
2. Why is it preferable to the alternatives?
3. Which capabilities should be built in?
4. Which capabilities should use optional middleware?
5. Which capabilities should be separate adapters?
6. How can users register custom functions?
7. Does the design meet the full-featured requirement?
8. What limitations remain?

## 14. Mandatory Approval Gate

The task must stop after Phase 1 research.

Do not:

- Implement Go source code.
- Create production code files.
- Create tests.
- Create benchmarks.
- Create fuzz tests.
- Modify go.mod.
- Modify go.sum.
- Install dependencies.
- Begin implementation automatically.

Only create the research report.

After completing the report, wait for explicit user approval.

Requests to explain, discuss, revise, or clarify the report do not constitute implementation approval.

Only a clear instruction from the user authorizes proceeding to Phase 2.

The final response must include:

1. Research summary.
2. Report location.
3. Recommended architecture.
4. Main technical decisions.
5. Unresolved questions.
6. Files changed.
7. Confirmation that no implementation occurred.

Use this exact status block:

```text
Research phase: Completed
Implementation: Not started
Production Go source: Unchanged
Tests / Benchmarks / Fuzz tests: Not created
go.mod / go.sum: Unchanged
Third-party dependencies: Not added
Awaiting user approval: Yes
Current stopping point: Phase 1 completed; Phase 2 has not started.
```

**Do not proceed beyond Phase 1 without explicit user approval.**
