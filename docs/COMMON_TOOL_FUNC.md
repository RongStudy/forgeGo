# Forge Toolkit 通用工具函数调研与建设 Prompt

你是一名资深 Go 基础设施库架构师，负责为当前项目 Forge + Toolkit 设计并建设一套长期可维护的通用工具函数库。

请结合项目现有架构、Go 1.26 特性、Go 标准库和成熟开源项目，系统收集后端开发中经常重复编写的工具函数，筛选真正有价值的功能，并以 Go 泛型为主要实现手段。

**核心目标：减少业务项目重复造轮子、提高代码复用率，同时避免建设一个功能臃肿、重复封装标准库的 Utils 大杂烩。**

本任务必须遵循严格的分阶段工作流程：**先调研、形成报告、提交人工评审；得到明确批准后，才允许设计最终 API 和编写代码。**

---

# 一、项目现状与强制约束

当前项目：

- 项目名称：Forge + Toolkit。
- 项目定位：长期维护、可复用的 Go 后端开发基础设施。
- Toolkit：独立可使用的基础设施组件和通用工具库。
- Forge：基于 Gin 的应用框架，负责应用装配、Module 生命周期和基础设施集成。
- Go 最低版本：Go 1.26.0。
- 开发、CI 和构建基准：Go 1.26.11。
- `go.mod`：声明 `go 1.26.0`，根模块建议使用 `toolchain go1.26.11`。

必须遵守：

1. 不开发 CLI，不增加独立二进制。
2. 所有工具函数必须以 Go Package 形式提供。
3. 业务项目通过 Go Modules 引入。
4. 优先采用 Go 标准库、泛型、迭代器等现有能力。
5. 不为了使用泛型而使用泛型；简单逻辑优先采用普通函数。
6. 不重复实现标准库已有且足够好用的功能。
7. 不为了工具函数而引入大型第三方依赖。
8. 不使用 `panic` 处理普通业务错误。
9. 不创建没有必要的后台 Goroutine。
10. 所有公开 API 必须有 GoDoc 注释、明确的边界行为和测试。
11. 不影响 Toolkit 现有 Config、Logger、Database、Redis 等组件。
12. 先检查现有仓库和已有代码，禁止覆盖已经实现的功能。

---

# 二、调研资料与对标项目

开始编码之前，必须先研究以下资料。

## 2.1 Go 官方资料

以 Go 1.26 官方文档为准：

- Go 1.26 Release Notes：https://go.dev/doc/go1.26
- Go 1.26 Release Blog：https://go.dev/blog/go1.26
- slices：https://pkg.go.dev/slices
- maps：https://pkg.go.dev/maps
- iter：https://pkg.go.dev/iter
- cmp：https://pkg.go.dev/cmp
- errors：https://pkg.go.dev/errors
- reflect：https://pkg.go.dev/reflect
- Go 泛型设计：https://go.dev/doc/tutorial/generics

重点研究以下能力：

### Go 泛型

包括：

- 类型参数和类型约束。
- `any`、`comparable`。
- `~` 底层类型约束。
- Union Type。
- 自定义类型约束。
- 多类型参数。
- 泛型函数和泛型类型。
- 泛型与接口组合。
- 自定义泛型数据结构。

### Go 1.26 新特性

必须识别真正适合工具库使用的特性：

1. `new(expr)`：允许使用表达式初始化指针指向的值。
2. 泛型类型参数约束自引用能力。
3. `errors.AsType[E]`：泛型、类型安全的错误提取。
4. `reflect.Type`、`reflect.Value` 新增的迭代器接口。
5. `go fix` 新增的代码现代化检查能力。

注意：

Go 1.26 的泛型语法并不是发生了全面变化。不要把早期版本就有的泛型能力错误描述为 Go 1.26 新特性。必须区分：

- Go 1.18 引入的泛型。
- Go 1.21 引入的标准库 slices、maps、cmp 等泛型能力。
- Go 1.23 引入的 iter 和 range over function。
- Go 1.26 真正新增的语言和标准库能力。

## 2.2 成熟开源工具库

重点研究：

**samber/lo**

GitHub：https://github.com/samber/lo

文档：https://lo.samber.dev/

这是本次调研的重要参考项目。

重点研究其以下能力：

- Map
- Filter
- Reject
- Reduce
- GroupBy
- Flatten
- Chunk
- Uniq
- UniqBy
- Find
- FindOrElse
- Contains
- Every
- Some
- Partition
- Zip
- Unzip
- MapValues
- PickBy
- OmitBy
- ToPtr
- FromPtr

