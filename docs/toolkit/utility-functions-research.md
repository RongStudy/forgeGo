# Forge Toolkit 通用工具函数调研与建设建议

- 调研日期：2026-11-26。
- 状态：Phase 0、Phase 1 调研交付，**待人工评审；以下签名和行为均非正式 API**。
- 依据：[任务与审批门禁](../COMMON_TOOL_FUNC.md)、[项目约束](../../AGENT.md)。本阶段不写 Go 实现、测试或 benchmark，不改依赖和正式索引。

## 1. 目标与结论

减少后端服务中重复出现的集合转换、过滤、分组、建立索引和稳定去重。只在封装能提供清晰、统一的行为契约时新增 API；普通 `range`、标准库组合和组件自己的领域逻辑不需要一个 Toolkit 名字。建议首批只新设 `toolkit/collection`，**8 个候选泛型函数、零新增依赖**，不接入 Forge App、不改现有组件、不建 CLI。频率是按典型后端场景估计，不是仓库或用户调用量统计。

## 2. Phase 0：现有工程审查

- 根模块 `github.com/RongStudy/forgeGo`：`go 1.26.0`、`toolchain go1.26.11`，实际 `go version go1.26.11 darwin/arm64`。`go env GOWORK` 无活动 workspace；仅一个 `go.mod`。检索 `toolkit/`、`forge/`、`examples/` 共 69 个 Go 文件（含测试）。未发现现成的公共 `collection`、Set、pointer、number 或泛用 helper 包。
- 现有 Toolkit：`config`（TOML、环境变量绑定、校验、快照、合并）、`logger`（日志、脱敏、轮转）、`database`、`redis`、`logcontext`；`toolkit/internal/safeerr` 为内部脱敏错误封装。Forge Core/Adapter 负责生命周期、配置重载、HTTP 等；不是工具库的依赖。
- 根 `go.mod` 直接依赖：Gin `v1.12.0`、TOML `v2.2.4`、Zap `v1.27.0`、GORM `v1.25.12`、GORM MySQL `v1.5.7`、go-sql-driver/mysql `v1.7.0`、go-redis `v9.7.3`、fsnotify `v1.9.0`（仅 dev watcher 使用），以及测试用 miniredis `v2.34.0`、goleak `v1.3.0`。Gin 带入 `go-playground/validator/v10 v10.30.1`；可沿用 Gin 的绑定/验证入口，不应让基础集合包依赖 Gin/validator。根模块当前不依赖 `samber/lo` 或 `golang-set`。

