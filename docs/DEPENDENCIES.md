# 依赖记录

## 兼容性升级：2026-12-07

| 模块 | 版本变化 | 依据 |
|---|---|---|
| `github.com/fsnotify/fsnotify` | `v1.9.0` → `v1.10.1` | 修复 kqueue 文件描述符泄漏、Windows 监听竞态和共享路径前缀的订阅处理。最低 Go 1.23。BSD-3-Clause。 [上游发布说明](https://github.com/fsnotify/fsnotify/releases/tag/v1.10.0) · [补丁说明](https://github.com/fsnotify/fsnotify/releases/tag/v1.10.1) |
| `github.com/pelletier/go-toml/v2` | `v2.2.4` → `v2.4.3` | 限制数组与内联表嵌套深度，补齐错误位置，支持 TOML 1.1。最低 Go 1.21.0。MIT。 [上游发布说明](https://github.com/pelletier/go-toml/releases/tag/v2.4.3) |
| `golang.org/x/net`、`x/crypto`、`x/sys`、`x/text` | `v0.63.0`、`v0.60.0`、`v0.50.0`、`v0.44.0` | 更新为同一组兼容版本，覆盖 `x/net/html` 公告修复。新版 `x/crypto` 根模块移除了本项目未使用的 `openpgp`。最低 Go 1.26.0。BSD-3-Clause。 [x/net 变更](https://github.com/golang/net/compare/v0.60.0...v0.63.0) · [x/crypto 变更](https://github.com/golang/crypto/compare/v0.57.0...v0.60.0) |
| `github.com/klauspost/compress` | 传递解析 `v1.20.1` → 显式锁定 `v1.20.2` | 纳入压缩解析修复。最低 Go 1.25。BSD-3-Clause。 [上游发布说明](https://github.com/klauspost/compress/releases/tag/v1.20.2) |
| `github.com/redis/go-redis/v9` | `v9.7.3` → `v9.24.1` | 更新连接池和 RESP 读取，适配队列拨号。最低 Go 1.26.0。BSD-2-Clause。 [上游发布说明](https://github.com/redis/go-redis/releases/tag/v9.24.1) |

`go-redis v9.24.1` 的队列拨号使用独立的 Context。旧测试通过调用方 Context 上的值识别启动 Ping 拨号，升级后改为直接验证启动取消、预热清理和 Redis 认证错误。Toolkit 保持单节点配置，Pipeline 使用主连接池，每次获取连接的拨号序列最多拨号一次，命令重试继续由 `max_retries` 控制。版本变更同时移除 `go-rendezvous`，引入 `go.uber.org/atomic v1.12.0`，并将 `cpuid/v2` 更新至 `v2.4.0`。

`Raw()` 和 Forge 的 Redis 获取接口暴露上游 `redis.UniversalClient`。新版增加了 AutoPipeline 等方法，自行实现旧版接口的测试替身或适配器需要补齐新版方法。Toolkit 在释放原生客户端前关闭自己建立的套接字，以中断进行中的 Pub/Sub 握手和阻塞命令。调用方如需等待已提交的 AutoPipeline 命令完成，应在关闭 App 或客户端之前读取这些命令的结果。

`gin-contrib/sse v1.2.1` 要求 Go 1.26.10，高于本项目最低版本。MySQL 驱动新版提高了支持的服务端版本下限，GORM 与 SQLite 适配器的新版涉及数据库运行时和方言的联动变化。

本地 macOS/arm64 使用 Go 1.26.11 执行 `go mod verify`、`go mod tidy -diff` 和 `make check`，使用 Go 1.26.0 执行 `make check-min-go`。真实 Redis 7.4.12 和 8.12.1 集成测试通过。`govulncheck v1.10.0` 在默认和 `dev` 源码扫描中均未发现漏洞。OSV 对完整依赖图的 102 个模块仅命中 [GO-2026-5781](https://pkg.go.dev/vuln/GO-2026-5781)，对应 `rsc.io/pdf v0.1.1`，不在扫描到的导入图内。该结果保留在发布前的核查范围内。

## 发布前复核：2026-12-04

复核基于提交 `8a4a874` 的锁定版本，使用 Go `1.26.11`；`go mod verify` 通过。

### 发布审计状态

下表总结 `8a4a874` 的历史复核记录，不能作为 `v1.0.0` 的最终放行结论。`VERIFIED` 表示已有执行记录和足够证据支撑该行声明；`COMPLETED WITH SCOPE LIMITATIONS` 表示检查已执行，结论仅适用于所列范围；`PARTIALLY VERIFIED` 表示已有部分结果，但仍缺关键证据、复现信息或最终产物验证；`NOT VERIFIED` 表示尚无该项检查结论。

| 检查项 | 状态 | 已有证据与范围 |
|---|---|---|
| Go 模块完整性 | VERIFIED | `go mod verify` 通过。 |
| Go 漏洞数据库扫描 | COMPLETED WITH SCOPE LIMITATIONS | macOS/arm64 默认及 `dev` 源码扫描，以及 Linux/amd64、Linux/arm64 的 `web-only` 生产目标扫描均已执行；所列范围内未发现可达的受影响符号。 |
| OSV 批量查询 | PARTIALLY VERIFIED | 101 个第三方模块版本，返回 5 个唯一公告 ID；精确查询时间及数据库快照未记录，原始证据尚未永久归档。 |
| 上游仓库状态 | PARTIALLY VERIFIED | 38 个纳入核查：36 个 VERIFIED、2 个 PARTIALLY VERIFIED；其他上游未逐一核查。 |
| Linux/amd64 `web-only` 许可证 | VERIFIED | 核对生产二进制依赖和 Docker 暂存的许可、通知文件。 |
| Linux/arm64 `web-only` 许可证 | VERIFIED | 核对生产二进制依赖和 Docker 暂存的许可、通知文件。 |
| Docker 镜像内许可证 | PARTIALLY VERIFIED | `8a4a874` 整改验证已比对两种实际镜像内的 `gddo` 许可；最终候选镜像的完整清单和依赖对应关系待验证。 |
| SQLite 和其他独立发布示例或二进制 | NOT VERIFIED | 本次许可审计未覆盖这些产物、内嵌 WASM 或相关运行时依赖。 |

### 安全公告

以 [Go 漏洞数据库](https://vuln.go.dev/)（本次快照 `modified=2026-11-24T15:56:00Z`）运行 `govulncheck v1.10.0`。macOS/arm64 对 `./...` 扫描默认及 `dev` 标签，均包含测试；另针对 `web-only` 用 Linux/amd64 和 Linux/arm64 的默认生产配置执行源码及保留符号的同配置二进制扫描。均未发现命中已导入包或可达符号的公告。实际镜像使用 `-s -w`，扫描工具在无法取得符号时会按模块保守推断受影响符号可能存在；这三条报告均用保留符号的构建和实际导入图交叉核对。

#### OSV 查询记录

| 字段 | 记录 |
|---|---|
| 查询时间 | 复核日期为 `2026-12-04`；精确查询时间和时区：NOT RECORDED。 |
| OSV 数据库快照或更新时间 | NOT RECORDED。上述 `modified` 属于独立下载的 Go 漏洞数据库快照。 |
| 查询输入 | 使用 [OSV `POST /v1/querybatch`](https://google.github.io/osv.dev/post-v1-querybatch/)；输入为根模块完整选定图中的 101 个第三方模块及其版本（Go 生态，排除主模块）。 |
| 返回与去重 | 返回 5 条公告记录，按公告 ID 去重后仍为 5 条；无分页标记。 |
| 原始证据位置 | 审计机器本地临时目录 `${TMPDIR%/}/opencode/forge-dependency-audit.FPPYKAxb/`；可能被清理，其他机器无法依该路径取得文件。 |
| 永久归档 | NOT ARCHIVED；永久归档位置：NOT RECORDED。发布时须将候选提交的原始证据保存为持久审计附件，并记录可访问的位置和 SHA-256。 |

下列 SHA-256 直接从留存文件计算，用于核对文件内容，不能替代保存原始文件。

| 文件 | 内容 | SHA-256 |
|---|---|---|
| `modules.json` | 模块清单 | `6944a2bf75e652c5c5db2fe43236b3c039ef540c0532bf54810c61eb08d434e1` |
| `osv-input.json` | 原始请求 | `30c0d61ea34c10bd8f25555d08fc8a61f87eab906a5271c0b00fc6be114fd5e3` |
| `osv-output.json` | 原始响应 | `5cef2ed221ffd36931430f52abf893f19eff5625e616d921f211ea7d1868e7a0` |

可在基准提交上用 `go list -m -json all` 重新生成模块清单；在仓库外的 `go.mod`/`go.sum` 副本上用 `-mod=mod -modfile` 执行，避免改写仓库校验和。重跑同一请求使用的是当时的 OSV 数据，不能视作重现历史快照。

#### 公告与可达性

受影响包、符号及修复状态来自本次留存的 Go 漏洞数据库快照。`FIX AVAILABLE` 表示公告列出了修复版本；`NO FIX` 表示留存公告的对应条目未列修复版本。两者均不表示本项目已升级或关闭公告。

| 公告 | 受影响模块与锁定版本 | 受影响包与符号 | 包在已扫描包图中？ | 可达性 | 修复状态 | 发布前处置 |
|---|---|---|---|---|---|---|
| [GO-2026-6860](https://pkg.go.dev/vuln/GO-2026-6860) | `golang.org/x/net v0.60.0` | `golang.org/x/net/html`：`Parse`、`ParseFragment`、`ParseWithOptions`、`ParseFragmentWithOptions`、`parser.addText`、`parser.fosterParent`、`parser.parse` | 否；模块被使用 | NOT REACHABLE | FIX AVAILABLE：`v0.62.0` | RECHECK REQUIRED |
| [GO-2026-6866](https://pkg.go.dev/vuln/GO-2026-6866) | `golang.org/x/net v0.60.0` | `golang.org/x/net/html`：`Render`、`childTextNodesAreLiteral` | 否；模块被使用 | NOT REACHABLE | FIX AVAILABLE：`v0.62.0` | RECHECK REQUIRED |
| [GO-2026-5932](https://pkg.go.dev/vuln/GO-2026-5932) | `golang.org/x/crypto v0.57.0` | `golang.org/x/crypto/openpgp` 及 `armor`、`clearsign`、`elgamal`、`errors`、`packet`、`s2k` 子包；公告按包列出，未限定个别符号 | 否；模块被使用 | NOT REACHABLE | `golang.org/x/crypto` 条目：FIX AVAILABLE（列出 `v0.58.1-0.20261009181718-2f1f834330b2`）；`golang.org/x/crypto/openpgp` 条目：NO FIX，公告仍建议避免使用该包 | RECHECK REQUIRED |
| [GO-2026-6865](https://pkg.go.dev/vuln/GO-2026-6865) | `github.com/klauspost/compress v1.20.1` | `github.com/klauspost/compress/fse`：`Compress`、`Decompress`、`Scratch.readNCount`、`Scratch.validateNorm`；`github.com/klauspost/compress/huff0`：`Compress1X`、`Compress4X`、`EstimateSizes`、`ReadTable`、`Scratch.AppendTable` | 否；仅命中完整模块图 | NOT REACHABLE | FIX AVAILABLE：`v1.20.2` | RECHECK REQUIRED |
| [GO-2026-5781](https://pkg.go.dev/vuln/GO-2026-5781) | `rsc.io/pdf v0.1.1` | `rsc.io/pdf`：`NewReader`、`Open` | 否；仅命中完整模块图 | NOT REACHABLE | NO FIX | RECHECK REQUIRED |

`NOT REACHABLE` 只描述本次记录的平台、构建标签、扫描目标和锁定依赖图。模块图命中不等于代码可达；未发现可达符号也不表示公告已修复、已关闭或风险已获接受。独立运行的开发工具、业务自行添加的依赖及其他发布配置不在扫描范围内。最终打标签前，应以候选提交重跑公告查询和实际构建扫描；如需升级，另行验证 Go 1.26.0 兼容性，不自动改变最低版本或主工具链。

### 上游维护状态

本次纳入核查的 38 个上游仓库涵盖直接依赖、独立开发工具和生产传递依赖。各类别不重叠：

| 状态 | 本次范围内数量 | 判定依据 |
|---|---|---|
| VERIFIED | 36 | GitHub REST API 确认 `archived=false` 且 `disabled=false`。 |
| PARTIALLY VERIFIED | 2 | `uber-go/multierr`、`ugorji/go` 的仓库页面可访问并显示未归档；API 返回 HTTP 403，`disabled` 和 `pushed_at` 为 UNKNOWN。 |
| UNKNOWN | 0 | 本次纳入的 38 个仓库中，没有因证据不足而无法判断归档状态的项目。 |

完整模块图中的其他上游未逐一复核，不计入上述 38 个仓库，维护状态仍为 `UNKNOWN`。

生产传递依赖中，`beorn7/perks`、`cespare/xxhash` 和 `munnerz/goautoneg` 的 GitHub `pushed_at` 分别是 2019-08-15、2024-07-03 和 2024-06-07。长期没有推送记录值得跟踪，但不足以判定停止维护。

### 发布产物与许可证

| 产物 | 状态 | 审计范围 |
|---|---|---|
| Linux/amd64 `web-only` 生产二进制与 Docker 暂存目录 | VERIFIED | 28 个第三方模块；暂存 41 份 `licenses/` 文件，另附项目 `LICENSE`。 |
| Linux/arm64 `web-only` 生产二进制与 Docker 暂存目录 | VERIFIED | 28 个第三方模块；暂存 41 份 `licenses/` 文件，另附项目 `LICENSE`。 |
| Linux/amd64、Linux/arm64 `web-only` Docker 镜像 | PARTIALLY VERIFIED | `8a4a874` 的整改验证已逐字节核对两种实际镜像内的 `gddo` 许可。2026-12-04 复核重建了暂存内容与二进制，未重建镜像；最终候选镜像尚需按下列验收项核查。 |
| SQLite 示例 | NOT VERIFIED | 未审计该发布产物的许可完整性，包括嵌入的 SQLite WASM、wazero 运行时和其他传递依赖。 |
| 其他独立发布的示例或二进制 | NOT VERIFIED | 未逐项审计；需按每个产物的实际依赖和内嵌资源分别核查。 |

两种 `web-only` 二进制均以 Docker 生产参数构建 `examples/web-only/cmd/server`；`scripts/stage-licenses.sh` 将二进制模块清单与实际 `go list -deps` 匹配。模块根目录的许可和通知均与锁定源码逐字节匹配。

另检查可达包及其上级目录中的嵌套许可文件。`promhttp` 内嵌的 `gddo` BSD-3-Clause 许可已收录；MongoDB 驱动的 `THIRD-PARTY-NOTICES` 也在暂存清单中。Go 标准库使用的工具链内嵌依赖，其 `LICENSE`、`PATENTS` 与暂存的 Go 根文件一致。本次在上述范围内未发现其他遗漏。`web-only` 的许可审计不能证明本项目所有分发形式的许可完整性。

最终候选镜像应按每个实际发布的架构运行 `scripts/smoke-docker.sh`，并补做完整性核验：

1. 从最终镜像提取 `/app/server`、`/app/LICENSE` 和完整的 `/app/licenses/`；将文件清单及内容与该架构的审计清单核对。
2. 核对项目自身 `LICENSE`、构建所用 Go 工具链的 `LICENSE` 和 `PATENTS`，以及镜像实际使用的第三方许可与通知。`web-only` 的核对项包括 MongoDB `THIRD-PARTY-NOTICES` 和 `gddo` 的 BSD-3-Clause 许可。
3. 从镜像内实际二进制读取模块清单，与相同构建条件下的包依赖图匹配；确认模块根目录的许可、传递依赖的通知和内嵌代码的许可均有对应文件。保留按镜像及架构区分的核验记录。

## 依赖升级策略（Dependency Update Policy）

1. 生产依赖必须锁定明确版本；生产依赖声明不使用 `@latest`。
2. 依赖升级不得自动提高最低 Go 版本或更改主工具链。Go 基线变更按项目规则另行评审。
3. 每次升级都要核查上游发布说明及变更日志、验证 Go 版本兼容性与许可证兼容性、重跑漏洞数据库扫描，并运行相关单元和集成测试。
4. 安全修复与例行依赖升级单独评估。当前未发现可达路径的公告仍应保留，直到依赖升级、移除或风险完成正式评审；保留处置依据。
5. 审阅 `go.mod`、`go.sum` 及解析后的模块图差异，包括间接依赖版本和校验和的变化。

## 发布门禁（Release Gate）

先确定 `v1.0.0` 的正式分发清单，记录产物类型、目标平台和架构。清单目前未在本文件中确认；下表是对最终候选提交的验收要求，历史记录不代表门禁已通过。

| 检查项 | `v1.0.0` 放行要求 |
|---|---|
| Go 模块完整性 | 在候选提交上通过 `go mod verify`。 |
| `govulncheck` | 在候选提交上重新扫描，记录工具链、数据库快照、平台、构建标签及所有正式发布目标的结果。 |
| OSV | 对候选提交的完整模块图重新查询，记录查询时间、可取得的数据库元数据和去重结果；保存原始请求、响应、模块清单及其 SHA-256 和持久归档位置。 |
| 依赖许可证 | 所有正式分发产物均按实际可达依赖和内嵌资源完成独立许可核查。 |
| Docker 镜像 | 若正式分发镜像，验证每个架构的最终候选镜像，完成上节完整清单、文件内容及二进制依赖对应关系的核对。 |
| SQLite 示例 | 若正式分发 SQLite 产物，独立核查 SQLite WASM、wazero 和其他传递依赖的许可；若不分发该产物，在清单中明确排除。 |
| 跨平台 CI | 候选提交的跨平台 CI 和 Go 双基线检查均须通过。 |
| 最终依赖版本 | 审计所用版本及实际分发产物的依赖须与候选提交一致；依赖图或产物变更后重新执行受影响的检查，通过门禁后冻结版本。 |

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
| go-redis | `v9.24.1` | 1.26.0 | BSD-2-Clause |
| miniredis（测试） | `v2.34.0` | 1.17 | MIT |
| goleak（测试） | `v1.3.0` | 1.20 | MIT |
| Gin | `v1.12.0` | 1.25.0 | MIT |
| fsnotify（仅 dev） | `v1.9.0` | 1.17 | BSD-3-Clause |
| x/sys（配置文件的 Unix 安全打开） | `v0.48.0` | 1.26.0 | BSD-3-Clause |

2026-12-04 查询本页直接依赖和独立开发工具对应的 15 个上游仓库，均未归档或禁用，计入上述 36 个 VERIFIED 仓库；与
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