但不得直接复制整个 samber/lo，也不得默认引入它作为 Forge 的运行时依赖。

请逐项判断：

1. 标准库是否已经提供类似实现？
2. samber/lo 是否提供更好的抽象？
3. 是否值得在 Forge 内部实现？
4. 是否应该直接使用原生 API？
5. 是否应该放到未来版本？
6. 是否存在边界条件、性能或 API 设计方面的问题？

其他有价值的项目也可以补充，但必须核实项目维护情况、许可证及 Go 版本兼容性。

---

# 三、需要重点收集的工具函数

请按照下面的分类进行系统调研。

这些是候选方向，不代表所有函数都必须实现。请根据实际价值进行筛选。

## 3.1 Slice / 集合工具

这是第一优先级。

重点考虑：

| 函数 | 用途 |
|---|---|
| Map | 将一个 Slice 转换成另一种类型 |
| MapErr | 转换过程中允许返回 error |
| Filter | 根据条件过滤元素 |
| FilterMap | 过滤并转换元素 |
| Reject | 排除满足条件的元素 |
| Reduce | 聚合 Slice |
| Find | 查找第一个符合条件的元素 |
| FindIndex | 查找元素下标 |
| Any | 是否至少存在一个满足条件的元素 |
| All | 是否全部满足条件 |
| GroupBy | 根据 Key 对元素分组 |
| GroupByMap | 分组并转换元素 |
| ToMap | 将 Slice 转换成 Map |
| Unique | 去重并保留首次出现的元素 |
| UniqueBy | 按指定 Key 去重 |
| Chunk | 将 Slice 分割为指定大小的多个分组 |
| Flatten | 扁平化一层嵌套 Slice |
| Partition | 将 Slice 分为满足和不满足条件的两组 |
| Difference | 差集 |
| Intersect | 交集 |
| Union | 并集 |
| CountBy | 统计满足条件的元素数量 |
| CountByKey | 按 Key 统计元素数量 |
| SortBy | 根据指定字段排序 |
| Zip | 将两个 Slice 配对 |
| Unzip | 将配对数据拆开 |

设计要求：

- 尽量使用 `S ~[]E` 保留调用方 Slice 的底层类型。
- 尽可能使用 `comparable` 约束减少不必要的回调函数。
- 对不能直接比较的结构体，提供显式的 Key Selector 或 Comparator。
- 默认不修改调用方原始 Slice。
- 如果提供原地修改版本，必须明确标注 `InPlace` 或 `Mutable`。
- `Unique` 必须明确是否保留元素原始顺序。
- `Chunk` 必须明确处理非法 size 的方式。
- `GroupBy` 必须说明 Map 遍历顺序不保证稳定。
- 对 nil Slice、空 Slice 和只有一个元素的 Slice，必须有明确语义。

不要为了函数数量而重复实现：

- `slices.Contains`
- `slices.Sort`
- `slices.SortFunc`
- `slices.Clone`
- `slices.Compact`
- `slices.Delete`
- `slices.Reverse`
- `slices.Concat`
- `slices.Equal`
- `slices.Min`
- `slices.Max`
- `slices.BinarySearch`

如果标准库已经提供，就在业务代码中直接使用标准库。

## 3.2 Map 工具

重点考虑：

| 函数 | 用途 |
|---|---|
| MapValues | 转换 Map 的 Value |
| Filter | 根据条件过滤 Map |
| Pick | 只保留指定 Key |
| Omit | 排除指定 Key |
| Merge | 合并多个 Map |
| MergeWith | 合并时自定义 Key 冲突处理 |
| Invert | Key 和 Value 互换 |
| ToSlice | Map 转成 Slice |
| Entries | 转为 Key-Value 对 |
| FromEntries | 从 Key-Value 对创建 Map |
| ValuesBy | 按条件提取 Value |
| KeysBy | 按条件提取 Key |
| EqualFunc | 使用自定义比较函数比较 Map |

设计要求：

- Map Key 必须满足 `comparable`。
- 明确多个 Map 出现相同 Key 时的覆盖优先级。
- 不要假定 Map 遍历顺序稳定。
- 如果需要稳定输出，单独提供排序接口。
- 不应把标准库 `maps.Clone`、`maps.Copy`、`maps.Keys`、`maps.Values` 再包装成一层没有价值的 API。
- 只在确实改善调用体验时提供自定义能力。

## 3.3 Generic Set

评估是否建立通用 Set：

