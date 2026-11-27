# Collection

`collection` 是独立的泛型切片工具包，无需启动 Forge，也没有第三方运行时依赖。最低 Go 版本为 `1.26.0`。

```go
import "github.com/RongStudy/forgeGo/toolkit/collection"
```

```go
type User struct {
    ID     int64
    Role   string
    Active bool
}
type Users []User

users := Users{{1, "admin", true}, {2, "reader", false}, {3, "reader", true}}
active := collection.Filter(users, func(u User) bool { return u.Active })  // Users
ids := collection.Map(active, func(u User) int64 { return u.ID })         // []int64{1, 3}
byRole := collection.GroupBy(users, func(u User) string { return u.Role }) // map[string]Users
byID := collection.ToMap(users, func(u User) (int64, User) { return u.ID, u })
```

| API | 语义 |
|---|---|
| `Map` | 按顺序转换每个元素。 |
| `MapErr` | 按顺序转换；首错停止，返回 nil 切片和附零基输入下标的错误，保留 `errors.Is` / `errors.AsType` 所需的错误链。 |
| `Filter` | 保留命中项，不修改输入，保留原切片类型。 |
| `FilterMap` | 回调同时返回转换值和是否保留；允许保留零值，不生成过滤后的中间切片。 |
| `GroupBy` | 按键分组；保留组内顺序和重复项，不保证 map 键顺序。 |
| `ToMap` | 每项生成一对键和值；相等键的最后一个值覆盖前值，包括零值。需要拒绝重复时请在业务代码显式检查。 |
| `Unique` | 对整个切片去重，保留首次出现的项及其顺序。 |
| `UniqueBy` | 按选出的键去重；元素本身不必可比较。 |

**边界：** 切片输出区分 nil 与非 nil 空切片；非 nil 输入无过滤命中时也返回非 nil 空切片。map 输出始终可写。非空结果切片拥有独立底层数组，但元素只是浅拷贝。回调须非 nil、不可修改正在遍历的输入；同步执行且不恢复回调 panic。涉及 map 的操作遵循 Go 键规则：接口中的实际值须可哈希，NaN 不合并，也不能以 NaN 查回条目。输入有并发写入时由调用方同步。

需要排序、查找、分块、连接或拷贝时应优先用标准库 `slices` / `maps`。性能敏感的简单逻辑也可直接写循环。若已知过滤几乎全部命中且吞吐敏感，可比较预分配或 `slices.DeleteFunc(slices.Clone(src), ...)`（删除谓词与保留谓词相反）。[测试和基准结果](../../docs/toolkit/utility-functions-implementation.md)列出了实测取舍。

运行包示例：`go test -v -run '^Example' ./toolkit/collection`。正式契约见 [API 设计](../../docs/toolkit/utility-functions-api-design.md)。
