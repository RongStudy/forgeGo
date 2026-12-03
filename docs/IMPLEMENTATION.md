# 实施计划与验收记录

## 初始检查（2026-11-26）

- 已完整读取根目录 `../AGENTS.md` 与 `docs/DESIGN.md`、`TOOLKIT_DESIGN.md`、`FORGE_DESIGN.md`、`README.md`。
- 初始仓库仅有上述设计文档及 `.DS_Store`，没有 Go Module、业务代码、README、许可证或 CI。
- 实际工具链：`go version go1.26.11 darwin/arm64`，符合指定基线。
- 当前目录不是 Git 仓库；不擅自初始化 Git、创建远端或提交用户文件。
- 首个增量为 Phase 0 工程基线、Phase 1 Toolkit Config；随后继续实施剩余阶段。
- 用户已要求继续完成 Phase 2–7，逐阶段执行全部自测；仅在需要用户决策时暂停。

## 设计差异与最小决策

1. 总体设计要求确定真实 Module Path，但目前无 Git 远端；按 `../AGENTS.md` 使用
   `example.com/forgekit` 占位，并明确发布前必须替换，不猜测账号。
2. `docs/README.md` 原索引把根目录 `../AGENTS.md` 和尚不存在的示例列为当前目录文件；
   修正实际链接，示例明确标注为待实施。
3. 总体设计的实施顺序和 `../AGENTS.md` 对 Database/Redis 与 Forge Core 的先后不同；
   按项目实施约束，先完成 Toolkit 四组件，再实施 Core。
4. 总体设计中 Go 基线重复但内容一致；保留原有基线要求，不做无关重写。
5. 尚未实现的模块不创建空 Adapter，不以文档骨架声称运行时可用。

## 阶段清单

- [x] Phase 0：Module、目录、README、许可证占位、Makefile、CI；完成全量基线验证。
- [x] Phase 1：多文件 TOML、确定性合并、显式环境映射、严格解码与验证、脱敏、不可变版本快照及测试。
- [x] Phase 2：Logger、TRACE 阈值矩阵、Zap/同步 RotatingWriter、资源关闭与并发测试。
- [x] Phase 3：Database/MySQL、Redis、禁用行为、连接池、超时、健康和关闭。
- [x] Phase 4：Forge App、注册/依赖排序、状态机、失败回滚和超时关闭。
- [x] Phase 5：Logger/Gin/GORM/Redis Adapter 与五种组合示例。
- [x] Phase 6：dev-tag 配置 watcher、完整重载事务、生产依赖隔离审计。
- [x] Phase 7：完整用户文档、Air、Docker、业务模板与升级/排障说明。

## 验证记录

每个完成阶段都执行 `../AGENTS.md` 第 6 节全部命令；只记录实际执行结果。
CI 配置已加入不代表远端 CI 已运行。以下结果均来自本机实际执行。

### Phase 0

`go version` 为 `go1.26.11 darwin/arm64`。已执行 `gofmt -w .` 与 `make check`：
format、vet、普通测试、race、dev 测试、dev race、prod/dev build 全部通过。
该阶段只有包文档骨架，Go 明确报告 `[no test files]`，不冒充运行时测试覆盖。

### Phase 1（2026-11-26）

实现 `toolkit/config`：显式 struct schema、多领域文件、递归合并/数组替换、
默认值 → base → 单环境 → 显式环境变量 → Override、严格逐层解码、字段及跨领域校验、
安全错误、来源诊断、敏感值遮蔽、只读版本快照、同步 Store 和 Prepare/Commit/Rollback。
没有 watcher、后台任务、全局配置实例或外部服务连接。

实际工具链仍为 `go version go1.26.11 darwin/arm64`。根目录唯一 `go.mod`
保持 `go 1.26.0` 和 `toolchain go1.26.11`；依赖锁定 TOML v2.2.4，详见 `DEPENDENCIES.md`。

| 实际执行命令 | 最终结果 |
|---|---|
| `go version` | `go1.26.11 darwin/arm64` |
| `gofmt -w .` / `make fmt-check`（包含在 make check） | 通过 |
| `go vet ./...` | 通过 |
| `go test ./...` | 通过 |
| `go test -race ./...` | 通过，无 race 报告 |
| `go test -tags=dev ./...` | 通过 |
| `go test -race -tags=dev ./...` | 通过，无 race 报告 |
| `go build ./...` | 通过 |
| `go build -tags=dev ./...` | 通过 |
| `go mod verify` | `all modules verified` |
| `go test -count=1 -coverprofile=<临时目录>/forge-config.cover ./toolkit/config` | 通过，语句覆盖率 **94.1%** |
| `go test -count=1 -run Example -v ./toolkit/config` | `ExampleLoader_Load` 通过 |
| 检查所有 go.mod、prod/dev 的 `go list -deps ./...`、扫描 package main | 通过；版本正确，无 fsnotify 可达依赖，无 main/Forge 二进制 |