```go
type Set[T comparable] struct {
    // ...
}
```

候选 API：

```go
NewSet[T comparable](values ...T)

Add(value T)
Remove(value T)
Contains(value T) bool
Len() int
Clear()
Values() []T
Clone() Set[T]
Equal(other Set[T]) bool
Union(other Set[T]) Set[T]
Intersect(other Set[T]) Set[T]
Difference(other Set[T]) Set[T]
IsSubset(other Set[T]) bool
```

要求：

- Zero Value 应当可以正常使用。
- 使用 `map[T]struct{}` 实现。
- 默认不提供线程安全保证。
- 如果需要并发版本，单独评估是否值得实现。
- 明确 Values 返回顺序不保证稳定。
- 提供单元测试和 Benchmark。

不要无意义地开发 Queue、Stack、Heap、Tree 等复杂数据结构。这些功能只有在实际业务场景证明有价值后，才能纳入 Toolkit。

## 3.4 Pointer / Optional 工具

重点评估指针操作的常用性。

候选函数：

- Deref：解引用指针。
- ValueOr：指针为空时返回默认值。
- IsNil：判断指针是否为空。
- Map：将 `*T` 转换为 `*U`。

特别注意：

Go 1.26 已支持：

```go
age := new(18)
name := new("Alice")
enabled := new(true)
```

因此，不要为了提供 `ToPtr`、`Ptr` 而重复封装 `new(value)`。

还需要判断 `Option[T]` 是否有实际价值。

如果考虑 Optional 类型，必须明确：

- 零值语义。
- 有值和无值的区分。
- JSON 序列化与反序列化。
- 数据库 NULL 的处理。
- 与普通 `*T` 的区别。
- 是否会增加业务代码复杂度。

没有明确收益时，不实现 Optional。

## 3.5 Number / Math 泛型工具

评估常见数值计算是否值得封装：

- Sum。
- Average。
- Clamp。
- Abs。
- IsBetween。
- Percentage。
- Round。
- RoundTo。
- MinBy。
- MaxBy。
- SumBy。
- AverageBy。

要求：

- 数值约束使用合适的类型集合。
- 优先使用标准库 `cmp` 以及内置 `min`、`max`。
- 明确整数溢出、除零、浮点 NaN、Inf 和精度问题。
- 不提供容易产生歧义的隐式类型转换。
- `Average` 必须明确整数输入的返回类型和精度策略。
- 不要为了几行代码封装普通数学运算。

## 3.6 Error 工具

重点研究 Go 原生错误处理机制。

尤其注意 Go 1.26：

```go
if pathErr, ok := errors.AsType[*fs.PathError](err); ok {
    // ...
}
```

评估以下工具是否还有必要：

- 错误类型提取。
- 错误链检查。
- 多错误聚合。
- 错误上下文包装。
- 错误分类。
- 错误码映射。

要求：

- 优先直接使用 `errors.Is`、`errors.AsType`、`errors.Join`。
- 不重复封装 `%w`。
- 不提供吞掉错误的通用函数。
- 不提供默认 panic 的 Must 系列 API。
- 不用错误字符串比较代替类型或 sentinel 判断。

## 3.7 Iter / Lazy 工具

研究 Go 标准库 `iter.Seq` 和 `iter.Seq2`。

考虑是否提供：

- MapSeq。
- FilterSeq。
- Take。
- Skip。
- ReduceSeq。
- UniqueSeq。
- ChunkSeq。
- ToSlice。

设计目标：

- 尽量延迟计算。
- 避免不必要的中间 Slice 分配。
- 支持提前终止迭代。
- 正确处理迭代器停止语义。
- 不在迭代器内部偷偷创建 Goroutine。
- 不把简单循环强制改造成复杂迭代链。

如果普通 Slice 函数已经足够清晰，不要为了使用 Iterator 而增加额外 API。

## 3.8 常见后端开发辅助函数

除了泛型集合，还要检查实际 Go 后端项目中重复出现的纯工具逻辑：

- 环境变量读取及默认值。
- 字符串转数字及安全转换。
- 数字、时间和字符串格式化。
- 时间区间判断。
- 分页参数边界检查。
- 分页结果结构。
- URL Query 参数处理。
- 文件名和路径安全处理。
- 随机字符串及安全随机数。
- HTTP 状态码判断。
- Context 相关辅助。
- 常见配置值校验。
- 常见数据结构转换。

对于这些功能，必须优先判断标准库或现有组件是否已经覆盖。

不要把业务规则放到通用工具库中。例如：

