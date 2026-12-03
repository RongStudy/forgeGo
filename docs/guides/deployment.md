# 部署与排障

[返回使用指南](README.md)

## 构建和运行

以下命令从仓库根目录构建 Web 示例。业务项目使用自己的入口和配置根。发布构建使用 Go `1.26.11`。

```sh
go build -tags= -trimpath -o ./bin/server ./examples/web-only/cmd/server
GIN_MODE=release FORGE_ENV=production FORGE_CONFIG_DIR=examples/web-only/configs ./bin/server -check-config
GIN_MODE=release FORGE_ENV=production FORGE_CONFIG_DIR=examples/web-only/configs ./bin/server
```

将配置根内的 `base` 和 `production` 普通文件交付到部署位置，密钥通过模块的环境绑定注入。Web 示例由 `FORGE_CONFIG_DIR` 选配置位置，其他示例入口可用 `-config`。业务程序选 `forge.WithConfigDir`。服务端口可用 `FORGE_SERVER_ADDR` 配置。容器内对外服务通常在容器接口上监听，再由部署平台控制端口暴露。

Web 示例的 Docker 构建会复制应用、生产配置和必要许可证，进程以非 root 用户运行。

```sh
sh scripts/docker-example.sh forge-web-example:local
docker run --rm -p 127.0.0.1:8080:8080 forge-web-example:local
```

```sh
curl -fsS http://127.0.0.1:8080/health/live
curl -fsS http://127.0.0.1:8080/health/ready
```

容器采用 exec 形式运行应用，使 SIGTERM 直接送达进程。部署平台停止等待时间需覆盖应用的 `app.shutdown_timeout`。健康探针适合分别接 liveness 和 readiness，探测具体下游时查看 `components`。数据库迁移在发布流程中单独执行。[Docker 示例细节](../../examples/README.md#docker仅生产业务应用) · [Gin 健康探针](gin.md#健康探针和关停)

## 排查顺序

| 阶段 | 查看什么 |
|---|---|
| `New` 失败 | 查看环境、配置根、文件与 Section 是否吻合、字段拼写和命名服务配置。用 `config.Error` 定位来源与键路径 |
| `Start` 失败 | 查错误里的 `init` 或 `start` 模块名。核对端口、启动 Ping、证书路径和权限，修正后新建 App |
| `ready=false` | 检查是否正在关停或处于启动阶段。App 已运行时，检查 required 组件的网络、连接参数和探针预算 |
| 生产日志缺失 | 查 `FORGE_LOGGER_MIN_LEVEL`、输出目标与收集器。容器用 stdout 方案时按进程标准输出收集 |
| 停机耗时长 | 查在途 HTTP 处理、WebSocket hook、日志文件写入和业务模块 `Stop` 是否遵守 Context |
| 覆盖值看起来未生效 | 查看 `app.Config().Source(key)` 和 `Redacted()`，确认最终来源。Kubernetes 符号链接式配置先按部署流程复制为普通文件 |

## 验收命令

| 命令 | 覆盖范围 |
|---|---|
| `make check` | Go 1.26.11 下的 goimports、vet、默认与 `dev` 测试、race、构建及依赖审计 |
| `make fmt-check` | 通过 `golangci-lint v2.15.0` 检查 goimports 差异，与提交钩子使用同一配置 |
| `make check-min-go` | 将 Go 1.26.0 放在 `PATH` 首位，运行默认与 `dev` 的构建、测试和 vet |
| `make coverage` | 按包检查关键代码的语句覆盖率 |
| `make audit-builds` | 审计生产与开发 watcher 隔离、通用数据库包与 SQLite 构建依赖 |
| `make integration` | 使用 Docker 自动创建隔离的 MySQL 和 Redis 容器，并跑真实 SQLite 与示例验证 |
| `sh scripts/smoke.sh` | 执行 README 入门命令，验证独立业务模块的配置预检、HTTP 路由、健康检查及 SIGTERM |
| `sh scripts/smoke-docker.sh` | 生产镜像构建、运行、健康探测及退出 |

GitHub Actions 并行调度最低版本验证、Linux 常规检查、race、覆盖率与模糊测试、示例冒烟、服务集成、Docker 冒烟，以及 macOS 和 Windows 构建与测试。同一个 Job 内的命令按顺序执行。 [CI 工作流](../../.github/workflows/ci.yml)

Windows 平台任务的专项步骤单独记录 Logger 的句柄关闭、轮转和 gzip、文件身份与活跃 writer 保护，开发 watcher 的原子替换与关闭，以及 HTTP 文件下载和 SSE 生命周期。下载的原子覆盖目前在 Windows 返回 `ErrAtomicPublishUnsupported`，专项测试检查原文件和临时文件状态。发布记录中分别注明 Windows 原生任务与交叉编译结果，并检查专项日志里的跳过用例。

[运行与依赖升级](../OPERATIONS.md) · [现有验证记录](../IMPLEMENTATION.md)
