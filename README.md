# forgeGo — Forge + Toolkit

Forge 是基于 Gin 的 Go 应用框架，管理配置、显式模块装配、启动回滚和优雅关闭。
Toolkit 的 [Config](toolkit/config/README.md)、[Logger](toolkit/logger/README.md)、
[Database](toolkit/database/README.md)、[Redis](toolkit/redis/README.md)、[HTTP Client](toolkit/httpclient/README.md) 和
[Collection 集合工具](toolkit/collection/README.md) 可独立使用。
两者均以 Go Package 交付；**没有 Forge CLI，也无需下载 Forge 二进制**。

最低 Go **1.26.0**；开发、CI、发布构建使用 **1.26.11**。

[按模块查阅使用指南](docs/guides/README.md) · [快速开始](docs/QUICKSTART.md) · [部署与排障](docs/guides/deployment.md)

## 运行示例

克隆 [RongStudy/forgeGo](https://github.com/RongStudy/forgeGo) 后，在仓库根目录执行；已有本地仓库可跳过克隆：

```bash
git clone https://github.com/RongStudy/forgeGo.git
cd forgeGo/examples/web-only
make run                              # 生产构建，localhost:8080
```

另开终端执行 `curl http://127.0.0.1:8080/health/ready`，按 Ctrl+C 优雅退出。
`make dev` 使用固定版本外部工具重载 Go 源码；也可运行 `make dev-air` 使用 Air。
Forge 仅在 `dev` build 下监听配置。
修改开发环境 `configs/development/logger.toml` 中 `min_level` 可热更新而不重启进程。
[示例与 Docker 部署](examples/README.md) 包含最小、Web、Web+MySQL、Web+SQLite、Web+Redis 和全量示例。

## 在自己的项目使用

**选哪个包？** 新建服务时，导入 `forge`、`forge/modules/gin` 和 `forge/modules/logger`；
需要数据库时，再添加 `forge/modules/database`（纯 SQL）或 `forge/modules/gorm`（GORM），由业务显式选择驱动和方言；MySQL 是独立的可选适配器。需要 Redis 时添加 `forge/modules/redis`。
参见[数据库接入与旧版迁移](docs/QUICKSTART.md#选择数据库)。已有服务只想复用某个组件时，直接导入 `toolkit/config`、`toolkit/logger`、`toolkit/database`、`toolkit/redis` 或
`toolkit/collection`，不用引入 Forge。

**Go Module 路径是 `github.com/RongStudy/forgeGo`**，与 GitHub 仓库一致，注意保留大小写。
版本推送到 GitHub 后，可在业务项目中按需安装包，例如：

```bash
go get github.com/RongStudy/forgeGo/forge@latest
# 如果只需要 Logger：go get github.com/RongStudy/forgeGo/toolkit/logger@latest
```

项目中建议固定实际发布的版本，参见[版本和兼容性约定](docs/OPERATIONS.md#版本和兼容性)。若要在首次发布前联调，先把
[`cmd/server`](examples/web-only/cmd/server) 和 [`configs/`](examples/web-only/configs) 复制到业务 Go Module，
再用 `replace` 指向本地克隆：

```bash
go mod edit -require=github.com/RongStudy/forgeGo@v0.0.0
go mod edit -replace=github.com/RongStudy/forgeGo=/absolute/path/to/forgeGo
go mod tidy
GIN_MODE=release FORGE_ENV=production go run ./cmd/server
```

业务 main 显式调用 `forge.New(forge.WithModules(...))`，Gin 路由使用
`ginmodule.WithRoutes` 或访问原生对象；DB/Redis 只在需要时引入并启用。
详见 [Forge App 快速开始](docs/QUICKSTART.md)。项目采用 [MIT 许可证](LICENSE)。从 GitHub 获取已发布版本时
不需要本地 `replace`，之前添加过的可用 `go mod edit -dropreplace=github.com/RongStudy/forgeGo` 移除。

## 配置与生产边界

- 配置按领域拆成 TOML：默认值 → `configs/base/` → 当前环境 → 显式环境变量 → 程序化覆盖。
- 示例 TOML 纳入版本管理，只写无密默认值；真实 DSN、密码等通过显式环境变量注入，不提交到 Git。
- `FORGE_ENV` 选择 development/test/production；默认生产构建必须明确指定，绝不回退到 development。
- 模块须按需 import、显式注册、运行时启用。仅启用的模块分配资源；启用未注册功能会报错。
- `go build ./cmd/server` 是生产路径；`go run -tags=dev ./cmd/server` 是开发构建路径。
- dev watcher 支持文件、目录、递归、原子替换及防抖。动态字段才进入事务；失败保留旧配置。
- Logger 支持 TRACE 阈值与同步 RotatingWriter；大小轮转、保留策略和 gzip 不启动后台任务。

## 验证和目录

本项目是**一个 Git 仓库、一个 Go Module**，包含多个可按需导入的包。构建审计检查包的导入图和指定示例的二进制，确认可选组件只在使用时参与编译和链接。各包仍共享根 `go.mod` 声明的模块依赖图和发布版本。

```bash
make check                         # format、vet、prod/dev tests、race、build、依赖和符号审计
make coverage                      # 关键包的语句覆盖率门槛，forge/dev 使用 dev tag
make integration                   # 隔离 MySQL/Redis 容器、嵌入式 SQLite + 全量验证
sh scripts/smoke.sh                 # HTTP、健康检查、实际 SIGTERM
sh scripts/smoke-docker.sh          # 构建、运行和关闭生产容器
```

```text
toolkit/             # 独立配置、日志、数据库、Redis、关联 ID 及泛型集合工具
forge/               # App、生命周期、依赖与健康检查
forge/modules/       # Logger、Gin、SQL、GORM、可选 MySQL、Redis 等 Adapter
forge/dev/           # 仅 dev 构建的配置 watcher；默认构建为 stub
examples/            # 业务示例、Air 配置、Docker 部署
scripts/             # 依赖审计、真实服务集成及部署 smoke tests
docs/                # 设计、使用、排障和验收记录
```

[设计索引](docs/README.md) · [验收记录](docs/IMPLEMENTATION.md) · [排障和升级](docs/OPERATIONS.md)
