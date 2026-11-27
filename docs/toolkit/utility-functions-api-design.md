# Toolkit Collection：首批 API 设计

- 日期：2026-11-26。
- 状态：**经用户确认进入实施，以下八个 API 已实现。** [使用说明](../../toolkit/collection/README.md) · [验收记录](utility-functions-implementation.md)
- 依据：[Phase 0–1 调研报告](utility-functions-research.md)、[任务与审批门禁](../COMMON_TOOL_FUNC.md)、[项目实施约束](../../AGENT.md)。
- 模块：`github.com/RongStudy/forgeGo`；最低 Go `1.26.0`，开发与验证工具链 `go1.26.11`。

## 1. 范围与包结构

首批实现八个切片操作：`Map`、`MapErr`、`Filter`、`FilterMap`、`GroupBy`、`ToMap`、`Unique`、`UniqueBy`。只新增一个公共包 `github.com/RongStudy/forgeGo/toolkit/collection`，仅用标准库。不调整现有 Toolkit/Forge API，不将已有组件重构成调用这个包，也不增加 CLI 或后台任务。

```text
toolkit/collection/
├── doc.go                  # 包约定：nil、浅拷贝、回调与键语义
├── slice.go                # 转换、过滤、去重
├── index.go                # 分组与索引（输入为切片）
├── slice_test.go           # 单元和性质测试
├── index_test.go           # 单元和性质测试
├── benchmark_test.go       # 性能和内存分配对照
├── example_test.go         # 八个 API 的可执行示例
└── README.md               # 调用方式与适用边界
```

不实现 Find、Chunk、Flatten、Sort 等已有可用标准库组合的操作；不加 Map 输入变换、Set、集合代数、迭代器、Optional 或数值子包。`KeyBy`、`Reject` 等别名、带下标或就地修改的变体均不在本批。

## 2. 正式签名

```go
func Map[S ~[]E, E, R any](src S, transform func(E) R) []R
func MapErr[S ~[]E, E, R any](src S, transform func(E) (R, error)) ([]R, error)
func Filter[S ~[]E, E any](src S, keep func(E) bool) S
func FilterMap[S ~[]E, E, R any](src S, transform func(E) (R, bool)) []R
func GroupBy[S ~[]E, E any, K comparable](src S, key func(E) K) map[K]S
func ToMap[S ~[]E, E any, K comparable, V any](src S, pair func(E) (K, V)) map[K]V
func Unique[S ~[]E, E comparable](src S) S
func UniqueBy[S ~[]E, E any, K comparable](src S, key func(E) K) S
```

`S ~[]E` 接受原生及具名切片，例如 `type Users []User`。保持元素类型的操作返回 `S`（`GroupBy` 的分组值也为 `S`）；转换元素类型的操作统一返回 `[]R`，即便 `R` 恰与 `E` 相同也不会推断为原来的具名切片。Map 输出均为普通 Go map，不引入包装类型。`comparable` 只约束实际参与去重或查表的类型；`UniqueBy`、`GroupBy`、`ToMap` 的元素可以含 map 等不可比较字段。调用示例优先依赖类型推断；空输入用已定型的 nil 或空切片测试，而不是要求从无类型 `nil` 推断 `S`。

## 3. 行为契约

| 函数 | 结果与顺序 | 单次遍历的回调行为 |
|---|---|---|
| `Map` | 每个输入元素对应一个输出元素，位置一一对应。 | 每个元素调用一次。 |
| `MapErr` | 成功与 `Map` 同序；失败返回 `(nil, err)`，没有部分切片。 | 按顺序调用；在第一个非 nil error 处立即停止。 |
| `Filter` | 只保留 `keep == true` 的原元素，保持相对顺序。 | 每个元素调用一次。 |
| `FilterMap` | 只收录回调第二返回值为 `true` 的转换值，保持相对顺序。合法零值也可以收录。 | 过滤与转换共用一次回调；不生成中间切片。 |
| `GroupBy` | 同键元素进入同一组，保留组内相对顺序及重复元素；不保证 map 键遍历顺序。 | 每个元素调用一次键选择器。 |
| `ToMap` | 回调同时给出键和值。按切片顺序写入，**相等键的最后一个值覆盖之前的值**，即使它是零值；不保证 map 键遍历顺序。 | 每个元素调用一次，包括会被后续覆盖的元素。 |
| `Unique` | 对整个切片去重（不限相邻项），对相等元素**保留第一次出现的值**及其相对顺序。 | 无回调。 |
| `UniqueBy` | 对选择键去重，对相等键**保留第一次出现的原元素**及其相对顺序。 | 键选择器每个元素调用一次，包括重复元素。 |

例如，`ToMap` 处理 `a:1, b:2, a:0` 得到 `a:0, b:2`；`UniqueBy` 用相同输入按键去重得到 `a:1, b:2`。`ToMap` 不验证业务唯一性；需要拒绝重复数据的调用点应明确检查并返回错误，不在本批引入隐式策略开关。

### 3.1 nil、空和所有权

