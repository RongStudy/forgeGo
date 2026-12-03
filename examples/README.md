# 示例与部署

首次使用推荐 **web-only**。它有业务路由、TOML 配置、Logger 和健康探针，可直接复制到独立 Go Module。`minimal` 适合只想了解 App 与 Logger 装配的读者。 [可复制的入门步骤](../README.md#首次运行-http-应用)

在仓库根目录运行以下业务应用示例，开发工具链使用 Go 1.26.11。

| 示例 | 命令 |
|---|---|
| minimal（只注册 Logger） | `FORGE_ENV=production go run ./examples/minimal/cmd/server -config examples/configs` |
| web-only | `cd examples/web-only` 后 `make run` |
| external-server | `GIN_MODE=release FORGE_ENV=production go run ./examples/external-server/cmd/server -config examples/web-only/configs` |
| web+MySQL | 设置 `FORGE_DATABASE_DSN` 后 `FORGE_ENV=production go run ./examples/web-mysql/cmd/server -config examples/web-mysql/configs` |
| web+SQLite | `FORGE_ENV=production go run ./examples/web-sqlite/cmd/server -config examples/web-sqlite/configs` |
| web+Redis | 设置 `FORGE_REDIS_ADDR` 后 `FORGE_ENV=production go run ./examples/web-redis/cmd/server -config examples/web-redis/configs` |
| full | 设置上面两个连接变量后 `FORGE_ENV=production go run ./examples/full/cmd/server -config examples/full/configs` |

样例 Web 默认 `127.0.0.1:8080`；可通过 `FORGE_SERVER_ADDR` 改变。临时测试服务用
`make integration` 自动创建，不向生产环境连接。各样例不运行 migration。
SQLite 只在该示例里显式导入，通过嵌入式引擎使用内存数据库，无需服务容器或 CGO；其二进制不链接 MySQL。

自行托管 HTTP Server 时，`external-server` 示例展示如何在关闭 Forge App 前排空普通请求并等候升级连接退出。[外部 Server 关停说明](../docs/guides/gin.md#外部-http-server)

## 路由和 Controller

Web 模板的 `cmd/server/bootstrap.go` 装配 Logger、Gin 和业务路由，供启动、配置预检和功能测试共用。`main.go` 处理启动与预检入口，`router.go` 集中维护 HTTP 方法、路径和 Controller 绑定，`controller.go` 负责读取参数、调用依赖和写响应。通过 `ginmodule.Handler`，Controller 直接接收 `forge.Context` 和原生 Gin Context。Web + MySQL、Web + Redis 和全量示例共用 `examples/internal/web` 中的首页路由和 Controller。[Web 模板](web-only/cmd/server) · [公共 Web 路由](internal/web)

Web + SQLite 保留默认 GORM 池，并用 `database_reports.toml` 配置独立的 `reports` 纯 SQL 连接。`GET /api/v1/database/totals` 在同一个带超时的 Context 下查询两个池，返回 `{"primary":2,"reports":3,"total":5}`。`GET /health/ready` 显示两个池的状态与耗时。[SQLite 路由](web-sqlite/cmd/server/router.go) · [SQLite Controller](web-sqlite/cmd/server/controller.go)

```sh
curl -fsS http://127.0.0.1:8080/api/v1/database/totals
curl -fsS http://127.0.0.1:8080/health/ready
```

在根目录运行配置预检可查看模块启动顺序与命名 DSN 的来源。报告不包含 DSN 值。

```sh
FORGE_ENV=production go run ./examples/web-sqlite/cmd/server \
  -config examples/web-sqlite/configs -check-config -config-key database_reports.dsn
```

Web 模板与 SQLite 的功能测试都复用各自的模块装配，传入 `WithoutListener()` 后在进程内发送 HTTP 请求。

```sh
go test ./examples/web-only/cmd/server ./examples/web-sqlite/cmd/server ./examples/internal/demo
```

## 开发工作流

`cd examples/web-only && make dev`：固定版本 CompileDaemon 处理 Go 源码编译重启，
只在编译成功后关闭旧进程；编译失败不打断当前服务。`make dev-air` 是可选的 Air 入口，
`.air.toml` 排除临时目录和测试文件；Air 失败时可能重启上一次成功构建的二进制，不能保证原进程不断开。
两个工具都不在 Forge 运行时依赖图中。
配置变化由 dev-tag watcher 处理，不触发源码构建；保存有效的 Logger level 即可热更新。
不使用 Air 时，可运行 `GIN_MODE=debug FORGE_ENV=development go run -tags=dev ./cmd/server`。
`make build` 生成示例业务 `bin/server`，不带 dev tag。

## Docker（仅生产业务应用）

```bash
# 在仓库根目录；Docker Engine 与本地 Go 1.26.11 就绪。
sh scripts/docker-example.sh forge-web-example:local
docker run --rm -p 127.0.0.1:8080:8080 forge-web-example:local
```

脚本使用实际工具链交叉编译 `CGO_ENABLED=0` Linux 应用，为本地 Docker 的 amd64/arm64
构造临时上下文，只复制二进制、base 和 production TOML，以及许可文件。Dockerfile 使用 `scratch`、
非 root UID 和 exec 形式入口，不复制 Go 工具链、Air、dev config 或 Forge 可执行程序。
生产构建入口覆盖继承的 `-tags`，Docker 脚本会检查最终暂存的二进制再打包。
镜像在 `/app/LICENSE` 提供项目许可证，在 `/app/licenses/` 提供 Go 工具链和生产二进制依赖的许可及随附通知。
此 Web 样例只对外提供 HTTP；应用若依赖证书、named timezones 或系统工具，需显式构建
包含 CA 证书/时区的运行镜像，或提供对应文件。部署时挂载必要生产配置，密钥变量由部署系统注入。

`sh scripts/smoke-docker.sh` 测试实际构建、HTTP 和 SIGTERM，再清理它创建的测试容器和镜像标签。
