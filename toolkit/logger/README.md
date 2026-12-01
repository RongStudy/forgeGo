# Logger

`New(DefaultConfig())` creates JSON/stdout logging. Import native `zap` fields;
`With`/`Named` share resources and an atomic minimum level. Only the owner closes.
Levels are DEBUG < TRACE < INFO < WARN < ERROR < DPANIC < PANIC < FATAL;
events emit iff `event >= minimum`. `Lazy` constructs fields after filtering.
Fatal/Panic/DPanic (including Raw's default hooks) only log; callers own exit policy.
Do not replace Raw hooks with process-terminating hooks inside libraries.

Config supports console/json, stdout/stderr/file/both, caller, stack threshold,
timestamp layout/timezone, and file size MB/backups/age days/gzip/local time.
`WithOutput` accepts borrowed streams; these are not closed or synced by Logger.
Files are owned. Sync/Close flush them; Close is idempotent and never waits on
borrowed streams. `CloseContext` limits how long the caller waits for owned file
cleanup (used by Forge shutdown). A file operation the OS cannot interrupt may
still finish and close the file after that call returns a timeout. Call `Close`
again to wait for final cleanup. A borrowed stream's owner must unblock any
write already in progress. New logging after Close is a no-op; SetMinLevel
returns ErrClosed. Derived loggers must not Close the owner.

The internal RotatingWriter uses synchronous file operations. `app-{YmdH}.log`,
`app-{Ymd}.log`, and `app-{Ym}.log` rotate hourly, daily, and monthly respectively.
Calendar rotation happens on the first write in the new period. Plain filenames
use size rotation. Set `max_size_mb = 0` with a calendar template for time-only
rotation. Calendar filenames use UTC by default or machine-local time with
`local_time = true`. See the [logger guide](../../docs/guides/logger.md).
Rotation applies retention, then compresses retained backups through a temp file
and atomic rename before deleting the source. Calendar mode also runs this
maintenance on the first write after opening the writer. It has
no background goroutines and does not depend on Lumberjack. Rotation adds latency
to the triggering Write intentionally. Cleanup failures preserve the active append
and are returned by Close (or explicitly drained by its internal diagnostic API).
Oversized records are rejected. RotatingWriter Write after Close returns ErrClosed.
One active path and file identity have one owner per process, including aliases
of an active file. Multiprocess sharing is unsupported.

Known sensitive field keys are masked recursively, including object/typed map fields.
Circular references and excessively deep values are replaced with a safe placeholder.
Caller and stack settings apply through both the Toolkit methods and `Raw()`;
Zap namespaces retain their scope, including across `With` calls.
Free-form messages/errors must already be sanitized; no logger can infer all secrets
inside arbitrary strings. `InfoContext`, `DebugContext`, `TraceContext`, and
`LogContext` attach request_id/trace_id/span_id from the supplied Context.

Run `go test -race ./toolkit/logger/...` for all level combinations, native TRACE,
non-terminating hooks, rotation, retention, compression/failure recovery and concurrency.
