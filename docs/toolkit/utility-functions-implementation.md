# Toolkit Collection：实施与验收记录

2026-11-26 · `go1.26.11 darwin/arm64` · Apple M4。

[调研](utility-functions-research.md)比较了 129 项候选，首批只实施 [已确认的 8 项](utility-functions-api-design.md)。输出为独立的 `github.com/RongStudy/forgeGo/toolkit/collection` 包，只依赖标准库；不改变 Forge、Config、Logger、Database 或 Redis，不修改 `go.mod`、`go.sum`。

## 交付文件

| 路径 | 内容 |
|---|---|
| `toolkit/collection/doc.go`、`slice.go`、`index.go` | 包契约与 `Map`、`MapErr`、`Filter`、`FilterMap`、`Unique`、`UniqueBy`、`GroupBy`、`ToMap` 实现。 |
| `toolkit/collection/slice_test.go`、`index_test.go` | 公开 API 测试、输入隔离、错误链、Go map 边界，以及 `FuzzUnique`、`FuzzToMap`。 |
| `toolkit/collection/benchmark_test.go`、`example_test.go` | 全部八项的 benchmark 和可执行 GoDoc 示例。 |
| [`toolkit/collection/README.md`](../../toolkit/collection/README.md)、根 [`README.md`](../../README.md)、[`docs/README.md`](../README.md) | 调用说明、包索引和文档入口。 |
| 本记录、[`utility-functions-api-design.md`](utility-functions-api-design.md) | 验收与批准状态。调研报告保留原始候选记录。 |

## 实际执行

| 命令 | 结果 |
|---|---|
| `go version` | `go1.26.11 darwin/arm64`。 |
| `gofmt -w toolkit/collection`、`make check` | 全仓格式检查、普通/dev `vet`、普通/dev 测试、两组 race、两种构建、生产依赖与符号审计通过。 |
| `go test -cover ./...` | 通过，**Collection 语句覆盖率 100.0%**（不是全仓覆盖率）。 |
| `go test -v -run '^Example' ./toolkit/collection` | 8 个示例通过。 |
| `go test ./toolkit/collection -run '^$' -fuzz '^FuzzUnique$' -fuzztime=4s -parallel=2` | 通过，773,544 次执行，无失败输入。 |
| `go test ./toolkit/collection -run '^$' -fuzz '^FuzzToMap$' -fuzztime=4s -parallel=2` | 通过，653,474 次执行，无失败输入。 |
| `go test -bench=. -benchmem ./...` | 默认时长的完整 benchmark 扫描通过，代表性结果见下。 |
| `go mod verify` | 通过；与工作开始前的文件校验和一致。 |

本次是纯集合新增，不启动 MySQL/Redis 来运行可选外部服务测试。Collection 无外部环境要求。

## Benchmark：内存策略与取舍

以下是本机一次完整默认时长测量的代表数据，不构成跨平台保证。直接循环基线执行同类操作；标准库对照为 `Clone` 后按反谓词 `DeleteFunc`，以避免原地改输入。未跑 lo 的性能对照：它只用于 API 调研，直接循环与标准库已能回答本次的分配策略问题。

| 场景 | 写法 | ns/op | B/op | allocs/op |
|---|---|---:|---:|---:|
| `Map`，1,024 项 | Collection / 直接循环 | 744.8 / 708.3 | 8,192 / 8,192 | 1 / 1 |
| `MapErr`，1,024 项 | 成功 / 首项失败 / 末项失败 | 1,836 / 733.5 / 2,689 | 8,192 / 8,276 / 8,284 | 1 / 3 / 4 |
| `Filter`，65,536 项，0% 命中 | Collection / Clone+DeleteFunc | 124,754 / 143,180 | 0 / 524,289 | 0 / 1 |
| `Filter`，65,536 项，10% 命中 | Collection / Clone+DeleteFunc | 122,093 / 149,216 | 185,592 / 524,289 | 17 / 1 |
| `Filter`，65,536 项，100% 命中 | Collection / Clone+DeleteFunc | 269,352 / 121,847 | 2,512,155 / 524,289 | 26 / 1 |
| `FilterMap`，65,536 项，50% 命中 | 融合 / Filter 后 Map | 96,872 / 112,242 | 1,160,445 / 1,422,589 | 23 / 24 |
| `Unique`，65,536 项、128 键 | Collection / 直接循环 | 240,062 / 237,700 | 11,392 / 11,392 | 19 / 19 |
| `UniqueBy`，65,536 项、128 键 | Collection / 直接循环 | 258,195 / 250,486 | 13,432 / 13,432 | 19 / 19 |
| `GroupBy`，65,536 项、128 组 | Collection / 直接循环 | 617,252 / 605,767 | 1,066,429 / 1,066,428 | 1,293 / 1,293 |
| `ToMap`，65,536 项、128 键 | Collection / 直接循环 | 508,509 / 524,397 | 9,544 / 9,544 | 13 / 13 |

`Map` 预分配一个输出，`MapErr` 首项失败也有预分配代价。过滤采用单次回调、按需追加，避免为无匹配或稀疏结果先复制完整输入；高命中率下分配增长更昂贵，已知命中率接近 100% 的热点可选择上述标准库组合或在业务侧按已知规模分配。去重与建索引不按输入长度预留整个表，有利于大量重复的输入；全部唯一的热点可按调用场景预分配。不以单次耗时差作普遍提速承诺。

## 最终审查

- 8 个公开函数均有 GoDoc、单测、示例和性能基准。具名切片在同类型结果中保留，换类型时返回普通切片；结果不写入输入，引用成员不深拷贝。
- 不重复封装排序、分块、查找等标准库能力。Set、通用 Map 输入变换、Iterator、Optional 和数值辅助仍未纳入，不把调研候选当成待实现承诺。
- 不使用反射、unsafe、后台 goroutine、全局状态或第三方运行时依赖。不为 nil 回调或不可哈希的接口键提供检查/恢复；文档明确其为调用前置条件。没有给出输出容量、map 遍历顺序或并发写入保证。
- 没有提交、推送或发布版本。
