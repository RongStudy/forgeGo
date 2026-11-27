# 排障与升级

| 现象 | 排查 |
|---|---|
| 环境未指定 / 环境不合法 | 设置 `FORGE_ENV=production` 等合法值；不要让空变量覆盖显式值。 |
| 文件/字段未知 | 文件名与 Section 一致，例如 `database.toml` 的 `[database]`，检查错误的来源和键路径。 |
| 模块未注册/禁用 | 同时检查 import、`WithModules` 和 `enabled`；未注册模块不能配置连接细节。 |
| `server.mode` 不匹配 | 启动前用 `GIN_MODE=release` 或 `gin.SetMode`；单个进程不可用不同模式运行多个 App。 |
| 监听端口占用 | 更改 `server.addr` / `FORGE_SERVER_ADDR`，Init/Start 失败后 App 是单次使用终态，重建实例。 |
| readiness 为 false | 分开检查服务和必要依赖，核对 DSN、Redis 地址、DNS、认证/网络；不要打印配置原值。 |
| 生产拒绝热加载 | 去掉生产 `app.config_watch`。开发重新编译 `-tags=dev` 并调用 `dev.Enable`。 |
| TOML 修改未生效 | 本地文件系统优先；检查目标范围、权限、防抖、文件解析和静态字段提示。失败会保留上一版。 |
| 日志轮转延迟 | gzip 和保留策略同步执行；可关闭压缩或改用容器 stdout + 外部日志收集。 |
| 日志关闭返回维护错误 | 检查目录可写、可用磁盘空间和备份冲突；压缩失败保留原文件，避免多进程写同一路径。 |
| 停机超时 | 模块回调必须响应 Context；普通 HTTP 请求超时会强制关连接，hijacked 连接由与排空并行运行的业务 hook 关闭。若日志文件的系统调用仍未返回，Logger 在停机期限到达时返回超时，已开始的文件清理可能稍后完成；借用的输出流由其所有者负责解除阻塞。 |

配置根目录本身、base/环境子目录和配置文件拒绝符号链接。Kubernetes 的符号链接式 ConfigMap 需要以普通文件复制到
配置目录，或根据业务部署策略挂载普通文件。外部轮转程序不应同时修改 Toolkit 所拥有的日志文件。

## 升级顺序

1. 先阅读依赖发布说明、安全公告和许可证，确认固定版本支持 Go 1.26.0。
2. 显式输入版本升级，检查 `go.mod` 仍声明 `go 1.26.0`、`toolchain go1.26.11`。
3. 运行 `make check`、`go mod verify`、`make integration` 与生产应用 smoke。
4. 检查 `go list -deps` 和构建审计，不允许 fsnotify 进入生产图，不为仅 Web 应用引入 DB/Redis。
5. 先在 test 环境验证实际配置、回滚与兼容性。数据库迁移由业务的独立部署流程负责。
6. 生产以无 `dev` tag 构建，只复制应用和必要配置，不复制 Air、开发目录或临时文件。

发布前确认 Go Module 路径仍为 `github.com/RongStudy/forgeGo`，随分发产物保留项目的 [MIT 许可证](../LICENSE) 和适用的第三方许可证通知，并运行远端 CI。
