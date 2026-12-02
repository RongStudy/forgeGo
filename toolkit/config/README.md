# Toolkit Config

独立于 Forge 的同步 TOML 配置组件。无全局配置实例、`init()` 注册、watcher、
后台 Goroutine 或外部服务连接。最低 Go 1.26.0，开发工具链使用 Go 1.26.11。 [双工具链验证](../../docs/guides/deployment.md#验收命令)

## 加载配置

```text
configs/
├── base/
│   ├── app.toml
│   └── logger.toml
├── development/logger.toml
├── test/logger.toml
└── production/logger.toml
```

每个文件必须只定义与文件名对应的领域 Section。例如 `app.toml`：

```toml
[app]
name = "my-service"
```

不同领域不要混入同一文件。嵌套配置使用 `[logger.file]` 等子表。
仅扫描 `base` 和明确指定环境的直属 `.toml` 文件，按文件名字典序读取。
不递归、不插值 `${ENV}`、不自动读取 `.env`，忽略隐藏文件和非 `.toml` 文件。
配置根目录必须存在；base/环境子目录与个别文件可缺省，必填性由组件验证器决定。
为避免跨环境隐式引用，配置根目录这一项、base/环境子目录和配置文件不接受符号链接。
根目录的上游路径由部署方负责选择和保护（例如系统提供的 `/var` 路径别名）。加载时固定目录句柄，
验证实际打开的文件与检查对象一致；Unix 还禁止在打开配置文件时跟随末级符号链接。
这也意味着 Kubernetes 的符号链接式配置挂载需先复制为普通文件再加载。

固定优先级，从低到高：

1. `LoadOptions.Defaults`：显式安全默认值。
2. `base/*.toml`。
3. 指定的 `development`、`test` 或 `production` 目录。
4. `LoadOptions.Env` 中显式绑定的环境变量。
5. `LoadOptions.Overrides`：程序化覆盖。

Map 递归合并，数组整体替换，标量由高优先级覆盖。所有输入层分别严格解码，
所以高层覆盖不能掩盖低层拼错的字段或错误类型。不要在低层放类型错误的“占位值”。
结构体字段必须使用准确的 `toml` tag 名称（未加 tag 时使用 Go 字段名），大小写别名不会合并。
如果同一结构体（含展开的嵌入字段）中两个字段名在忽略大小写后冲突，注册 schema 或解码到该类型时会报错。
显式 map 的业务键保留原拼写；如值是结构体，其中的字段仍按 schema 严格检查。
没有隐式环境默认值，`Environment` 为空、未知或包含路径穿越均报错。
production 只读取 base + production，不回退 development。

## 公共 API

以下代码与可执行 GoDoc 示例 [`example_test.go`](example_test.go) 对应：

```go
type App struct {
    Name string `toml:"name"`
}
type Logger struct {
    MinLevel string `toml:"min_level"`
}

loader, err := config.NewLoader(map[string]any{
    "app": App{}, "logger": Logger{},
})
if err != nil {
    return err
}
snapshot, err := loader.Load(ctx, config.LoadOptions{
    BaseDir: "./configs", Environment: config.Production,
    Defaults: map[string]any{
        "logger": map[string]any{"min_level": "warn"},
    },
    Env: []config.EnvBinding{
        {Name: "FORGE_LOGGER_MIN_LEVEL", Key: "logger.min_level"},
    },
    Overrides: map[string]any{
        "logger": map[string]any{"min_level": "error"},
    },
})
if err != nil {
    return err
}
var app App
if err := snapshot.Decode("app", &app); err != nil {
    return err
}
```

完整 import 路径为 `github.com/RongStudy/forgeGo/toolkit/config`。
`NewLoader` 的原型只声明类型，不提供默认值，也不会被修改。注册的 Section 总会
进行验证：未出现于文件中的 Section 会以空表解码，必填规则仍可发现缺失字段。
原型可为 struct、指针或 typed nil pointer，不能是无类型 nil 或任意 map。

Defaults/Overrides 使用嵌套 Map，而非 `"logger.min_level"` 这种扁平键；
它们会经 TOML round-trip 规范化并复制，nil 配置值不受支持。程序化输入的递归
检查上限为 64 层（包含 interface/指针层），循环引用或过深数据返回 ErrSchema，
不交给编码器递归到栈溢出。
如结构体中有显式 map/any 字段，其内部键按该字段类型开放；不要将需要严格检查的
固定配置声明为任意 map。普通配置建议使用明确的 struct 和 `toml` tag。
字符串时长请在组件验证器中用 `time.ParseDuration` 解析，或声明实现
`encoding.TextUnmarshaler` 的时长类型；不把普通 `time.Duration` 自动解释成字符串。

环境绑定支持 string、bool、数值、数组和 TOML 可表达的值。按目标 schema 优先尝试
原始字符串，避免密码 `"123"` 或 `"true"` 被误转换；其他类型按 TOML 字面量解析，
例如 `FORGE_APP_TAGS='["a", "b"]'`。空字符串是明确覆盖，不等同于未设置。
重复变量名、重复目标字段和未知字段会报错；未列出映射的环境变量绝不自动导入。
目标字段按原拼写绑定，例如未加 tag 的 `Name` 对应 `app.Name`；显式 map 键也区分大小写。

## 校验与错误

Section 指针可实现 `Validate() error`，在完成所有层合并后校验字段及同 Section 约束：

```go
func (c *App) Validate() error {
    if c.Name == "" {
        return &config.FieldError{Field: "name", Reason: "is required"}
    }
    return nil
}
```

跨 Section 约束通过 `NewLoader(schemas, validators...)` 注册，签名为
`func(context.Context, *config.Snapshot) error`。此时 `FieldError.Field` 使用完整键路径，
例如 `database.dsn`。校验中不要重新进入同一个 Loader，不要打开需长期持有的资源。

- 使用 `errors.Is(err, config.ErrUnknownField)` / `ErrValidation` 等稳定错误分类。
- `errors.As(err, &detail)` 获取 `*config.Error` 的 Source/Path/Line/Column。
- TOML 语法错误保留原文件行列；重编码后的类型/未知字段错误不伪造原文行列。
- 错误显示文件或逻辑来源和字段路径，不显示原始 TOML、值或第三方错误正文。
- `FieldError.Reason` 是信任边界：只能放静态规则说明，禁止拼接口令、DSN 等值。
- 原始错误链保留给 `errors.Is/As`；不要将显式解包得到的第三方错误直接打印。
- Context 取消在操作间检查；同步文件读取和等待另一轮 Load 的互斥锁不支持立即中断。

## 不可变快照与安全诊断

`Environment()`、`Files()`、`Version()`、`Source(key)` 可用于跟踪来源。
文件列表按 base → overlay、目录内文件名排序。版本从 1 开始，只在整个 Load 成功后递增。
并发 Load 被序列化，失败不会耗用版本，也不会影响旧 Snapshot。
`Store.Current()` 和 `App.Config()` 返回独立的快照句柄；用 `Version()` 而不是指针相等判断发布了新版本。

- `Decode(section, &dst)` 每次创建独立值，成功后才替换 dst；失败不留下半成品。
- `Value("database.dsn")` 和 Decode 返回**真实值**，Map/数组被递归复制，不可直接打印。
- `Redacted()` 返回独立的脱敏 Map；String、GoString、JSON、slog 输出均脱敏。
- 内置屏蔽 password/passwd/pwd、secret、token、cookie、authorization、DSN、
  private_key、api_key、credential 等键，包括嵌套表与表数组。
- 非标准敏感键通过 `SensitiveKeys: []string{"app.signing_material"}` 显式加入。
  组件无法从任意普通字段名猜测秘密；应主动标注。DSN 一律整体遮蔽，不只替换密码。
- TOML 允许 NaN 等 JSON 不支持的值；String 会返回安全常量，MarshalJSON 返回错误，
  不回退输出原始配置。

## 同步重载事务

`NewStore(initial)` 只接受通过 Loader 全部验证后的快照。同一 Store 仅接受同一个
Loader、同一环境且版本更高的快照；拒绝重复提交、版本倒退与跨环境替换。

1. `next, err := loader.Load(ctx, options)` 重新读取完整配置集；失败保留 Store 原值。
2. 无资源联动时 `store.Replace(next)`。
3. 有资源联动时 `store.Reload(ctx, next, participants...)`。

`ReloadParticipant.PrepareReload(ctx, old, next)` 只准备，不改变当前资源；
成功返回非 nil `PreparedChange`，失败需自行清理本次创建的资源。
已有成功 Prepare 在后续失败或取消时逆序 Rollback。全部成功后按原顺序执行
不可失败的 Commit，并在同一个发布锁内替换快照；Current 不会读到半提交快照。
Prepare 期间 Current 仍读取旧值，旧快照在事务后仍可安全读取。

Commit/Rollback 不能重新调用同一 Store 的方法；Prepare 可读 `Current`，但不得重入写操作，并必须响应 Context。
不支持 Commit 失败后的恢复，也不捕获业务回调 panic；必须把所有可能失败的动作放到
Prepare。快照与任意外部资源的独立读取不是跨对象原子事务，需要此能力的组件应提供
自己的统一句柄。事务失败后再次 Load 的版本可以有间隔，这是正常现象。

**当前没有文件监听，也没有允许哪些字段动态变化的框架策略。**
所有字段默认按静态配置处理；只有调用方显式提供支持资源切换的参与者时，才可主动
执行对应动态变更。仅 Replace 一个快照不意味着已有资源自动读取并采用了新值。
Forge 的 [`forge/dev`](../../forge/dev/README.md) 已接入 watcher，并由模块参与者区分
static/dynamic 字段；不能据此认为 HTTP 地址、数据库 DSN 或文件 Writer 已支持动态切换。

## 验证

```bash
go test -v ./toolkit/config
go test -race ./toolkit/config
go test -run Example ./toolkit/config
make check
```

测试覆盖多文件加载、各层覆盖、递归合并/数组替换、环境隔离、未知字段、非法 TOML、
必填/跨 Section 校验、敏感值诊断、拷贝隔离、版本、Prepare/Commit/Rollback、
取消、失败保留旧值与并发读写。固定分环境样例位于 `testdata/configs/`。