- 用户权限判断。
- 订单金额计算。
- 租户数据过滤。
- 业务状态转换。
- API 统一响应格式。
- 具体业务的分页 SQL。

这些应该留在业务层或对应 Toolkit 组件中。

---

# 四、必须建立标准库重复度检查机制

这是本任务最重要的约束之一。

每个准备实现的函数，都必须先检查标准库是否已经提供等价能力。

推荐检查顺序：

1. Go 标准库。
2. 当前项目已有 Package。
3. 当前已引入的第三方依赖。
4. 成熟的开源通用库。
5. 最后才考虑自行实现。

请建立函数评估表：

| 函数 | 所属分类 | 标准库是否提供 | 开源库是否提供 | 是否值得自研 | 决策原因 |
|---|---|---|---|---|---|
| Map | Slice | 否 | samber/lo | 是 | 高频通用操作 |
| Filter | Slice | 否 | samber/lo | 是 | 高频通用操作 |
| Contains | Slice | 是 | samber/lo | 否 | 使用 slices.Contains |
| Clone | Map | 是 | samber/lo | 否 | 使用 maps.Clone |
| Ptr | Pointer | Go 1.26 已支持 | samber/lo | 否 | 使用 new(value) |
| AsType | Error | 是 | 标准库 | 否 | 使用 errors.AsType |

必须为每个候选函数提供明确的取舍结论。

禁止为了形成一个庞大的函数清单而全部实现。

---

# 五、API 与 Package 调研方向

在调研阶段，可以提出建议的 Package 结构和候选 API，但这些都只是待评审方案，不是已经批准的最终设计。

建议考虑：

```text
toolkit/
├── collection/
│   ├── slice.go
│   ├── map.go
│   ├── set.go
│   └── iter.go
│
├── pointer/
│   └── pointer.go
│
├── number/
│   └── number.go
│
└── helper/
    ├── string.go
    ├── time.go
    └── env.go
```

以上只是参考结构。请根据调研结果决定是否需要这些 Package。

建议调用示例：

```go
ids := collection.Map(users, func(user User) int64 {
    return user.ID
})

activeUsers := collection.Filter(users, func(user User) bool {
    return user.Active
})

groups := collection.GroupBy(users, func(user User) string {
    return user.Department
})

batches, err := collection.Chunk(users, 100)
if err != nil {
    return err
}

set := collection.NewSet(ids...)
if set.Contains(1001) {
    // ...
}
```

调研报告中可以提供候选函数签名，但不得据此直接创建实现文件。

---

# 六、实现质量要求

以下要求用于后续获批后的实施阶段。调研阶段只需评估这些要求对 API 设计的影响。

## 6.1 泛型实现规范

- 优先使用标准类型约束。
- 对 Slice 保留底层类型时使用 `~[]E`。
- 对 Map 保留底层类型时使用 `~map[K]V`。
- 只在必要时声明自定义 Constraint。
- 不滥用多层泛型嵌套。
- 不使用 `any` 加类型断言冒充泛型设计。
- 不通过 `reflect` 实现本来可以静态完成的操作。
- 不因为一个函数需要特殊类型约束而影响其他 API 的易用性。

## 6.2 Go 1.26 特性使用规范

适当使用：

```go
ptr := new(value)
```

使用标准泛型错误提取：

```go
value, ok := errors.AsType[*MyError](err)
```

对适合延迟处理的数据集合，研究：

```go
iter.Seq[T]
iter.Seq2[K, V]
```

如果确实需要自引用泛型约束，可以使用 Go 1.26 的相关能力，但不允许为了展示新语法而制造不必要的复杂设计。

所有代码必须通过 Go 1.26 工具链编译。

## 6.3 错误处理

- 普通错误使用 `error` 返回。
- 参数非法时返回清晰错误。
- 不通过 panic 处理可预期错误。
- 不静默忽略错误。
- 需要包装时使用 `%w`。
- 不在通用工具函数中打印日志。
- 不依赖全局 Logger。

## 6.4 性能要求

集合工具函数需要注意：

- 合理预分配 Slice 容量。
- Map 初始化时合理设置容量。
- 避免无意义的中间对象。
- 不使用反射处理普通泛型操作。
- 不为了性能过早引入复杂并发实现。
- 默认不提供并行 Map、并行 Filter 等 API。
- 不使用 `unsafe` 进行未经证明的优化。

必要时通过 Benchmark 对比：

1. 普通 for 循环。
2. Forge 泛型工具函数。
3. samber/lo。
4. 标准库对应函数（如果存在）。