Config 含 **19 个 Test 函数**（其中含表驱动子测试）与 **1 个可执行 Example**。
覆盖未知字段、非法 TOML、必填项、环境隔离、符号链接拒绝、循环输入拒绝、
敏感错误和诊断、快照复制、版本、失败保留旧值、事务回滚顺序和并发读写。
`forge` 与 `toolkit` 顶层仍为包说明骨架，输出 `[no test files]` 属预期。

开发中先发现来源追踪与测试夹具问题，随后 vet 检出测试 Context 清理/未使用结果；
已修复并重新运行整套验证，表中记录的是修复后的真实结果，不将中间失败记为通过。
覆盖率文件保存在批准的临时目录，没有提交生成产物。

### Phase 2：Toolkit Logger

- 已复核实际工具链仍为 `go1.26.11 darwin/arm64`，开始准备 Logger。
- 审查发现 Lumberjack v2.2.1 的 `Close` 仅关闭文件，而 `millRun` 后台任务没有关闭路径。
- 用户决定：使用 Toolkit 自有同步 RotatingWriter，不创建后台 Goroutine、不 Fork Lumberjack。
- 已同步 AGENT、总体/Toolkit/Forge 设计，移除 Lumberjack Module 依赖。Logger 与 Writer 已实现，
  完整 8×8 阈值矩阵、Raw 非退出钩子、脱敏、轮转/保留/压缩、维护失败、重复关闭和并发测试通过。
- Phase 2 已执行 `gofmt -w .`、`make check`（含 vet、普通/dev/race 测试和双构建）、
  `go mod verify`，均通过；实际工具链 `go1.26.11 darwin/arm64`。

### Phase 3–6：数据组件、Core、Adapter、开发监听

- Phase 3：`gofmt -w .`、`make check`、`go mod verify` 通过；`sh scripts/integration.sh`
  使用实际 MySQL 8.4/Redis 7.4 容器完成全矩阵和真实连接、事务、Ping、原生 API、Close 测试，容器自动清理。
- Phase 4：`gofmt -w .`、`go test -count=1 ./forge`、`make check` 通过。Core 不导入第三方 Adapter；
  原生对象通过 Adapter 的类型访问器或 `forge.Get[T]` 提取。Stop 回滚包括发生部分失败的当前模块，
  回调须遵守超时 Context；不会为不响应 Context 的回调制造泄漏 goroutine。
- Phase 5：Gin Mode 是 Gin 的进程全局状态；Forge 不在每个 App 构造期间改变它，以免两个 App 互相污染。
  `server.mode` 可为空（保留进程既有值）；显式值必须与 `GIN_MODE` 或 main 启动前设定的 `gin.Mode()` 一致。
- Phase 5：`go test -count=1 ./forge/modules/... ./examples/...`、`make check`、`go mod verify` 通过。
  五种组合均测试，Gin 覆盖健康检查、代理信任、CORS、Recovery、安全访问日志、绑定冲突和关闭超时。
- Phase 6：`go test -count=8 -tags=dev ./forge/dev`、`make check`、`go mod verify` 通过。
  macOS kqueue 压测发现原子替换偶发漏报，增加仅 kqueue 平台的元数据复核后通过 8 轮。
  `scripts/check-builds.sh` 实际编译并检查 `go list -deps` 和二进制符号：生产没有 fsnotify/watcher，
  且 web-only 无 GORM/Redis 依赖；dev 确认含 watcher。`go test -count=3 -race -tags=dev ./forge/dev`
  通过；watcher 关闭和轮转文件反复创建/关闭均做 goroutine 泄漏检测。

### Phase 7：文档与部署验证

- 完整 README、Package 用法、[快速开始](QUICKSTART.md)、[排障升级](OPERATIONS.md)、五种配置及业务样例。
- `sh scripts/smoke.sh`：实际生产程序的业务路由、活性/就绪端点、SIGTERM 退出验证通过。
- `sh scripts/smoke-air.sh`、`sh scripts/smoke-air.sh dev-air`：将样例复制到一个独立业务 Module，
  通过 `replace` 引用 Forge。两种外部开发工具测试均通过：源码变化触发重新编译和重启，
  TOML 原子替换在同一进程热更新。默认 `make dev` 使用 CompileDaemon 以保证编译失败保留原进程；
  Air 可选，不声称 Air 在编译失败时保持原进程。
- `sh scripts/smoke-docker.sh`：交叉编译并实际构建非 root 的 scratch 生产镜像；访问应用路由和就绪端点，
  容器接收 SIGTERM 后正常退出。脚本清理自身创建的容器和镜像标签。
