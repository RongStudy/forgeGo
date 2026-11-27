# Redis

DefaultConfig is disabled. Set Enabled/Addr and optional authentication, then
`Open(ctx,cfg)`. Disabled returns ErrDisabled without creating a native client.
Only single-node Redis is implemented. Raw exposes go-redis UniversalClient with
no key prefix or duplicated command API. The wrapper/App owns Close.
Timeouts, pool bounds, finite retries and startup Ping are explicit. MaxRetries=0
means no retries. Ping is bounded by caller context and connect_timeout.
Close is idempotent; it cancels and waits for owned network dials (including
idle-connection prewarming) and closes the native pool. Do not close Raw yourself.
Password diagnostics and wrapper errors are redacted; raw command errors must be
sanitized by callers. Tests use miniredis and optionally a real server when
FORGE_TEST_REDIS_ADDR is set. No production credentials or fixed test ports.