| 发现 | 证据 | 取舍 |
|---|---|---|
| typed-nil 检查有两处实质重复 | [`config.nilInterface`](../../toolkit/config/store.go#L130)、[`forge.isNil`](../../forge/registry.go#L55) 都先比 `nil`、再按 `reflect.Kind` 调 `IsNil` | 用于模块/重载接口边界，不等同于普通指针判空；不公开 `IsNil(any)`。如未来确需合并，另开内部重构议题。 |
| 排序键流程在两处出现 | [`config.sortedKeys`](../../toolkit/config/merge.go#L8) 手工提取并排序；[`logger.safeFields`](../../toolkit/logger/logger.go#L262) 对编码后的字段 map 做同样步骤 | `slices.Sorted(maps.Keys(m))` 已提供组合；现有 `sortedKeys` 对空 map 返回非 nil 空切片，替换前需评估是否可观察；这次不改。 |
| 配置深拷贝、递归合并和比较 | [`config.clone/merge`](../../toolkit/config/merge.go#L17) 处理 TOML 规范值、来源跟踪和覆盖；[`ReloadConfig`](../../forge/config_watch_dev.go#L35) 已用 `maps.Clone`，复杂 Section 用 `reflect.DeepEqual` | 深快照与浅 `maps.Clone` 不等价，不移入通用包。对类型明确的普通容器用标准库比较。 |
| 敏感键判定和递归遮蔽有两处相似实现 | [`config.sensitiveName`](../../toolkit/config/snapshot.go#L116)、[`logger.sensitive/redact`](../../toolkit/logger/logger.go#L284) | 有策略差异：配置支持路径规则且规范化时处理点号；日志处理 Zap 对象和 JSON 归一化。不是可直接合并的通用映射函数。 |
| 多处用 map 做局部成员集/索引 | [`config.applyEnv`](../../toolkit/config/env.go#L14)、[`forge.resolve`](../../forge/registry.go#L69)、[`watcher.targets`](../../forge/dev/watcher.go) | 有成员判断需求，未见必须统一零值、集合代数或并发行为的复用证据；保留 `map[K]struct{}` 或现有 bool map。 |
| 默认值、校验、关联 ID 和错误处理已有边界 | [`config.applyEnv`](../../toolkit/config/env.go#L14) 与 [`assembleConfig`](../../forge/config.go#L43) 使用 `LookupEnv` 但语义不同；[Redis 配置](../../toolkit/redis/config.go)、[Gin 请求 ID/CORS](../../forge/modules/gin/middleware.go)、[logcontext](../../toolkit/logcontext/context.go)、[safeerr](../../toolkit/internal/safeerr/error.go) | 不抽取跨模块“默认环境/校验/上下文/错误”杂项包；保留环境与密钥策略，普通操作用 `os`、`strconv`、`context`、`errors` 等。 |

其他低收益重复包括 DB/Redis/HTTP 中的时长解析（非法、零值、默认和超时策略不同）、若干局部 `sort`/`slices` 调用，以及模块注册、配置来源等场景的建表/去重循环。不将这些视作已有公共函数，也不借此重写仓库。

## 3. Go 官方能力与版本分界

| 版本 | 已核对的能力 | 对本项目的意义 |
|---|---|---|
| Go 1.18 | 类型参数、泛型函数/类型；`any`、`comparable`；泛型约束接口可用类型集、union、`~` 底层类型表达；可用多个参数和接口方法约束 | `S ~[]E` / `M ~map[K]V` 接收具名容器；同元素/值类型的变换可返回 `S`/`M`，换类型时返回普通 `[]R` / `map[K]R`。不要加不可推断的输出容器类型，也不做反射版容器变换。 |
| Go 1.20 | 可比较但非严格可比较的类型可满足 `comparable` 的规则例外；`errors.Join` | `any` 可作某些 `comparable` 类型实参，但装有 slice/map/function 等不可比较动态值的接口作键可 panic；不要把约束当成运行时保护。 |
| Go 1.21 | `slices`、`maps`、`cmp` 以及内置 `min`、`max`、`clear` | 查找、排序、拷贝、删改、比较优先用标准库。`cmp.Ordered` 含字符串，不是数值约束。`cmp.Or` 是 **Go 1.22** 增项，按零值选择，不能区分未设置和显式零值/空串。 |
| Go 1.23 | range over function、`iter.Seq` / `Seq2` / `Pull` / `Pull2`；`slices.Chunk/Collect/Values`、`maps.All/Keys/Values/Collect/Insert` 等；`reflect.Value.Seq/Seq2` | 不把 `iter` 容器物化函数再包一层。迭代适配器必须尊重 `yield == false`，不再产出、尽量不多读源；对 single-use 序列不得假设可重放，提前停止拉式迭代要调用 `stop`。 |
| Go 1.26 | `new(expr)`（如 `new(18)` 为 `*int`，要 `*int64` 用 `new(int64(18))`）；泛型类型可出现在自己的类型参数列表约束里；`errors.AsType[E error]`；`reflect.Type.Fields/Methods/Ins/Outs`、`reflect.Value.Fields/Methods`；改版 `go fix` modernizers | 原生 `new(value)` 取代 `Ptr/ToPtr`；`errors.AsType` 沿错误树类型提取（保留自定义 `As` 匹配；若目标不实现 `error` 但需借接口匹配，仍看 `errors.As`）。反射迭代适用于动态检查，不应用于静态泛型；`Fields`/`Ins`/`Outs` 等仍须检查 Kind。自引用约束不是本批所需。日后可用 `go fix -diff` 人工审阅，不把它当作 API 检查或自动批改。 |

### 标准库的边界（并非所有「有」都语义相同）

| 能力 | 推荐用法与限制 |
|---|---|
| 按谓词查找 | `slices.IndexFunc`（未命中 `-1`）后按索引取值；`slices.ContainsFunc` 短路；全满足可用不存在反例的等价写法。`slices.All` 是索引与元素迭代器，不是谓词判断。 |
| 去重 | `slices.Compact/CompactFunc` **只合并相邻**重复且原地修改；与无序输入、保留首次位置的 `Unique/UniqueBy` 有实质差别。排序再 Compact 会改变原顺序。 |
| 分块/扁平化 | `slices.Chunk` 返回迭代器，`size < 1` 会 panic；先在调用边界校验，得到可诊断错误。分块是共享 backing array 的子切片；cap 被裁到 len 只阻止经 append 写进下一块，元素写入仍共享。需要隔离或长时间保留少量块时显式 `slices.Clone`。`slices.Concat(parts...)` 已实现一层扁平化，空结果 nil。 |
| Map | `maps.Clone/Copy` 浅层复制，`Copy` 写入非 nil 目标且右侧冲突覆盖；过滤副本可用 `Clone` + `DeleteFunc`，但低选择率可能不如一次筛选循环合适。`maps.All` 是 pair 序列，`maps.Collect/Insert` 以最后一次产生的同键为准；遍历顺序均不保证。`slices.Sorted(maps.Keys(m))` 给可排序键确定次序。 |
| 数值 | 有界简单值用内置 `min/max`；自定义排序用 `cmp.Compare`，它将 NaN 排在非 NaN 前，与浮点 `==` 和 map 键语义不同。`math.Round` 半值远离零，银行家舍入用 `math.RoundToEven`，按位数格式化用 `strconv.FormatFloat` 不等于精确十进制数值舍入。 |
| 错误 | `errors.Is`/`AsType` 查错误树，`errors.Join` 聚合，`fmt.Errorf("…: %w", err)` 包装；`errors.Unwrap` 只认单错误 `Unwrap`，不遍历 `Join` 的多分支。安全脱敏仍是现有组件的责任。 |

## 4. 开源对标

| 对标 | 核实依据 | 结论 |
|---|---|---|
| `samber/lo` `v1.53.0` | GitHub 发布页：2026-03-02 发布；仓库未归档/禁用，API `pushed_at=2026-11-16T04:32:48Z`。核对该标签 `LICENSE`（MIT）、`go.mod`（`go 1.18`，依赖 `x/text v0.22.0`）、`slice.go`、`map.go`、`find.go`、`intersect.go`、`tuples.go`、`type_manipulation.go`、`math.go` 和 `it/`（Go 1.23 标签），均与本项目 Go 1.26 门槛兼容。 | 适合借鉴经验，不复制代码、不作为 Forge 运行时依赖。业务若已有 lo，可直接使用，不必为同一项目同时引入两套 API。 |
| `deckarep/golang-set/v3` `v3.0.0` | 2026-09-15 发布；仓库未归档/禁用，`pushed_at=2026-10-02T17:47:57Z`。GitHub 仓库级许可证元数据 `NOASSERTION`，该标签实际 `LICENSE` 为 MIT；`go.mod` 声明 `go 1.25`。对照 `Set` 接口与 `NewSet` / `NewThreadUnsafeSet`。 | 功能和并发选择成熟，但接口零值为 nil，不是拟议的可用零值结构体。轻量 membership 直接用 map；重度集合需求由业务侧单独评估引入。 |

`lo` 不是所有候选语义的替换件：`Map`/`MapErr`/`Filter`/`FilterMap` 回调带下标，`MapErr` 首错返回 `(nil, err)`；`Uniq/UniqBy` 保持首次顺序；`GroupBy` 保持组内顺序而不是 map 键顺序。`lo.Chunk` 会**复制**每块但非法尺寸仍 panic。`FilterReject` 才是二分 `Partition` 的直接类比，`PartitionBy` 是按键分桶。`Every`/`Some` 是集合包含关系，谓词版分别是 `EveryBy`/`SomeBy`。`Difference` 同时返回左右差而非单个 `A\B`；`Zip2` 长度不等时按较长输入用零值补齐，可能掩盖数据缺失。`MapValues` 回调参数是 `(value, key)`，而 Go 遍历与 `lo.PickBy/OmitBy` 用 `(key, value)`。`Invert` 在重复值上后写覆盖，但 map 遍历无序。`ToPtr` 已被 `new(expr)` 替代；`FromPtr` 把缺失折成零值，`FromPtrOr` 接收显式 fallback。表中的 lo 公开 API 以该标签为准，不以网站随主分支变化的文档推断旧版本。

## 5. 候选评估矩阵

每行按 **F/V/D/C** 计四项 0–3 分：预期使用频率（0 无/1 偶发/2 多场景/3 高频）、维护收益（0 无/1 局部/2 明显/3 共享语义价值大）、重复度（0 未见等价/1 相关但有差异/2 可简洁组合/3 有直接能力）、维护成本（0 简单/1 少量边界/2 多策略或内存风险/3 跨领域或高风险）。D 主要看标准库、仓库已有实现和已有依赖；外部参考单列。分数不是公式，**等价标准能力、领域归属和明确的业务证据优先于评分**。

处置互斥：**自研**＝首批提案；**标准**＝标准库/语言/直接组合，不自研；**现有**＝使用现有组件/依赖的原生入口；**暂缓**＝有可能的收益，需调用证据或先定语义；**排除**＝不纳入通用库（语义危险、只有别名价值或不应由此层负责）。`—` 表示本次对标未确认相同公开能力，不作全生态的否定。`lo.`/`lo/it` 指上节固定标签，`set` 指固定 golang-set 标签。

### Slice / 集合

| ID | 函数 | 标准库 / 现有能力 | 开源对标 | F/V/D/C | 决策与理由 |
|---|---|---|---|---|---|
| S01 | Map | 无直接；`range` | `lo.Map` | 3/3/0/0 | 自研：类型转 DTO/ID，单次扫描、按长度分配。 |
| S02 | MapErr | 无直接；`range` + `%w` | `lo.MapErr` | 3/3/0/1 | 自研：批量解析首错停，统一无部分结果的契约。 |
| S03 | Filter | `Clone` + `DeleteFunc` 可组合但先复制且反转谓词 | `lo.Filter` | 3/3/1/1 | 自研：保持原 slice、同类型、稳定顺序，避免先复制被丢元素。 |
| S04 | FilterMap | 无直接；`range` | `lo.FilterMap` | 3/3/0/1 | 自研：单次回调返回 `(U,bool)`，避免中间切片。 |
| S05 | Reject | 可用 Filter/显式反转谓词 | `lo.Reject` | 2/1/2/0 | 排除：同一功能的反向别名，先不扩表面。 |
| S06 | Reduce | 无直接；累加循环 | `lo.Reduce` | 2/1/1/1 | 暂缓：初值/折叠方向/错误变体；简单累计用循环更直观。 |
| S07 | Find | `slices.IndexFunc` 加索引取值 | `lo.Find` | 3/1/2/0 | 标准：只需两步；`(T,bool)` 没有独立算法收益。 |
| S08 | FindIndex | `slices.IndexFunc`（值查找 `Index`） | `lo.FindIndexOf` 还返回元素 | 3/0/3/0 | 标准：沿用 `-1`。 |
| S09 | Any | `slices.ContainsFunc` | `lo.SomeBy` | 3/0/3/0 | 标准：空输入为 false，短路。 |
| S10 | All | `!slices.ContainsFunc(s, isCounterexample)` | `lo.EveryBy` | 2/1/2/0 | 标准：空输入为 true；不误用索引迭代器 `slices.All`。 |
| S11 | GroupBy | 无直接；`range` + map/append | `lo.GroupBy` | 3/3/0/1 | 自研：常用按 ID 关联或分组，组内顺序明确。 |
| S12 | GroupByMap | 无直接；可手写单循环 | `lo.GroupByMap` | 2/2/0/1 | 暂缓：先验证分组同时投影的重复用例，不为组合数量增加 API。 |
| S13 | ToMap | `maps.Collect` 需先适配 `Seq2` | `lo.SliceToMap` / `lo.Associate` | 3/3/1/1 | 自研：直接从切片生成索引，明确重复键优先级。 |
| S14 | Unique | `Compact` 只相邻且原地 | `lo.Uniq` | 3/3/1/1 | 自研：无序输入稳定去重，保留首次位置。 |
| S15 | UniqueBy | `CompactFunc` 只相邻；排序改变顺序 | `lo.UniqBy` | 3/3/1/2 | 自研：为不可比较的元素选择键，保持首次位置。 |
| S16 | Chunk | `slices.Chunk` / `Collect` / `Clone` | `lo.Chunk`（复制） | 3/1/2/2 | 标准：调用边界验证 `n>0`；共享或复制由调用方显式选择。 |
| S17 | Flatten | `slices.Concat(parts...)` | `lo.Flatten` | 2/0/3/0 | 标准：一层且空结果 nil，不封装。 |
| S18 | Partition | 无直接 | `lo.FilterReject`；`PartitionBy` 非二分 | 2/2/0/1 | 暂缓：有稳定两路输出需求才加入；不急于为两边都预分配 n。 |
| S19 | Difference | map membership + loop | `lo.Difference`（左右两个结果） | 2/2/1/2 | 暂缓：顺序、左侧重复次数、单向或对称均需明确。 |
| S20 | Intersect | map membership + loop | `lo.Intersect` | 2/2/1/2 | 暂缓：需指定哪一侧顺序、去重还是多重集、键异常策略。 |
| S21 | Union | `Concat` + 稳定去重（非标准单函数） | `lo.Union` | 2/2/1/2 | 暂缓：嫌中间分配的热点用单循环，等集合操作有实际证据。 |
| S22 | CountBy | 计数循环 | `lo.CountBy` | 2/1/1/0 | 暂缓：低复杂度，先用循环；近似命名不能混同按键计数。 |
| S23 | CountByKey | map 循环累加 | `lo.CountValuesBy` | 2/2/1/1 | 暂缓：直方/频次重复出现再考虑。 |
| S24 | SortBy | `slices.SortFunc/SortStableFunc` + `cmp.Compare`；复制型先 `Clone` 或 `SortedStableFunc(slices.Values(s), …)` | 无需依赖 | 3/1/2/1 | 标准：调用方选择稳定/原地；若昂贵 key 提取需缓存，先测量。 |
| S25 | Zip | 无直接；两个输入可使用 `range`/索引 | `lo.Zip2`（零填充） | 1/1/0/2 | 暂缓：存在短端截断、报错、零填充三种互斥契约。 |
| S26 | Unzip | 无直接；pair 循环 | `lo.Unzip2` | 1/1/0/1 | 暂缓：需要额外 tuple API，未见收益。 |
| S27 | FindOrElse | `IndexFunc` 后显式回退 | `lo.FindOrElse` | 1/1/2/0 | 排除：回退逻辑可保留缺失含义或惰性执行，不为它扩 API。 |
| S28 | Contains | `slices.Contains` | `lo.Contains` | 3/0/3/0 | 标准：直接调用。 |
| S29 | Sort | `slices.Sort` | 无需依赖 | 3/0/3/0 | 标准：原地排序。 |
| S30 | SortFunc | `slices.SortFunc` | 无需依赖 | 3/0/3/0 | 标准：明确三值比较函数。 |
| S31 | Clone | `slices.Clone` | 无需依赖 | 3/0/3/0 | 标准：浅拷贝、支持具名类型。 |
| S32 | Compact | `slices.Compact/CompactFunc` | 不等同 `lo.Uniq` | 2/0/3/0 | 标准：保留相邻去重的原生语义。 |
| S33 | Delete | `slices.Delete/DeleteFunc` | `lo.DropByIndex` 近似 | 2/0/3/0 | 标准：原地移动；校验外部下标，不隐藏 panic 前置条件。 |
| S34 | Reverse | `slices.Reverse`（原地） | `lo.Reverse`（新 slice） | 2/0/3/0 | 标准：要非原地就先 `Clone`。 |
| S35 | Concat | `slices.Concat` | `lo.Flatten` 类似 | 2/0/3/0 | 标准：不改原输入。 |
| S36 | Equal | `slices.Equal/EqualFunc` | 无需依赖 | 3/0/3/0 | 标准：按顺序比较，nil 与空切片相等。 |
| S37 | Min | `slices.Min/MinFunc` | `lo.Min` | 2/0/3/0 | 标准：先处理空切片，不依赖 lo 空时零值策略。 |
| S38 | Max | `slices.Max/MaxFunc` | `lo.Max` | 2/0/3/0 | 标准：同 Min。 |
| S39 | BinarySearch | `slices.BinarySearch/BinarySearchFunc` | 无需依赖 | 2/0/3/0 | 标准：输入按相同规则排序。 |
| S40 | Every（子集） | 成员 map + 检查 | `lo.Every`（区别谓词版） | 1/1/1/2 | 暂缓：与 Set 的 IsSubset 一起评审，不做同名歧义。 |
| S41 | Some（相交性） | 成员 map + 短路 | `lo.Some`（区别谓词版） | 1/1/1/1 | 暂缓：不与谓词 Any/ContainsFunc 重叠。 |

### Map

| ID | 函数 | 标准库 / 现有能力 | 开源对标 | F/V/D/C | 决策与理由 |
|---|---|---|---|---|---|
| M01 | MapValues | `range`，无直接；输入可 `M ~map[K]V` | `lo.MapValues` | 2/2/1/1 | 暂缓：首批只做 Slice；未来可用 `(key,value)`，转换后无法保留输入具名 map 类型。 |
| M02 | Filter（Map） | `maps.Clone` + `maps.DeleteFunc` 或单循环 | `lo.PickBy`/`OmitBy` | 2/2/2/1 | 暂缓：非原地、高频和明显选择率收益均有证据时再做。 |
| M03 | Pick | 遍历指定 key，显式 comma-ok | `lo.PickByKeys` | 2/1/1/1 | 暂缓：缺失键、nil、重复请求键；按少量 key 查比扫描全表合适。 |
| M04 | Omit | `Clone` + 逐键 `delete` 或单循环 | `lo.OmitByKeys` | 2/1/2/1 | 标准：浅拷贝/原地边界显式；nil map `delete` 安全。 |
| M05 | Merge | `make` 新目标 + 按参数顺序 `maps.Copy` | `lo.Assign` | 2/1/2/1 | 标准：右侧覆盖、不深合并、不向 nil 目标写；配置递归逻辑保留。 |
| M06 | MergeWith | 无直接；通用冲突回调 | `lo.Assign` 仅右覆盖，`MapEntries` 不是冲突 resolver | 1/2/0/2 | 暂缓：决定冲突次序、是否可报错、nil 与返回新 map 契约。 |
| M07 | Invert | 无直接；`range` 交换 | `lo.Invert` | 1/1/0/2 | 排除：不做有损且冲突源无序的通用反转；业务明确报错或多值索引。 |
| M08 | ToSlice（Map） | `slices.Collect(maps.Values(m))`/`Keys`；自定义转换用循环 | `lo.MapToSlice` | 2/1/2/1 | 标准：只取键/值已有组合；需要确定顺序须显式排序。 |
| M09 | Entries | `maps.All` 提供不分配 pair slice 的 `Seq2` | `lo.Entries`（`[]Entry`）/`lo/it.Entries` | 2/1/2/1 | 标准：优先 pair 迭代器；物化结构由消费方决定。 |
| M10 | FromEntries | `maps.Collect/Insert` 接收 `Seq2`；pair slice 可用循环 | `lo.FromEntries` | 2/1/2/1 | 标准：碰撞按产出顺序后者覆盖，不引入公共 Entry 类型。 |
| M11 | ValuesBy | 无谓词版，`range` 过滤 | `lo.FilterValues` | 1/1/1/1 | 暂缓：与 map 过滤/变换重叠，无序。 |
| M12 | KeysBy | 无谓词版，`range` 过滤 | `lo.FilterKeys` | 1/1/1/1 | 暂缓：调用清晰；确需稳定序时客户手动排序。 |
| M13 | EqualFunc | `maps.EqualFunc` | 无需依赖 | 2/0/3/0 | 标准：可比较不同 value 类型，不重复封装。 |
| M14 | PickBy | `Clone` + `DeleteFunc` 或循环 | `lo.PickBy` | 2/1/2/1 | 排除：若将来批准 Map Filter，只保留一个正向谓词名字。 |
| M15 | OmitBy | `Clone` + `DeleteFunc`，或显式反转谓词 | `lo.OmitBy` | 2/1/2/1 | 排除：不同时暴露反向别名。 |
| M16 | Clone | `maps.Clone` | 无需依赖 | 3/0/3/0 | 标准：nil 保持 nil，非递归复制。 |
| M17 | Copy | `maps.Copy` | `lo.Assign` 是新输出，不同 | 3/0/3/0 | 标准：目标为已分配 map，浅层覆盖。 |
| M18 | Keys | `maps.Keys` + `slices.Collect/Sorted` | `lo.Keys`/`lo/it.Keys` | 3/0/3/0 | 标准：是否物化/排序由调用方决定。 |
| M19 | Values | `maps.Values` + `slices.Collect` | `lo.Values`/`lo/it.Values` | 3/0/3/0 | 标准：不承诺遍历次序。 |

### Generic Set 与其他容器

以下 `set` 为外部对标，不视作现有依赖。对于较少的调用点，先用局部 map。逐项「标准」指能力可直接用原生 map/内置/标准包，不建议再发布一个 Set 同名方法；不等于 Go 有标准 `Set[T]` 类型。

| ID | 函数 / 类型 | 标准库 / 现有能力 | 开源对标 | F/V/D/C | 决策与理由 |
|---|---|---|---|---|---|
| T01 | NewSet / Set[T] | 局部 `map[T]struct{}`；无零值可写的 Set 结构 | `set.NewSet` 等 | 2/2/1/2 | 暂缓：构造不是问题，拷贝及零值策略是新增维护成本。 |
| T02 | Add | `m[v]=struct{}{}`，m 须非 nil | `set.Add` | 3/0/3/0 | 标准：初始化 map 后直接赋值。 |
| T03 | Remove | `delete(m,v)` | `set.Remove` | 2/0/3/0 | 标准：删除缺失或 nil 安全。 |
| T04 | Contains | `_,ok:=m[v]` | `set.Contains` | 3/0/3/0 | 标准：成员判断。 |
| T05 | Len | `len(m)` | `set.Cardinality` | 3/0/3/0 | 标准：nil 长度 0。 |
| T06 | Clear | `clear(m)` | `set.Clear` | 2/0/3/0 | 标准：区分共享 alias 原地清除与替换字段。 |
| T07 | Values | `slices.Collect(maps.Keys(m))` | `set.ToSlice` | 2/0/2/0 | 标准：无序，需要时外部排序。 |
| T08 | Clone | `maps.Clone` | `set.Clone` | 2/0/3/0 | 标准：复制容器，指针成员不深拷贝。 |
| T09 | Equal | `maps.Equal` | `set.Equal` | 2/0/3/0 | 标准：遵循原生键语义，nil 和空 map 等同。 |
| T10 | Union | 新 map + `maps.Copy` | `set.Union` | 2/1/2/0 | 标准：目的 map 可写，无序；不公开类型。 |
| T11 | Intersect | 查表循环 | `set.Intersect` | 2/1/1/1 | 暂缓：先用短循环，需要时遍历较小集合。 |
| T12 | Difference | 查表循环 | `set.Difference` | 2/1/1/1 | 暂缓：先用局部 map，方向明确为 A 减 B。 |
| T13 | IsSubset | `len` 与短路查表循环 | `set.IsSubset` | 1/1/1/1 | 暂缓：等待集合同一抽象的调用证据。 |
| T14 | 并发 Set | `map` + 锁；`sync.Map` 不自动提供集合事务 | `set.NewSet` 默认线程安全 | 1/1/1/3 | 暂缓：需明确快照、锁粒度、跨集合操作再评估。 |
| T15 | Queue | slice/索引或 `container/list`，并非统一语义 | — | 1/0/1/2 | 排除：无已证实用途，背压/阻塞不应进入通用集合首期。 |
| T16 | Stack | slice + `append`/切片 | — | 1/0/2/1 | 排除：局部逻辑即可。 |
| T17 | Heap | `container/heap` 可提供优先队列语义 | — | 1/0/2/2 | 排除：无泛型 Heap 重建需求，直接标准库或业务实现。 |
| T18 | Tree | 无统一的树模型 | — | 1/0/0/3 | 排除：排序、索引、序列化和所有权差异大。 |

### Pointer / Optional

| ID | 函数 / 类型 | 标准库 / 现有能力 | 开源对标 | F/V/D/C | 决策与理由 |
|---|---|---|---|---|---|
| P01 | Deref | `*p`；需处理空时显式 `if` | `lo.FromPtr` 仅近似 | 2/0/3/0 | 标准：解引用和「缺失返回零」是不同语义。 |
| P02 | ValueOr | `if p == nil`；`cmp.Or` 不是指针 fallback | `lo.FromPtrOr` | 2/1/1/1 | 暂缓：若 DTO 场景重复出现只选这一种；fallback 参数会先求值，不能把显式零误当缺失。 |
| P03 | IsNil（指针） | `p == nil`；typed-nil 检查已有私有实现 | `lo.IsNil(any)` 更广 | 3/0/3/1 | 标准：指针原生判空；不导出反射接口工具。 |
| P04 | Map（指针） | 显式 nil 分支 + `new(transform(*p))` | 未核实对应公开 API | 1/1/1/1 | 暂缓：空回调影响、额外指针分配；少见时直接写。 |
| P05 | ToPtr | `new(value)` | `lo.ToPtr` | 3/0/3/0 | 标准：不再包一层。 |
| P06 | Ptr | `new(value)` | `lo.ToPtr` | 3/0/3/0 | 标准：同上，不引入别名。 |
| P07 | FromPtr | `if p == nil` + 零值或指针内容 | `lo.FromPtr` | 2/1/1/1 | 排除：静默覆盖缺失，无法区分 nil 和指向零值；真有重复再评审显式 ValueOr。 |
| P08 | Option[T] | `*T` 表示可空；`sql.Null[T]` 和协议 DTO 各处理边界 | 未核实 lo 有通用 `Option[T]` | 1/1/1/3 | 暂缓：先定零值应为 None、Some 零值、JSON 缺失/null（字段未出现时不会对该字段调用 UnmarshalJSON）与 SQL NULL，不一型通吃。 |

### Number / Math

| ID | 函数 | 标准库 / 现有能力 | 开源对标 | F/V/D/C | 决策与理由 |
|---|---|---|---|---|---|
| N01 | Sum | 普通循环；高精度 `math/big` | `lo.Sum` | 2/1/1/2 | 暂缓：整数溢出、浮点误差、单位需要明确；不推出隐式策略。 |
| N02 | Average | 无通用函数 | `lo.Mean` | 2/2/0/3 | 暂缓：空输入、整数截断或 float64 精度、溢出与 NaN；窄整数不能直接 `T(len)`。 |
| N03 | Clamp | 简单合法区间用内置 `min/max` | `lo.Clamp` | 2/1/2/1 | 标准：调用者验证 `min<=max`，浮点非有限值策略明确。 |
| N04 | Abs | `math.Abs(float64)` | 未核实通用 lo 版 | 2/1/2/2 | 标准：浮点用原生；不要把任意整数转 float，最小有符号整数无同类型绝对值。 |
| N05 | IsBetween | 直接比较或 `cmp` | — | 2/0/2/1 | 标准：按调用点选择闭区间或半开区间。 |
| N06 | Percentage | 无统一语义 | — | 1/0/0/2 | 排除：分母为零、单位（百分数或比例）、舍入规则属领域。 |
| N07 | Round | `math.Round/RoundToEven` | — | 2/0/3/0 | 标准：由调用方选择舍入规则和 NaN/Inf 处理。 |
| N08 | RoundTo | `strconv.FormatFloat` 仅格式化；`math.Round` 不解决十进制精度 | — | 2/1/1/3 | 暂缓：先有精度策略才考虑；禁止包装乘幂当成精确舍入。 |
| N09 | MinBy | `slices.MinFunc` + `cmp.Compare` | `lo.MinBy` | 2/0/2/1 | 标准：空输入先守卫；排序键昂贵则考虑显式单次扫描。 |
| N10 | MaxBy | `slices.MaxFunc` + `cmp.Compare` | `lo.MaxBy` | 2/0/2/1 | 标准：同 MinBy，平手保留首项可依原生语义。 |
| N11 | SumBy | 累加投影循环 | `lo.SumBy` | 2/1/1/2 | 暂缓：不先分配 Map 的中间 slice；与 Sum 一起审查溢出。 |
| N12 | AverageBy | 单次循环求和计数 | `lo.MeanBy` | 1/1/1/3 | 暂缓：与 Average 同样的返回类型与精度问题。 |

### Error

| ID | 候选能力 | 标准库 / 现有能力 | 开源对标 | F/V/D/C | 决策与理由 |
|---|---|---|---|---|---|
| E01 | 类型提取（AsType） | `errors.AsType` / `errors.As` | 无需依赖 | 3/0/3/0 | 标准：沿错误树获取匹配类型。 |
| E02 | 链检查 | `errors.Is`、`AsType`，单层 `Unwrap` | 无需依赖 | 3/0/3/0 | 标准：不用错误字符串判断。 |
| E03 | 多错误聚合 | `errors.Join` / 多 `%w` | 无需依赖 | 2/0/3/0 | 标准：`Join` 会忽略 nil，保留所有非空原因。 |
| E04 | 错误上下文 | `fmt.Errorf` `%w`；既有内部 `safeerr.Wrap` 负责敏感信息 | 无需依赖 | 3/0/3/0 | 标准：通用情况不加薄包装，敏感策略在既有组件内。 |
| E05 | 错误分类 | typed error/sentinel + `Is` / `AsType`；`config.Error` 示例 | — | 2/0/2/1 | 标准：类别定义在领域边界，不用泛用字符串分类器。 |
| E06 | 错误码映射 | 领域、HTTP/RPC 适配决定 | — | 2/0/0/3 | 排除：不把 HTTP/业务契约耦合进工具库。 |
| E07 | Must* | 可直接返回 error | `lo.Must` | 1/0/1/2 | 排除：不为可预期错误设计 panic 路径。 |
| E08 | 忽略/吞掉错误 | 显式处理或标注有意忽略 | `lo.Try` 等采用不同契约 | 1/0/1/2 | 排除：不要把错误折为静默零值或布尔值。 |

### Iter / Lazy

| ID | 函数 | 标准库 / 现有能力 | 开源对标 | F/V/D/C | 决策与理由 |
|---|---|---|---|---|---|
| I01 | MapSeq | `iter.Seq` + push 循环，无直接适配 | `lo/it.Map` | 2/2/1/1 | 暂缓：先拿到真实流式或中间分配收益。 |
| I02 | FilterSeq | 自然 `range`/`yield` 组合 | `lo/it.Filter` | 2/2/1/1 | 暂缓：验证早停传播和单次迭代源。 |
| I03 | Take | `range` + 用完即 `break` | `lo/it.Take` | 2/2/1/2 | 暂缓：`0` 不触碰源、负数策略、不预取下一项。 |
| I04 | Skip | `range` 计数后 `continue` | `lo/it.Drop` | 1/1/1/1 | 暂缓：只有组合序列出现才需要适配器。 |
| I05 | ReduceSeq | 扫描/累加循环 | `lo/it.Reduce` | 1/1/1/1 | 暂缓：终端操作，通常不改善短循环；无限流不应直接 fold。 |
| I06 | UniqueSeq | 无直接；局部 membership | `lo/it.Uniq` | 1/2/0/2 | 暂缓：历史 key 可能无限增长，且受 Go 键约束。 |
| I07 | ChunkSeq | `slices.Chunk` 仅输入 slice | `lo/it.Chunk` | 1/2/1/2 | 暂缓：一般序列需定缓存、尾块与取消语义。 |
| I08 | ToSlice | `slices.Collect`/`AppendSeq` | 无需依赖 | 3/0/3/0 | 标准：空序列 `Collect` 返回 nil，需要已知容量可先建目标。 |

### 后端辅助

| ID | 候选能力 | 标准库 / 现有能力 | 开源对标 | F/V/D/C | 决策与理由 |
|---|---|---|---|---|---|
| B01 | 环境变量及默认值 | `os.LookupEnv`、`Getenv`；已有 `config.EnvBinding` | — | 3/0/3/1 | 标准：显式决定「空」是否回退；配置优先级仍归 config。 |
| B02 | 字符串转数字 | `strconv.Atoi/ParseInt/ParseUint/ParseFloat` | — | 3/0/3/1 | 标准：指定位宽和基数并处理错误，不把非法数字折成 0。 |
| B03 | 数值安全收窄 | 普通转换前用 `math` 边界显式检查 | — | 2/1/1/2 | 暂缓：区别符号、宽度、浮点范围/舍入，无通用默认策略。 |
| B04 | 格式化（数值/时间/字符串） | `strconv.Format*`、`time.Format`、`fmt`、`strings` | lo 有部分字符串辅助 | 3/0/3/1 | 标准：展示、locale、时区由调用方决定。 |
| B05 | 时间区间 | `time.Time.Before/After/Compare` | — | 2/1/2/2 | 标准：明确调度时区、端点和日历/持续时间，不做万能 Between。 |
| B06 | 分页参数校验 | Gin bind / validator；offset 溢出需领域检查 | — | 2/2/1/2 | 暂缓：cursor/offset、页号基数、默认大小和总上限不同。 |
| B07 | 分页结果结构 | 业务 DTO 负责 JSON 与协议 | — | 2/0/0/3 | 排除：总数是否估算、空列表与 cursor 契约属于业务。 |
| B08 | URL Query | `net/url.Values/ParseQuery`；Gin `GetQuery/ShouldBindQuery` | — | 3/1/3/1 | 现有：Forge HTTP 用 Gin 绑定/读取，非 Gin 代码直接用 `net/url`；重复键和显式空值须明确。 |
| B09 | 文件名/路径安全 | `io/fs.ValidPath`、`filepath.IsLocal/Localize`、`os.OpenRoot` | — | 2/1/2/3 | 标准：区分词法校验与实际文件访问；不能把 `Clean/Join` 当安全边界，文件访问按平台/符号链接策略验证。 |
| B10 | 随机字符串 | `crypto/rand.Text`；固定格式用原生随机字节加明确编码 | `lo.RandomString` 是通用随机生成，不作为安全替代 | 2/0/3/1 | 标准：`Text` 安全但不承诺固定长度；不替换现有 32 十六进制字符请求 ID 约定。 |
| B11 | 安全随机数 | `crypto/rand.Int/Read` | 无需依赖 | 2/0/3/1 | 标准：区间和编码显式；不把非加密 PRNG 或取模作为安全替代。 |
| B12 | HTTP 状态码判断 | `net/http` 常量加区间判断 | — | 2/0/2/1 | 标准：是否接受 2xx 全范围由调用点明确，不统一成功响应。 |
| B13 | Context 辅助 | `context` deadline/cancel/cause；既有 `toolkit/logcontext` 负责关联 ID | — | 3/0/3/1 | 现有：领域关联 ID 直接复用；取消/超时用标准库，不加泛型 Context KV。 |
| B14 | 常见配置值校验 | `config.Validatable/FieldError`；Gin 的 DTO validator 属不同场景 | — | 3/1/3/1 | 现有：配置用 Config 扩展点，HTTP DTO 可用现有 Gin binding；不从工具库暴露 validator。 |
| B15 | 数据结构转换 | 显式类型映射、`encoding/json`、`slices`/`maps`；候选 Map 覆盖 slice 投影 | `lo.Map` 等仅部分重叠 | 3/0/2/3 | 排除：不提供反射式万能 DTO 拷贝或 JSON round-trip 强转；需要集合投影见 S01/S04。 |

业务权限、订单金额、租户过滤、状态机、统一响应、分页 SQL 均归业务或专门组件；不计作候选工具函数，不在本提案重新评估。

### 统计与重复度门槛

| 类别 | 候选数 | 自研 | 标准 | 现有 | 暂缓 | 排除 |
|---|---:|---:|---:|---:|---:|---:|
| Slice / 集合 | 41 | 8 | 19 | 0 | 12 | 2 |
| Map | 19 | 0 | 10 | 0 | 6 | 3 |
| Set 与容器 | 18 | 0 | 9 | 0 | 5 | 4 |
| Pointer / Optional | 8 | 0 | 4 | 0 | 3 | 1 |
| Number / Math | 12 | 0 | 6 | 0 | 5 | 1 |
| Error | 8 | 0 | 5 | 0 | 0 | 3 |
| Iter / Lazy | 8 | 0 | 1 | 0 | 7 | 0 |
| 后端辅助 | 15 | 0 | 8 | 3 | 2 | 2 |
| **合计** | **129** | **8** | **62** | **3** | **40** | **16** |

统计口径：每行一项，区分不同容器或不同语义的同名操作；别名按独立暴露可能性列行；Set 的构造与类型在同一行。3 项“现有”是沿用现有原生入口或组件（Gin Query、logcontext、配置/绑定校验），新增运行时依赖数为 **0**。每个拟进入 API 设计的候选，按顺序记录：**Go 1.26 文档 → 仓库已有 API/内部逻辑 → 当前依赖的原生能力 → 成熟开源对标 → 自研理由**。后续 PR 附同等对照与实际调用例；只节省一次简单循环、只改名字、标准库已够用、必须混入业务默认值或隐含可预期 panic 的候选不晋级。实际使用量和 Benchmark 只能在后续验证，不由本表代替。

## 6. 第一批建议与候选 API（待审批）

| 优先级 | `toolkit/collection` 候选 | 典型收益 |
|---|---|---|
| P0 | `Map`、`Filter` | DTO 投影和稳定筛选，为最常见的输入输出契约。 |
| P0 | `GroupBy`、`ToMap` | 按租户/主外键分桶或建立内存索引；业务仍负责选择键和处理需要拒绝的重复项。 |
| P0 | `Unique`、`UniqueBy` | 批量 ID、复合键去重，保序且不修改调用方数据。 |
| P1（同一首批提案） | `MapErr`、`FilterMap` | 批量解析首错返回；筛选与转换融合，减少中间容器。 |

目录建议（**仅提案，无 Go 文件产生**）：

```text
toolkit/collection/
  slice.go   # Map、MapErr、Filter、FilterMap、Unique、UniqueBy
  index.go   # GroupBy、ToMap（输入仍为 Slice）
```

```go
// Candidate signatures only; not an API commitment.
func Map[S ~[]E, E, R any](src S, fn func(E) R) []R
func MapErr[S ~[]E, E, R any](src S, fn func(E) (R, error)) ([]R, error)
func Filter[S ~[]E, E any](src S, keep func(E) bool) S
func FilterMap[S ~[]E, E, R any](src S, fn func(E) (R, bool)) []R
func GroupBy[S ~[]E, E any, K comparable](src S, key func(E) K) map[K]S
func ToMap[S ~[]E, E any, K comparable, V any](src S, pair func(E) (K, V)) map[K]V
func Unique[S ~[]E, E comparable](src S) S
func UniqueBy[S ~[]E, E any, K comparable](src S, key func(E) K) S
```

设计建议：

- 输出保持输入遍历顺序；`GroupBy` 只保证组内顺序，map 键无序。`Unique` / `UniqueBy` 保留首次；`ToMap` 暂建议**最后一个值覆盖**，与标准库 `maps.Insert` 的顺序语义一致。若索引必须唯一，在调用点验证或未来用明确报错的独立 API；不可在并行/乱序场景推导相同覆盖。建议不同时提供 `KeyBy` 等别名。
- 对所有成功返回切片的函数，建议 nil 输入返回 nil，非 nil 空输入返回非 nil 空切片，非 nil 输入但无匹配也返回非 nil 空切片；两个 map 输出建议即使空输入也返回可写空 map。单项按同一规则处理，`Unique` 不偷偷复用非空输入 backing array。需考虑 JSON `null` vs `[]`/`{}`。结果是浅层的独立容器；若元素含指针/map/slice，所指内容仍可能共享。
- 回调默认不携带下标、从头到尾，每个被访问的元素最多调用一次；回调不得在遍历时修改源，亦无并发安全承诺。`MapErr` 首错停止且返回 `(nil, wrappedErr)`，只用位置包装 `%w`，不记录或回显元素内容；`errors.Is/AsType` 仍可查根因，已经执行的回调副作用不会回滚。是否选择带下标回调（便于错误位置或索引）是审批事项，不加两套批量 API。回调非 nil 建议作为明确的**编程前置条件**，不在实现里主动 panic、吞错、也不把合法零值当失败；如果需要把 `nil` 视为普通可预期输入，须在 Phase 2 统一选带 `error` 的签名，不能在无错误返回的签名上承诺对 nil 诊断。
- `comparable` 允许部分含接口的类型实参；建议要求键是可用的原生 map 键，优先稳定、严格可比较且自反的键（ID、string、结构化值）。不使用反射为所有键兜底，不对 NaN 做暗中归一：NaN 键与自身不相等，会形成不同项且按原键重新查找不命中。需聚合 NaN 或混合动态键时，调用者先生成明确的等价键。本批不做 unsafe、反射 fallback、自动并行、后台任务。

## 7. 性能、边界与后续准入

- `Map/MapErr` 成功路径有确定 O(n) 扫描和输出长度，建议一次分配；首项/尾项失败应分别看内存成本。`Filter/FilterMap` 选择率未知，比较不预留、合理预留、按 n 预留；不要二次执行回调来计数。稀疏大输入避免把 n 容量长期保留在结果里。预分配上界只作 benchmark 假设，不做公开容量承诺。
- `Unique/UniqueBy` 预期 O(n) 常规散列，额外空间 O(不同键数) 加输出；预分配整个 n 的 map 可能在高重复时浪费，测试全重复/无重复/混合。`GroupBy` 不盲目以 n 预留外层 map（可能只有一组）；测试单组、多组和离散键。`ToMap` 在键接近全唯一时按 n 预留可避免扩容，在极高碰撞时先量化。禁止假定回调无副作用以改变求值次序。
- 未来 Set 若有可证需求，优先零值可用的 `struct` 包含 `map[T]struct{}`，`Add` 为指针接收者并惰性建表；nil 接收者不是正常零值，非线程安全；普通结构体赋值产生共享 map，不承诺深复制，`Clone` 才是独立集合，`Values` 无序。若希望可复制且独立，需要另定机制，不建议引入 copy-on-write。验证零值新增/删除/清空/集合运算与 map 基线的 B/op、allocs/op。
- 未来迭代器适配仅在有大小上限或流式效益时考虑，源提前停止、`yield(false)` 后永不再调用、空和单次消费、嵌套取消是必要测试内容；`UniqueSeq` 对不限流的内存增长须明确，`ChunkSeq` 需明确产物是否可保留、不复用缓冲造成隐式别名。
- 将来数值函数若重审，先确定空输入、除零、整数溢出的 error/range 策略、整数均值精度（例如 float64 不能精确代表所有超过 `2^53` 的整数）、NaN/Inf/负零以及截断/舍入；不要用含 string 的 `cmp.Ordered` 约束累加。
- 获批并在实现后：表驱动覆盖 nil/非 nil 空/单值、重复、顺序、具名 slice/元素/键、错误链和短路、大输入不改写原数据；用 Fuzz 对比简单参考循环，并验证稳定、幂等（对 `Unique`）、每个键唯一等属性。Benchmark 对比直接 `range`、候选 Toolkit、适当的标准组合；需对照 lo 时在隔离的 benchmark Module 固定 `v1.53.0`，不污染库依赖。覆盖不同大小（0/8/1k/100k）、选择率（0/10/50/100%）、重复分布、指针/值型和 selector 成本；报告 ns/op、B/op、allocs/op。按 AGENT 运行 format/vet/race/dev/build 基线，并按本任务加跑 cover/bench/Fuzz 和 Example。**本阶段没有生产实现和实测性能结果**。

### 不纳入首批的方向

不建 `pointer`、`number`、`helper`、`set`、`iter` 或通用 error 子包。Map 侧最值得复审的是 `MapValues` 与非原地过滤，但先看真实复用和选择率。`Reduce`、`Partition`、集合代数/Zip、流式适配、Option 和分页等暂缓；原样包装标准库的 Sort/Chunk/FindIndex/Flatten/Ptr/AsType 等直接用原生能力。权限、HTTP DTO、业务错误码、万能对象转换、Must 和吞错 API 不进入通用库。建议不为已有私有重复做跨包重构，避免将当前依赖图跟新工具包绑在一起。

## 8. 需要人工决定的事项

1. 是否批准首批 **8 个候选**进入 Phase 2？是否只先定 P0 的 6 个？不建议把 Map 侧/Set/迭代器提前加入首批。
2. `ToMap` 重复键用**最后写覆盖**，还是要求冲突时返回错误（会改变签名）？对关键实体索引推荐用明确报错的调用方式，不能不经评审混进默认行为。
3. 是否接受 nil/空区分，以及两个 map 输出始终可写的约定？是否将回调统一定义为不带下标、非 nil 前置条件，还是需要把 nil 当普通错误返回？
4. 是否接受 `MapErr` 遇首错返回 nil、不保留部分输出、错误附索引并保留原始链？是否需明确键可比较/自反作为使用前置条件？

## 9. 参考资料

2026-11-26 查阅：

- Go 官方：[Go 1.18](https://go.dev/doc/go1.18)、[1.21](https://go.dev/doc/go1.21)、[1.23](https://go.dev/doc/go1.23)、[1.26 Release Notes](https://go.dev/doc/go1.26)、[1.26 Release Blog](https://go.dev/blog/go1.26)、[泛型教程](https://go.dev/doc/tutorial/generics)、[语言规范：满足约束](https://go.dev/ref/spec#Satisfying_a_type_constraint)、[`go fix` modernizers](https://go.dev/blog/gofix)。
- Go 1.26.11 API（另用本地 `go doc` 交叉核对）：[`slices`](https://pkg.go.dev/slices@go1.26.11)、[`maps`](https://pkg.go.dev/maps@go1.26.11)、[`iter`](https://pkg.go.dev/iter@go1.26.11)、[`cmp`](https://pkg.go.dev/cmp@go1.26.11)、[`errors`](https://pkg.go.dev/errors@go1.26.11)、[`reflect`](https://pkg.go.dev/reflect@go1.26.11)、[`crypto/rand.Text`](https://pkg.go.dev/crypto/rand@go1.26.11#Text)、[`os.Root`](https://pkg.go.dev/os@go1.26.11#Root)、[`path/filepath`](https://pkg.go.dev/path/filepath@go1.26.11)。
- lo：[GitHub](https://github.com/samber/lo)、[发布标签 v1.53.0](https://github.com/samber/lo/releases/tag/v1.53.0)、[标签源码](https://github.com/samber/lo/tree/v1.53.0)、[官方文档](https://lo.samber.dev/)、[仓库元数据](https://api.github.com/repos/samber/lo)。
- Set 对照：[golang-set v3.0.0](https://github.com/deckarep/golang-set/tree/v3.0.0)、[标签许可证](https://github.com/deckarep/golang-set/blob/v3.0.0/LICENSE)、[仓库元数据](https://api.github.com/repos/deckarep/golang-set)。读取外部源码用于比较，没有引入项目依赖。
