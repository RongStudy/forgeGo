# 依赖记录

## 发布前复核：2026-12-04

复核基于提交 `8a4a874` 的锁定版本，使用 Go `1.26.11`；`go mod verify` 通过。

### 安全公告

以 [Go 漏洞数据库](https://vuln.go.dev/)（本次快照 `modified=2026-11-24T15:56:00Z`）运行 `govulncheck v1.10.0`。macOS/arm64 对 `./...` 扫描默认及 `dev` 标签，均包含测试；另针对 `web-only` 用 Linux/amd64 和 Linux/arm64 的默认生产配置执行源码及保留符号的同配置二进制扫描。均未发现命中已导入包或可达符号的公告。实际镜像使用 `-s -w`，扫描工具在无法取得符号时会按模块保守推断受影响符号可能存在；这三条报告均用保留符号的构建和实际导入图交叉核对。

用 [OSV 批量查询](https://google.github.io/osv.dev/post-v1-querybatch/) 复核根模块的完整选定图（101 个第三方模块，含仅出现在模块图中的依赖）。共命中 5 条公告：

| 锁定模块 | 公告 | 本次核查结果 |
|---|---|---|
| `golang.org/x/net v0.60.0` | [GO-2026-6860](https://pkg.go.dev/vuln/GO-2026-6860)、[GO-2026-6866](https://pkg.go.dev/vuln/GO-2026-6866) | 模块被使用；所涉 `golang.org/x/net/html` 未导入。 |
| `golang.org/x/crypto v0.57.0` | [GO-2026-5932](https://pkg.go.dev/vuln/GO-2026-5932) | 模块被使用；所涉 `golang.org/x/crypto/openpgp` 及其子包未导入。 |
| `github.com/klauspost/compress v1.20.1` | [GO-2026-6865](https://pkg.go.dev/vuln/GO-2026-6865) | 完整模块图命中，未进入本次扫描的包图。 |
| `rsc.io/pdf v0.1.1` | [GO-2026-5781](https://pkg.go.dev/vuln/GO-2026-5781) | 完整模块图命中，未进入本次扫描的包图。 |

这些结论只适用于本次检查的平台、标签和发布示例。独立运行的开发工具、业务自行添加的依赖及其他发布配置不在上述扫描范围内。最终打标签前，应以候选提交重跑公告查询和实际构建扫描；如需升级，另行验证 Go 1.26.0 兼容性，不自动改变最低版本或主工具链。

### 上游维护状态

- 通过 GitHub REST API 复核 36 个上游仓库（直接依赖、独立开发工具及生产传递依赖），均未归档或禁用。`uber-go/multierr` 和 `ugorji/go` 的 API 返回 403；仓库页面仍可访问并显示未归档，但未取得 `disabled` 和 `pushed_at` 元数据。
- 生产传递依赖中，`beorn7/perks`、`cespare/xxhash` 和 `munnerz/goautoneg` 的 GitHub `pushed_at` 分别是 2019-08-15、2024-07-03 和 2024-06-07。长期没有推送记录值得跟踪，但不足以判定停止维护。只出现在完整模块图中的其他上游未逐一复核维护状态。

### 发布产物与许可证

- 对 Linux/amd64、Linux/arm64 分别按 Docker 生产参数构建 `examples/web-only/cmd/server`；`scripts/stage-licenses.sh` 将二进制模块清单与实际 `go list -deps` 匹配。两种架构各有 **28 个第三方模块**，各暂存 **41 份** `licenses/` 文件，另附项目 `LICENSE`；模块根目录的许可和通知均与锁定源码逐字节匹配。
- 另检查可达包及其上级目录中的嵌套许可文件。`promhttp` 内嵌的 `gddo` BSD-3-Clause 许可已收录；MongoDB 驱动的 `THIRD-PARTY-NOTICES` 也在暂存清单中。Go 标准库使用的工具链内嵌依赖，其 `LICENSE`、`PATENTS` 与暂存的 Go 根文件一致。本次在上述范围内未发现其他遗漏。
- 本轮重建了 Docker 暂存内容及二进制，未重建镜像。`8a4a874` 的整改验证已核对两种实际镜像中的 `gddo` 文件；最终发布候选仍应重跑 `scripts/smoke-docker.sh`。若另外发布 SQLite 等示例二进制，需单独核查其依赖及内嵌资源（包括 WASM），不能复用 `web-only` 的许可结论。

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
| 维护状态检查 | 2026-12-04 查询官方 GitHub API：仓库未归档、未禁用，`pushed_at` 仍为 `2026-08-03T12:43:48Z`，与 2026-11-26 的记录一致 |
| 校验 | Module 校验和锁定在根目录 `go.sum`，验收使用 `go mod verify` |

版本选择是按设计选用并验证的稳定基线，不声称它是最新版本。
维护元数据来自 `https://api.github.com/repos/pelletier/go-toml`，默认分支为 `v2`。
GitHub 仓库级 license 元数据为 `NOASSERTION`；上表 MIT 来自已下载的准确版本
`v2.2.4/LICENSE`，不能用仓库级推断覆盖该版本的实际许可文本。
安全公告及复核范围见本页发布前复核记录。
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

2026-12-04 查询本页直接依赖和独立开发工具对应的 15 个上游仓库，均未归档或禁用；与
2026-11-26 已记录的仓库状态相比，未见归档或禁用变化。GitHub API 的 `pushed_at` 只反映推送活动，
不代表持续维护或安全修复承诺。实际版本许可仍以下载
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
