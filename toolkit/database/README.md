# Database Toolkit

`toolkit/database` 管理一个 `*sql.DB` 的连接池配置、启动 Ping、探活和关闭，**不导入任何数据库驱动或 ORM**。调用方显式提供 `database.OpenFunc`，可以用 `sql.Open`、`sql.OpenDB` 或驱动自己的构造函数。没有数据库时不需要导入这个包。

```go
// 导入 github.com/RongStudy/forgeGo/toolkit/database 以及
// github.com/RongStudy/forgeGo/toolkit/database/mysql。
cfg := database.DefaultConfig()
cfg.Enabled = true
cfg.DSN = os.Getenv("FORGE_DATABASE_DSN")
db, err := database.Open(ctx, cfg, mysql.OpenPool) // MySQL 只在这里显式选中
if err != nil {
    return err
}
defer db.Close()
pool, err := db.SQLDB()
if err != nil {
    return err
}
var value int
return pool.QueryRowContext(ctx, "SELECT 1").Scan(&value)
```

- `Enabled=false` 返回 `ErrDisabled`，不会调用 opener。通用配置只校验连接池范围和时长；DSN 可以为空，由 opener 判断是否需要以及使用什么格式。
- opener 应为每次初始化创建一个独占的新池；返回的非空 `*sql.DB`（包括同时返回错误时）由 Toolkit 负责关闭。不要复用其他应用或组件持有的资源。
- `connect_timeout` 限制初始化 opener 和可选启动 Ping 的总时间，也限制每次健康 Ping；opener 必须遵守传入的 context。实际物理连接的拨号和读写参数由驱动决定。可选 MySQL opener 把该值用作默认拨号超时，尊重显式 DSN `timeout`，不会覆盖 `readTimeout` 或 `writeTimeout`。业务查询使用自己的 context。
- `Close` 幂等。`CloseContext(ctx)` 在 Context 取消时结束等待，底层驱动可继续完成原有关闭操作。再次调用 `Close()` 可取得最终结果。启动关闭后，`Ping` 和 `SQLDB` 返回 `ErrClosed`。初始化和健康错误默认脱敏，不自动运行迁移；显式解包原始错误时不要把它输出到日志。

在 Forge 中使用见 [快速开始](../../docs/QUICKSTART.md#选择数据库)，纯 SQL 和 GORM 接入均可选。真实 SQLite 测试不依赖外部服务；`make integration` 还使用隔离容器验证 MySQL 和 Redis。