- 防御性依赖检查：固定兼容 Go 1.26.0 的更安全版本后，`govulncheck@v1.10.0` 在默认和 dev 构建
  两次均报告 0 个可达漏洞、0 个被导入包中的漏洞；仍报告依赖图内 3 个未调用的公告，不等同于全面安全审计。
  `go mod verify` 通过；检查解析后的 76 个 Module 的最低 Go 版本，均不高于 1.26.0。
- 最终验收：`gofmt -w .`、`make check` 和 `go mod verify` 在 `go1.26.11 darwin/arm64` 通过；
  Linux 验证使用 `golang:1.26.11-bookworm` 容器（`go1.26.11 linux/arm64`）运行 `make check`、
  `go mod verify` 及 `scripts/smoke.sh`，全部通过。
- 最终 `sh scripts/integration.sh` 在真实 MySQL 8.4 + Redis 7.4 容器上执行全部验证命令，
  `TestMySQLIntegration`、`TestRedisIntegration`、`TestExampleProfiles`（五种）在 race 下均通过。
- `go test -count=1 -cover ./toolkit/... ./forge/...`、`go test -count=1 -cover -tags=dev ./forge/dev` 通过。
  关键语句覆盖率：Config 94.1%、Logger 90.6%、RotatingWriter 80.3%、MySQL 95.8%、
  Redis 96.6%、Forge Core 80.7%、Gin 83.0%、dev watcher 76.9%。Adapter 的组合测试在 examples 包执行，
  逐包覆盖率不会计入这一部分。

## 当前使用入口

- `make check`：本地/CI 共用的全部基线验证和生产依赖／符号审计。
- `make integration`：使用隔离 MySQL、Redis 容器验证 Toolkit 和有依赖的应用组合。
- `go test -run Example -v ./toolkit/config`：可执行配置加载示例。
- [Toolkit HTTP Client 使用说明](../toolkit/httpclient/README.md)与 [Forge HTTP 接入、实现和验证记录](toolkit/httpclient-implementation.md)：独立 Client、命名服务 TOML、重试/流式和可选韧性。不把五种既有业务示例的结果当作出站 HTTP 验证。
- [AI 审查与整改提示](prompt/README.md)：当前功能的审查矩阵、历史整改回归和本地/平台/分发验证边界。
- `cd examples/web-only && make run`：运行生产业务示例；`make dev` 运行开发示例。

## 已知边界与发布前事项

- 不创建 Forge CLI。生产路径没有文件监听或热重载；开发期仅监听 TOML，源码编译重启由外部工具完成。
- 默认动态字段只有 Logger 最低级别；地址、认证、连接资源和日志 Writer 等须重启。
- 同步文件读取和互斥锁等待不能即时取消；Commit 必须不可失败且不可重入同一 Store。
- 配置目录/文件拒绝符号链接；程序化输入拒绝循环或超出 64 层递归检查的数据。
- `FieldError.Reason` 必须是静态安全说明，非标准敏感键需显式列入 SensitiveKeys。
- Go Module 路径为 `github.com/RongStudy/forgeGo`；项目采用 [MIT 许可证](../LICENSE)。
- 没有运行远端 GitHub Actions。当前已配置 Git 远端，本次迁移不创建提交或版本标签，也不推送。

## 全仓审查整改后的本地发布验证（2026-11-26）

- 在 Colima 的 `golang:1.26.11-bookworm` 容器（`go1.26.11 linux/arm64`）中，使用只读仓库挂载和本地依赖缓存，
  `go mod verify`、`go mod tidy -diff`、`make check` 均通过；另验证了继承 `GOFLAGS=-tags=dev` 时生产构建仍通过隔离审计。
- HTTP/SIGTERM、CompileDaemon 和 Air smoke 在同一 Linux 环境通过；实际生产 Docker 镜像在 Colima 上构建并运行，
  HTTP 就绪检查与 SIGTERM 正常退出通过。
- 本机 `scripts/integration.sh` 使用 Colima 中的临时 MySQL 8.4 和 Redis 7.4 实例；两项真实服务测试及五个示例组合均通过，未跳过。
- 同一组选定测试也在 `linux/arm64` Go 容器中用 `-count=1 -race` 重跑，并通过隔离的 Docker 内部网络连接真实服务，未跳过。
- 以上是本地结果，不代表远端 GitHub Actions 已运行；没有提交、推送或发布版本。

## 全仓复审整改（2026-11-26）

- Logger 的停止等待受停机 Context 约束，不再等待借用输出；无法中断的在途文件 I/O 完成后仍负责关闭文件。
  关键服务失败或请求停机后 readiness 立即失效。回归包含阻塞的借用输出、文件写入与文件关闭，以及 watcher 诊断输出。