- 对所有返回切片的函数：有效输入为 nil 切片时成功返回 nil；有效输入为非 nil 空切片时成功返回非 nil 的空切片。`Filter`/`FilterMap` 没有命中时，若输入非 nil，也返回非 nil 空切片。nil 与空可能分别编码为 JSON `null` 与 `[]`；这是保留该区别的原因。
- `GroupBy` 和 `ToMap` 总是返回新建、可写且非 nil 的 map；nil 或空输入返回可写空 map。`GroupBy` 不产生空组。
- 零元素时回调不执行。单元素走同一契约：`Filter`/`FilterMap` 可以丢弃，`MapErr` 可以失败，两个 `Unique` 成功保留一个元素。
- 函数不写输入或递归修改其元素。任何包含元素的输出切片都不与原切片共用 backing array，包括全量命中的过滤、无重复的去重及每个分组；调用者可独立修改输出槽位。**不是深拷贝**：指针、map、slice 或其他引用成员的内容仍可能共享，且调用者的回调本身也可以返回引用。`len` 有契约，容量、分配次数和容量增长方式不属于公开 API。

### 3.2 回调、错误与键

- 所有要求回调的函数均以 **非 nil 回调为调用前置条件**，不提供默认回调，不使用 `panic` 显式拒绝普通业务错误，也不承诺在传入 nil 回调时诊断或恢复。注入回调时调用方应先验证它。对有效调用，每次回调同步执行、不传下标、不并行；回调不可在遍历时修改输入。调用方自行同步并发读写，自己的回调 panic 不被拦截。
- `MapErr` 将首个非 nil 错误用 `fmt.Errorf("collection.MapErr: index %d: %w", i, err)` 包装，`i` 为**零基输入下标**；成功返回 `err == nil`。调用者可以用 `errors.Is`、`errors.AsType` 或 `errors.Unwrap` 检查原因；不依赖错误字符串分类。包装不添加元素内容，不记录日志，也不保证脱敏回调自己返回的错误。失败不会撤销已执行的回调或其副作用。没有额外导出的错误类型或 sentinel。
- `Unique`、`UniqueBy`、`GroupBy`、`ToMap` 使用 Go 原生 map 的键相等规则。前置条件是运行时的值可作为原生 map 键，包括接口内部的动态值与含接口的聚合字段；`comparable` 不能静态拦住所有不可哈希值。这里不加反射检查或 recover。应优先用 ID、字符串、整数等稳定的键；使用接口键时由调用者确保动态值合法。
- 有意保留非自反键的标准行为：NaN 与自身不相等，所以不同输入中的 NaN 不合并，以 NaN 回查不会命中，`GroupBy`/`ToMap` 可出现多个 NaN 项。`+0` 与 `-0` 按原生相等。只承诺 `ToMap` 相等键的值覆盖，不承诺等价键的底层表示。业务想合并 NaN 时，先把它投影为有明确等价规则的键。

## 4. 实现与性能边界

- 用同步循环处理，不引入反射、unsafe、额外第三方依赖、并行调度或 goroutine。不同输入长度与选择率只影响内部容量策略，不改变回调顺序和次数。
- `Map`/`MapErr` 成功路径按长度分配；`Filter`/`FilterMap` 用一次遍历追加，避免为了数出精确容量重复回调。对稀疏结果，没有基准支持时不盲目保留整个输入长度的容量。
- 散列操作在通常键成本下预期线性遍历：`Unique`/`UniqueBy` 的额外成员表随不同键增长；`GroupBy` 的桶切片合计包含所有元素；`ToMap` 的结果空间按不同键增长。具体预分配上限在 benchmark 后决定，不作为 API 保证；键哈希和回调开销不含在该预期中。

## 5. 实现后的验收计划（本阶段未执行）

| 检查 | 必测项 |
|---|---|
| 八个函数的行为 | 正常、nil、非 nil 空、单项、重复、全匹配/零匹配、合法零值、输入与输出独立性、具名切片/元素/键、可推断类型。 |
| 错误与回调 | `MapErr` 第一个、中间、最后一个出错；零基下标，`Is`/`AsType` 保留错误链，无部分结果，失败元素之后不执行；其余回调的次数和顺序；空输入不执行回调。 |
| 分组、索引、去重 | 组内顺序，输出 map 可写，重复键的首次保留与末次覆盖差异；NaN 独立计数与原生不命中，`+0/-0` 相等；不依赖 map 迭代顺序。 |
| 性质测试与示例 | `Unique` 对普通整数键稳定且幂等，`UniqueBy` 保留首次，`ToMap` 与简单循环结果一致；对稳定去重和索引至少各增加一个参考实现对照 Fuzz；八个函数各有可执行 `Example`。 |
| 性能 | 比较普通循环与 Toolkit，适用时对照同语义的标准组合及隔离 Module 中的 `samber/lo`。覆盖小/大输入、不同选择率和重复率，记录 `ns/op`、`B/op`、`allocs/op`，不预先声明性能胜出。 |

实现与测试完成后运行 `gofmt`、`make check`（vet、普通/dev 测试和 race、双构建及生产依赖审计）、`go test -cover ./...`、`go test -bench=. -benchmem ./...`，并为新增 Fuzz 入口实际运行有界 fuzz。示例和工具库的公开索引留到后续文档阶段更新。

## 6. 审批记录

Phase 2 交付后，用户指示“继续”，按首批 8 项及上述契约进入 Phase 3。更多函数、签名变更或不同默认语义不包含在本次确认中。
