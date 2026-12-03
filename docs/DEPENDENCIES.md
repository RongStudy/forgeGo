# 依赖记录

## Phase 1：TOML

| 项目 | 锁定值/检查结果 |
|---|---|
| Module | `github.com/pelletier/go-toml/v2` |
| 版本 | `v2.2.4`，固定版本，不使用 `@latest` |
| 来源 | 总体及 Toolkit 设计指定的 pelletier/go-toml v2 官方 Go Module |
| 最低 Go | 下载的 `v2.2.4.mod` 声明 `go 1.21.0`，低于本项目 1.26.0 基线 |
| 许可证 | 对应版本源码 `LICENSE` 为 MIT；发布时遵守第三方许可保留要求 |
| 依赖图 | TOML Module 无额外运行时传递依赖；仓库完整图以 `go list -m all` 为准 |
| API 检查 | 已读取该锁定版本的 `errors.go`、`unmarshaler.go`、README，使用严格解码与错误定位 API |
| 维护状态检查 | 2026-11-26 查询官方 GitHub API：仓库未 archived、未 disabled，最近 pushed_at 为 `2026-08-03T12:43:48Z`；不据此保证持续维护 |
| 校验 | Module 校验和锁定在根目录 `go.sum`，验收使用 `go mod verify` |

版本选择是按设计选用并验证的稳定基线，不声称它是最新版本或已经完成漏洞审计。
维护元数据来自 `https://api.github.com/repos/pelletier/go-toml`，默认分支为 `v2`。
GitHub 仓库级 license 元数据为 `NOASSERTION`；上表 MIT 来自已下载的准确版本
`v2.2.4/LICENSE`，不能用仓库级推断覆盖该版本的实际许可文本。
发布前仍需检查官方安全公告与维护情况，再决定是否升级。
不因依赖更新自动改变 Go directive/toolchain。

## Phase 2–7：日志、数据、HTTP 和开发工具

| 直接依赖 | 锁定版本 | 最低 Go | 许可证 |
|---|---|---|---|
| Zap | `v1.27.0` | 1.19 | MIT |
| GORM | `v1.25.12` | 1.18 | MIT |
| GORM MySQL | `v1.5.7` | 1.14 | MIT |
| go-sql-driver/mysql | `v1.7.0` | 1.13 | MPL-2.0 |
| go-redis | `v9.7.3` | 1.18 | BSD-2-Clause |
| miniredis（测试） | `v2.34.0` | 1.17 | MIT |
| goleak（测试） | `v1.3.0` | 1.20 | MIT |
| Gin | `v1.12.0` | 1.25.0 | MIT |
| fsnotify（仅 dev） | `v1.9.0` | 1.17 | BSD-3-Clause |
| x/sys（配置文件的 Unix 安全打开） | `v0.48.0` | 1.26.0 | BSD-3-Clause |

2026-11-26 查询以上官方仓库的 GitHub API：均未归档或禁用；实际版本许可仍以下载
源码内对应 LICENSE 为准。运行时依赖与传递版本由 `go.mod`/`go.sum` 锁定，Go 版本以
`go list -m -f '{{.Path}} {{.Version}} {{.GoVersion}}' all` 验证。fsnotify 不进入生产可达图；
同步 RotatingWriter 不需要 Lumberjack 或 Fork。
配置 Loader 直接使用了原已锁定的 `x/sys/unix`，未提升其版本或新增模块。

Phase 7 防御性依赖检查后，固定 Gin 1.12.0、go-redis 9.7.3、quic-go 0.59.1、x/net 0.60.0
及其解析后的 x/text 0.42.0；这些更新不改变根 Go 1.26.0 / toolchain 1.26.11。
Air 1.67.4 (GPL-3.0) 和 CompileDaemon 1.4.0 (MIT) 只由样例的 `go run module@version`
调用，不链接到应用、不加入根 Module、也不复制到发布镜像，不需要 Fork。

## 数据库解耦：SQLite 示例和测试

`github.com/ncruces/go-sqlite3` 和 `github.com/ncruces/go-sqlite3/gormlite` 锁定 `v0.24.0`（均为 Go 1.23.0、MIT，`gormlite` 与项目现有 GORM `v1.25.12` 匹配）。示例通过 WASM 和 wazero 在不使用 CGO 的情况下运行真实 SQLite；这两个包及其传递依赖只进入 SQLite 示例和对应测试，不进入 Forge Core 或通用数据库包的生产依赖图。

## Prometheus 入站指标

`github.com/prometheus/client_golang` 锁定 `v1.25.0`，声明 Go `1.26.0`，许可证为 Apache-2.0。Prometheus 包随 `forge/modules/gin/ginprometheus` 按需导入，基础 Gin 模块的构建审计会检查这一依赖边界。`web-only` 示例导入该包，并通过 `-prometheus` 启用指标。