- 配置拒绝大小写冲突的 schema，环境绑定支持准确字段名；热加载按 TOML 值比较，未变化的 `NaN` 不阻止动态更新。
  watcher 发生事件溢出时先恢复目录订阅再重载。
- 日志文件的所有权同时检查真实文件身份；gzip 提交前关闭读取句柄；`Raw()` 和封装方法分别记录正确 caller，并共享 stack 配置与 namespace 脱敏规则。
- Docker 示例按目标平台的实际生产依赖生成随附许可证和通知，smoke 验证镜像内文件。已新增 Windows Logger CI；本机 Windows 交叉编译不等同于运行该任务。
- Go 1.26.11 下，macOS/arm64 与 Colima Linux/arm64 的 `make check`（含默认/dev race）均通过；本地 `go mod verify`、`go mod tidy -diff` 和继承 dev 标签的生产审计通过。Linux 的 HTTP/SIGTERM、CompileDaemon、Air smoke 通过；Colima 的真实 MySQL/Redis 集成及生产镜像许可、非 root 与 SIGTERM 检查通过。Windows 运行时和远端 CI 尚未验证。

## HTTP Client 全仓复审整改（2026-11-26）

- SSE 只在完整事件块结束时推进重连游标，完整的空 ID 会清空初始游标或默认请求头。取消订阅或关闭流后停止交付缓冲事件。
- `DownloadFile` 在原子发布之前检查响应关闭结果和操作取消状态。回归验证关闭失败时保留旧文件、目标原本不存在时保持不存在，并清理临时文件。
- 熔断器统计已进入传输的请求因客户端操作预算耗尽而失败的情况。回归覆盖调用方期限和准入等待超时的区别。开发重载通过公共配置源归属识别 HTTP 错误，同时保留字段诊断和旧 Registry。
- Go 1.26.11 在 macOS/arm64 和 Colima Linux/arm64 上均通过 `make check`。本机通过 HTTP 专项重复 race 测试、`go mod verify` 和 `go mod tidy -diff`。SSE parser 在仓库外执行三秒 fuzz，未发现失败语料。
- 真实 MySQL 8.4、Redis 7.4、五种现有示例、HTTP/SIGTERM、CompileDaemon、Air 和生产 Docker 镜像均通过本地验证。HTTP Client、resilience 和 Forge HTTP `dev` 测试成功交叉编译到 Windows/amd64。
- 本次复审记录覆盖上述验证。后续平台和最低版本结果见本文末尾。

## 数据库驱动与 ORM 解耦（2026-11-27）

- `toolkit/database` 专管 `database/sql` 池；Forge 提供可注入 opener 的纯 SQL 模块和可注入方言的 GORM 模块。MySQL 留在独立的可选包，按 [迁移说明](QUICKSTART.md#选择数据库) 更新旧构造函数和 TOML。
- 本机 `go1.26.11 darwin/arm64` 通过 `make integration`（包含全仓默认/dev vet、测试、race、构建、依赖审计和 `go mod verify`）。真实 MySQL 8.4、Redis 7.4、SQLite 及示例组合均通过；无外部依赖的故障注入覆盖禁用、超时、脱敏和失败回滚。
- `go mod tidy -diff`、继承 `GOFLAGS=-tags=dev` 的构建审计与 `scripts/smoke.sh` 通过。SQLite 示例的 `CGO_ENABLED=0` 生产二进制单独通过实际 HTTP readiness 与 SIGTERM 检查，且未链接 MySQL。
- 使用临时独立业务 Go Module 和 PostgreSQL 17 容器，在 race 下验证纯 SQL 与 GORM 两条路径的查询、就绪、连接关闭，以及 GORM 事务；没有把 PostgreSQL 驱动加入本仓库依赖或 CI。以上是本地测试结果。

## 最低 Go 版本与业务入门验证（2026-12-02）

- 通过 SHA-256 校验 Go 1.26.0 官方工具链后，在 macOS arm64 使用 `GOTOOLCHAIN=local` 运行 `make check-min-go`。默认和 `dev` 的全仓构建、测试及 `go vet` 均通过。Linux CI 已配置独立的最低版本任务。
- 用 Go 1.26.11 在本机执行 `sh scripts/smoke.sh`。脚本执行 README 中的引导命令，将 `web-only` 复制为独立业务模块并完成配置预检，验证新增的 `/hello` 路由、健康探针和 SIGTERM 退出状态。
- 提交 `24cdb04` 通过 macOS 和 Windows 的默认与 `dev` 原生构建和测试。该次运行使用 Go 1.26.11。 [GitHub Actions](https://github.com/RongStudy/forgeGo/actions/runs/46876303551)
