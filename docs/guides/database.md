# 数据库模块

[返回使用指南](README.md)

默认的纯 SQL 和 GORM 模块共用 `[database]` 配置段与 `database` 模块名。一个 App 可在默认连接之外注册多个命名连接，也可以只使用命名连接。驱动、DSN 解释和 GORM 方言由 Go 代码决定。非 `database/sql` 客户端可以用业务自定义模块接入。[编写业务模块](app.md#编写业务模块)

## 纯 SQL

`forge/modules/database.New(opener)` 接收 `toolkit/database.OpenFunc`，返回由 App 管理的模块。以下代码通过 MySQL opener 演示纯 SQL 路径，业务只使用 `database/sql`。

```go
package storage

import (
	"context"

	"github.com/RongStudy/forgeGo/forge"
	sqlmodule "github.com/RongStudy/forgeGo/forge/modules/database"
	mysqlpool "github.com/RongStudy/forgeGo/toolkit/database/mysql"
)

func Module() *sqlmodule.Module {
	return sqlmodule.New(mysqlpool.OpenPool)
}

func Check(ctx context.Context, app *forge.App) (int, error) {
	pool, err := sqlmodule.Get(app)
	if err != nil {
		return 0, err
	}
	var value int
	err = pool.QueryRowContext(ctx, "SELECT 1").Scan(&value)
	return value, err
}
```

接其他驱动时，提供 `func(context.Context, database.Config) (*sql.DB, error)`，在其中使用 `sql.Open`、`sql.OpenDB` 或实际驱动的构造函数。opener 接受初始化 Context，需遵守其取消与 deadline。每次初始化返回独占的池。返回的池即使和错误一起出现，Toolkit 也会接管并关闭。

取到池后可直接用 `QueryContext`、`ExecContext`、`BeginTx`。关闭 `Rows`、提交或回滚事务由业务负责，关闭池由 App 负责。SQL 与占位符遵循所选驱动，例如 MySQL 用 `?`，pgx 的原生参数使用 `$1`。

## GORM

注册 `forge/modules/gorm.New(opener, dialect)`，其中 `dialect` 是 `func(context.Context, *sql.DB) gorm.Dialector`。方言必须绑定传入的池，例如通过方言的 `Conn` 选项。业务代码用 `gormmodule.Get(app)` 取 `*gorm.DB`，并用 `db.WithContext(ctx)` 执行查询和事务。需要原生池可用 `gormmodule.SQLDB(app)`，或用 SQL 适配器的 `Get` 访问相同的池。

`gormmodule.New` 的接线可见仓库的 SQLite 示例。示例启动一个嵌入式内存库。`max_open_conns = 1` 和 `max_idle_conns = 1` 让池保留同一物理连接，避免 `:memory:` 在不同连接上对应不同数据。示例测试从 GORM 提交事务，再用原生池查询同一份数据。[SQLite main](../../examples/web-sqlite/cmd/server/main.go) · [SQLite 配置](../../examples/web-sqlite/configs/base/database.toml) · [事务测试](../../examples/web-sqlite/cmd/server/main_test.go)

- 模块本身会关闭 GORM 的自动 Ping，启动探活由连接池统一控制。方言若在初始化时执行 I/O，应负责响应启动预算。
- 错误 `ErrMissingDialector` 表示没有配置方言，`ErrPoolMismatch` 表示方言连接与该模块管理的池不匹配。
- 迁移由业务在发布流程中显式执行。Forge 启动时只初始化连接资源。

## MySQL

使用 GORM 时可直接把 `forge/modules/gorm/mysql.New()` 加入 `forge.WithModules`，用 `forge/modules/gorm.Get` 访问。纯 SQL 时使用 `toolkit/database/mysql.OpenPool`。内置 GORM/MySQL 适配器在配置加载阶段校验 DSN。纯 SQL 的通用模块在启动调用 opener 时校验 MySQL DSN。

```toml
[database]
enabled = true
max_open_conns = 30
max_idle_conns = 10
connect_timeout = "5s"
ping_on_start = true
health_required = true
```

真实 DSN 用 `FORGE_DATABASE_DSN` 从部署平台或本地密钥源注入。MySQL DSN 可用 `user@tcp(127.0.0.1:3306)/app?parseTime=true` 理解格式。MySQL opener 尊重 DSN 显式拨号 `timeout`，否则使用 `connect_timeout`。业务查询 deadline 与 DSN `readTimeout`、`writeTimeout` 分别配置。

旧版调用 `forge/modules/gorm.New()` 的项目，改为从 `forge/modules/gorm/mysql` 调用 `mysql.New()`。同时从配置和程序覆盖中移除旧 `driver = "mysql"`。`gorm.Get`、`gorm.SQLDB` 及环境变量沿用。[旧版 Toolkit 迁移](../QUICKSTART.md#选择数据库)

## 同一 App 使用多个连接

在 `forge.WithModules` 中注册 `sqlmodule.NewNamed("reports", opener)`、`gormmodule.NewNamed("reports", opener, dialect)` 或 `mysql.NewNamed("reports")`。每个名字选一种适配器。名字由小写字母、数字和下划线组成，`reports` 对应模块名 `database_reports`。业务在初始化时通过 `sqlmodule.GetNamed(app, "reports")` 或 `gormmodule.GetNamed(app, "reports")` 获取资源。GORM 的原生池也可通过 `gormmodule.NamedSQLDB(app, "reports")` 获取。

将这段配置保存为 `configs/base/database_reports.toml`。该段使用和默认连接相同的池参数，由 `FORGE_DATABASE_REPORTS_DSN` 和 `FORGE_DATABASE_REPORTS_MAX_OPEN_CONNS` 分别覆盖 DSN 与最大连接数。

```toml
[database_reports]
enabled = true
max_open_conns = 12
max_idle_conns = 4
health_required = false
```

每个连接独立初始化、探活和关闭。命名模块与默认连接一样，必须显式启用。需要在 Gin 路由初始化时使用该连接，可用 `ginmodule.WithDependencies(reports.Name())` 声明依赖，让数据库先初始化并在 HTTP 排空后再关闭。`health_required = false` 只影响 readiness，启动 Ping 失败仍会触发回滚。[命名 SQL 和 GORM 的 HTTP 测试](../../examples/web-sqlite/cmd/server/named_test.go)

## 配置与生命周期

| `[database]` 字段 | 默认值 | 行为 |
|---|---|---|
| `enabled` | `false` | 禁用时跳过 opener |
| `dsn` | 空 | 由 opener 决定格式与必填性。支持 `FORGE_DATABASE_DSN` |
| `max_open_conns` / `max_idle_conns` | `100` / `10` | 最大连接数必须为正，空闲数介于 0 和最大连接数之间。`FORGE_DATABASE_MAX_OPEN_CONNS` 可覆盖前者 |
| `conn_max_lifetime` / `conn_max_idle_time` | `1h` / `10m` | 连接生命周期与空闲寿命，`0s` 关闭对应的时限 |
| `connect_timeout` | `5s` | Toolkit 的 opener 与启动 Ping 共用预算。每次健康 Ping 使用该预算与调用方 deadline 的较早值。GORM 方言绑定另有初始化预算 |
| `ping_on_start` | `true` | 启动时探活，失败关闭池并返回启动错误。设为 `false` 后运行态探针仍会调用 Ping |
| `health_required` | `true` | Forge 专用。探针失败是否影响应用 readiness |

连接配置和池参数当前需要重启。用 `app.Readiness(ctx)` 查看组件探针。DSN 只用于建立连接，排障时使用脱敏快照和错误分类。驱动命令的原始错误由业务按场景处理。

## 独立使用

在非 Forge 应用中，用 `database.DefaultConfig()` 创建配置，启用后调用 `database.Open(ctx, cfg, opener)`。使用 `db.SQLDB()` 取原生池，`db.Ping(ctx)` 检查后端，最后由拥有者调用 `db.Close()`。关闭后 Toolkit 的 `Ping`、`SQLDB` 返回 `ErrClosed`，重复 `Close` 安全。[独立 Toolkit 示例](../../toolkit/database/README.md)

| 现象 | 检查 |
|---|---|
| `database.driver` 未知 | 驱动在 Go 装配中选择，清理旧配置 |
| 配置 `dsn` 后 `New` 提示未注册 | 显式注册一个数据库模块，或移除启用的数据库配置 |
| 日志只有 `ping database` 脱敏错误 | 检查网络、凭据、库名、池上限和健康截止时间 |
| 降低 `max_open_conns` 后配置报错 | 同时调整 `max_idle_conns` 以保持合法范围 |
| SQLite 报 `no such table` | 检查建表和查询是否使用同一个内存数据库物理连接 |

```sh
go test ./toolkit/database/... ./forge/modules/database ./forge/modules/gorm/... ./examples/web-sqlite/cmd/server
make integration
```
