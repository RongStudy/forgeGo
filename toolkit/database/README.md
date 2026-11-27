# Database

Start with DefaultConfig (disabled), set Enabled/DSN, then `Open(ctx,cfg)`.
Disabled returns ErrDisabled without creating a pool. MySQL only; DSN credentials
should come from explicit environment mappings. Validation opens no connections.
Native GORM and sql.DB are exposed; lifetime belongs to Database/App, not handlers.
No automatic migration, schema discovery, SQL logging, or parameter logging occurs.
Ping uses caller context plus connect_timeout; Close is idempotent. Raw GORM I/O
must receive caller context via WithContext. Native operation errors can contain
values and must be sanitized before logging/HTTP responses. Configuration and
wrapper errors redact DSN/password; explicitly unwrapped causes are sensitive.

Unit tests use database/sql's driver boundary, including startup failure cleanup.
Set FORGE_TEST_MYSQL_DSN for SELECT/transaction/Ping/Close against real MySQL.
The environment variable is never printed. CI supplies an isolated MySQL service.