不能仅凭主观感觉声称性能更好。

---

# 七、测试标准

以下是后续获批编码后的测试标准。调研阶段不得为了验证这些测试而提前编写生产实现代码。

所有最终保留的公开函数都必须有测试。

至少覆盖：

- 正常输入。
- nil 输入。
- 空输入。
- 单元素输入。
- 重复元素。
- 边界值。
- 非法参数。
- 自定义类型。
- 自定义底层类型。
- 大数据量。
- 不修改输入的约束。
- 错误返回行为。

额外要求：

1. Slice 的 Map、Filter、Unique、GroupBy、Chunk 等需要表驱动测试。
2. Set 需要覆盖 Zero Value 和集合运算。
3. Iterator 需要覆盖提前停止和空序列。
4. 数值函数需要覆盖溢出、NaN、Inf、零值等边界。
5. 并发安全相关实现必须通过 Race Detector。
6. 对容易出现边界问题的算法，增加 Fuzz Test。
7. 公共函数提供 `Example` 示例。

获批编码后执行：

```bash
gofmt -w .
go vet ./...
go test ./...
go test -race ./...
go test -cover ./...
go test -bench=. -benchmem ./...
```

不得伪造测试结果。

---

# 八、文档要求

调研阶段允许创建以下调研文档：

```text
docs/
└── toolkit/
    └── utility-functions-research.md
```

该文档至少包括：

1. 工具函数库的建设目标。
2. Go 1.26 新特性调研结果。
3. 标准库能力盘点。
4. 开源项目对比。
5. 候选函数分类清单。
6. 每个候选函数的重复度评估。
7. 推荐自研、直接使用标准库、使用第三方库或暂缓的结论。
8. 推荐 Package 结构。
9. 候选 API 签名及设计理由。
10. 性能和边界问题。
11. 第一批建议实现范围。
12. 暂不实现清单及原因。
13. 引用资料和调研日期。

注意：此阶段只创建调研报告，不创建正式 API 文档，不更新生产代码，不更新 README 的正式 Package 索引。

---

# 九、强制执行阶段与人工审批暂停点

**这是本任务的最高优先级执行规则。任何其他章节中出现的“继续实现”“实施”“编码”等描述，都必须服从本节的人工审批门禁。**

## Phase 0：现有工程审查

仅执行仓库审查：

- 检查现有目录结构。
- 检查已有 Toolkit 功能。
- 检查当前 Go Module 和依赖。
- 搜索已有重复函数。
- 确认项目 Go 版本为 1.26。
- 明确新工具库可能放置的位置。

交付：现有能力和重复实现清单。

## Phase 1：开源项目与标准库调研

仅执行调研：

- 研究 Go 1.26 官方文档。
- 研究 slices、maps、iter、cmp、errors。
- 研究 samber/lo。
- 梳理候选函数。
- 按使用频率、维护价值、重复率、实现复杂度打分。
- 判断自研、直接使用标准库、采用第三方依赖或暂缓。
- 形成第一批推荐实现范围。
- 提供候选 API 签名供评审，但不将其视为最终批准的 API。

交付：

`docs/toolkit/utility-functions-research.md`

报告必须包含完整函数评估表、推荐实施清单、暂缓清单、推荐目录结构和 API 设计建议。

## <badge color="danger">强制暂停点：Phase 1 完成后立即停止</badge>

完成 Phase 0 和 Phase 1 后，**必须立即停止工作，并等待用户明确批准。**

在没有获得用户明确批准前，绝对禁止进入 Phase 2、Phase 3 或任何编码阶段。

### 暂停点允许执行的操作

仅允许：

- 阅读和审查已有源码。
- 检索 Go 官方文档。
- 调研 GitHub 开源项目。
- 对比标准库和第三方函数。
- 统计已有重复实现。
- 创建或更新 `utility-functions-research.md`。
- 整理候选 API 签名、函数评估矩阵和实现优先级。
- 输出调研结论、风险和待用户决策事项。

### 暂停点禁止执行的操作

在得到明确批准之前，不允许：

1. 新建正式 Go 工具函数源码文件。
2. 修改任何已有 Go 源码。
3. 创建 Slice、Map、Set、Pointer、Number 等生产实现。
4. 编写正式实现对应的单元测试、Benchmark 或 Fuzz Test。
5. 修改 `go.mod`。
6. 修改 `go.sum`。
7. 添加、删除、升级任何依赖。
8. 修改现有 Toolkit 或 Forge 的公共 API。
9. 更新正式 README、Package 索引或正式 API 文档。
10. 擅自将候选 API 签名认定为最终设计。
11. 以“顺手实现”“方便验证”“工作已经开始”为理由提前写入代码。
12. 自动进入下一阶段。

