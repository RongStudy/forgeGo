# forgeGo — Forge + Toolkit

Forge 是基于 Gin 的 Go 应用框架，管理配置、显式模块装配、启动回滚和优雅关闭。
Toolkit 的 [Config](toolkit/config/README.md)、[Logger](toolkit/logger/README.md)、
[Database](toolkit/database/README.md)、[Redis](toolkit/redis/README.md)、[HTTP Client](toolkit/httpclient/README.md) 和
[Collection 集合工具](toolkit/collection/README.md) 可独立使用。
两者均以 Go Package 交付；**没有 Forge CLI，也无需下载 Forge 二进制**。

最低 Go **1.26.0**。开发和发布构建使用 **1.26.11**，CI 另用 **1.26.0** 验证构建、测试和 `go vet`。

[按模块查阅使用指南](docs/guides/README.md) · [快速开始](docs/QUICKSTART.md) · [部署与排障](docs/guides/deployment.md) · [更新日志](CHANGELOG.md)

## 首次运行 HTTP 应用

首次使用推荐从 `web-only` 开始。它包含 Gin、Logger 和健康探针，无需数据库、Redis 或 Docker。以下命令使用本地源码，在一个新目录中创建独立的业务 Go Module。已有本地仓库时，可跳过克隆，在仓库根目录执行第二段命令。

```bash
git clone https://github.com/RongStudy/forgeGo.git
cd forgeGo
```

```bash
forge_src=$(pwd -P)
quickstart_dir=$(mktemp -d "${TMPDIR:-/tmp}/forge-hello.XXXXXXXX")
cd "$quickstart_dir"
cp -R "$forge_src/examples/web-only/cmd" "$forge_src/examples/web-only/configs" .
go mod init example.com/forge-hello
go mod edit -go=1.26.0 -require=github.com/RongStudy/forgeGo@v0.0.0
go mod edit "-replace=github.com/RongStudy/forgeGo=$forge_src"
go mod tidy

cat > cmd/server/router.go <<'EOF'
package main

import (
	"github.com/RongStudy/forgeGo/forge"
	httpmodule "github.com/RongStudy/forgeGo/forge/modules/gin"
	"github.com/gin-gonic/gin"
)

func registerRoutes(app *forge.App, router *gin.Engine) error {
	router.GET("/", httpmodule.Handler(app, serviceInfo))
	router.GET("/hello", func(c *gin.Context) { c.String(200, "hello") })
	return nil
}
EOF

cat > configs/production/app.toml <<'EOF'
[app]
name = "forge-hello"
config_watch = false
EOF

go test ./...
go build -tags= -o server ./cmd/server
GIN_MODE=release FORGE_ENV=production ./server -check-config
```

模板的 `cmd/server/bootstrap.go` 集中装配模块和路由，供启动、配置预检和 HTTP 测试复用。测试使用 `test` 环境，通过 `httptest` 直接发请求，无需监听端口。

在刚创建的业务目录启动服务。

```bash
GIN_MODE=release FORGE_ENV=production ./server
```

另开终端访问自定义路由和就绪探针。回到服务终端按 Ctrl+C，Forge 会优雅关停。

```bash
curl -fsS http://127.0.0.1:8080/hello
curl -fsS http://127.0.0.1:8080/health/ready
```

只想在仓库里启动原样示例，可以运行 `cd examples/web-only && make run`。 [其他示例和开发重载入口](examples/README.md)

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

业务 main 显式调用 `forge.New(forge.WithModules(...))`，Gin 路由使用
`ginmodule.WithRoutes` 或访问原生对象；DB/Redis 只在需要时引入并启用。
业务项目应固定实际发布的版本。从上面的本地模板切换时，先执行 `go mod edit -dropreplace=github.com/RongStudy/forgeGo`，
再用 `go get` 选择版本并执行 `go mod tidy`。 [版本和兼容性约定](docs/OPERATIONS.md#版本和兼容性) · [Forge App 快速开始](docs/QUICKSTART.md) · [MIT 许可证](LICENSE)

## 配置与生产边界

- 配置按领域拆成 TOML：默认值 → `configs/base/` → 当前环境 → 显式环境变量 → 程序化覆盖。
- 示例 TOML 纳入版本管理，只写无密默认值；真实 DSN、密码等通过显式环境变量注入，不提交到 Git。
- `FORGE_ENV` 选择配置环境；无 `dev` 标签的 Forge 构建必须明确选择 `test` 或 `production`，并拒绝 `development`。
- 模块须按需 import、显式注册、运行时启用。仅启用的模块分配资源；启用未注册功能会报错。
- `go build ./cmd/server` 是生产路径；`go run -tags=dev ./cmd/server` 是开发构建路径。
- dev watcher 支持文件、目录、递归、原子替换及防抖。动态字段才进入事务；失败保留旧配置。
- Logger 支持 TRACE 阈值与同步 RotatingWriter；大小轮转、保留策略和 gzip 不启动后台任务。

## 验证和目录

本项目是**一个 Git 仓库、一个 Go Module**，包含多个可按需导入的包。构建审计检查包的导入图和指定示例的二进制，确认可选组件只在使用时参与编译和链接。各包仍共享根 `go.mod` 声明的模块依赖图和发布版本。

开发时使用 `golangci-lint v2.15.0` 的 `goimports`。从发布页安装对应平台的二进制并加入 `PATH`，或放入仓库的 `bin/`，然后用 `make install-hooks` 启用仓库的 Git hooks。提交前会检查暂存区中的 Go 源码。格式检查失败时，运行 `make fmt` 并重新暂存本次要提交的修改。 [golangci-lint v2.15.0](https://github.com/golangci/golangci-lint/releases/tag/v2.15.0)

```bash
make fmt                           # 使用 goimports 格式化工作区中的 Go 源码
make fmt-check                     # 显示 goimports 差异并检查退出状态
make lint                          # golangci-lint 检查默认构建和 dev 构建
make check                         # goimports、lint、vet、prod/dev tests、race、build、依赖和符号审计
make check-min-go                  # PATH 上须为 Go 1.26.0，运行默认/dev vet、测试和构建
make coverage                      # 关键包的语句覆盖率门槛，forge/dev 使用 dev tag
make integration                   # 隔离 MySQL/Redis 容器、嵌入式 SQLite + 全量验证
sh scripts/smoke.sh                 # 独立业务模块的测试、配置预检、HTTP、健康检查和实际 SIGTERM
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