**尤其注意：先调研后编码不是建议，而是必须遵守的工作流程。**

即使 Agent 认为某些函数非常简单、无需评审，也不得绕过暂停点。

## Phase 1 最终汇报格式

调研完成后必须向用户汇报：

### 1. 仓库现状

说明已有 Package、现有通用函数、当前依赖和 Go 版本。

### 2. 调研范围

说明已经研究的官方资料、开源项目和函数分类。

### 3. 函数评估统计

统计：

- 候选函数总数。
- 建议自研数量。
- 建议使用标准库数量。
- 建议使用现有依赖数量。
- 建议暂缓数量。
- 建议彻底排除数量。

### 4. 第一批推荐实现范围

列出函数名称、所属 Package、价值、设计建议和优先级。

### 5. 不建议实现的函数

说明哪些功能标准库已经足够、哪些功能调用频率低、哪些功能会造成过度封装。

### 6. 候选 API 和目录结构

提供建议签名和目录设计，但明确标记为“待审批，不是最终实现”。

### 7. 风险和待决策事项

明确指出需要用户决定的 API 行为、边界语义和取舍。

### 8. 暂停确认

最后必须输出以下状态：

```text
调研阶段：已完成
代码实现：未开始
go.mod/go.sum：未修改
正式 Go 源码：未修改
第三方依赖：未新增
等待用户审批：是

当前暂停位置：Phase 1 完成，Phase 2 尚未开始。
未获得用户明确批准前，不会进入 API 定稿和代码实现。
```

**报告提交后立即结束本轮任务，不得继续执行下一阶段。**

## Phase 2：API 设计与最终范围确认（仅获批后执行）

只有用户明确批准进入下一阶段后，才允许：

- 根据评审意见修订函数清单。
- 确定最终 Package 结构。
- 确定正式函数签名。
- 确定泛型约束。
- 确定错误策略和边界语义。
- 确定是否修改调用方数据。
- 输出正式 API 设计文档。

如果用户提出新的修改意见，先更新设计方案，再根据用户指示执行。

## Phase 3：编码实现（仅完成设计确认后执行）

按照批准的范围实现：

1. Slice 转换、过滤、查找和聚合。
2. Slice 分组、去重、分块和集合运算。
3. Map 转换、过滤和合并。
4. Generic Set。
5. 必要的 Pointer / Number 辅助。
6. 有明确收益的 Iterator 函数。

实际实现清单必须以用户批准的 API 设计为准。

## Phase 4：测试与性能验证

- 补齐单元测试。
- 补齐边界测试。
- 补齐 Fuzz Test。
- 运行 Race Detector。
- 运行 Benchmark。
- 修复性能和 API 问题。

## Phase 5：文档和示例

- 更新 Toolkit 文档索引。
- 新增完整使用文档。
- 为主要函数提供可编译的示例。
- 更新 README。

## Phase 6：最终审查

重点检查：

- 是否重复封装标准库？
- 是否有使用频率很低的函数？
- 是否有函数名歧义？
- 是否过度使用泛型？
- 是否出现无法预期的内存分配？
- 是否有不必要的第三方依赖？
- 是否存在 API 之间行为不一致？
- 是否有潜在并发问题？
- 是否破坏现有 Toolkit 架构？

最终只保留确实值得长期维护的功能。

---

# 十、最终交付要求

完成编码阶段后输出：

1. 调研结论与参考资料。
2. 标准库与 Forge 工具函数的职责边界。
3. 最终采纳的函数清单。
4. 暂不实现的函数及原因。
5. 最终目录结构。
6. 每个 Package 的 API 说明。
7. 关键函数的使用示例。
8. 新增和修改的文件清单。
9. 测试执行结果。
10. Benchmark 结果。
11. 已知限制和未来建议。

特别说明：

**不要把“函数数量多”作为项目完成标准。**

真正的完成标准是：业务开发中经常需要的重复逻辑得到统一、类型安全、易读、可测试的实现；标准库已经解决的问题不再重复实现；未来维护者能够清楚知道应该使用标准库、Toolkit 还是第三方库。

**本次首次执行的唯一目标是完成 Phase 0 和 Phase 1。调研完成后必须停下来等待用户审批，绝不自动开始编码。**
