# game-condition v1.0.0：泛型实例键与生产级运行期增强

**标签：** `v1.0.0`

**目标分支：** `main`

**升级影响：** 首个正式标签版本；相对早期未打标签的提交包含源码级破坏性 API 变更。

## 核心亮点

- **泛型 `InstanceKey`**：`Manager[InstanceKey comparable]` 与 `Counter[InstanceKey comparable]` 支持应用方自选整数、字符串或可比较结构体作为条件实例键，全程编译期类型安全、无装箱开销。
- **不可变 `Schema` 与查询索引访问器**：新增 `NewSchema` / `Schema.Parse` 预校验并快照化 `ParseConfig`；`Query` 精确候选索引改为私有不可变结构，提供零分配只读访问器 `HasIndex`、`ExactValue`、`IndexLen`、`ForEachIndex`、`IndexValues`。
- **内置参考计数器与 `AccState`**：新增并发安全的 `MemoryCounter[InstanceKey]` 及可序列化 `AccState`（含 128 位 `AccAvg` 精确累加与防损坏数据保护），方便内存使用或对接 Redis / DB 持久化。
- **精细化状态唤醒与只读查询**：新增 `AttrValue` 与 `ChangeSet.StateRecord` 支持携带实体上下文按 `scopedWild` 与多属性联合剪枝避免击穿精确索引；新增 `Manager.Has`、`Manager.Eval` 与 `Expr.String()`。
- **运行期熔断与边界加固**：新增 `Manager.SetMaxQueueSteps`、`Manager.OnQueueOverflow`、`QueueOverflow` / `QueueOverflowCause` 防级联死循环；解析递归嵌套深度上限 64；`Handler` panic 恢复后自动清理残留状态与未激活注册；单事件 `AccSum`/`AccAvg` 支持 `int64` 溢出自动切换精确 `big.Int` 计算。

新的构造函数签名为：

```go
func NewManager[InstanceKey comparable](
	counter Counter[InstanceKey],
	state StateSource,
	plans *Plans,
) (*Manager[InstanceKey], error)
```

传入非 nil 计数器时，`NewManager` 通常可自动推导 `InstanceKey`。

## 破坏性变更

- 移除导出的 `condition.InstanceKey = uint64` 类型别名。
- `Counter` 变更为 `Counter[InstanceKey comparable]`，`Manager` 变更为 `Manager[InstanceKey comparable]`；`Register`、`Unregister` 及全部 `Counter` 方法均使用选定的 `InstanceKey`。
- 显式声明管理器与计数器类型时必须附带键类型参数（如 `*condition.Manager[uint64]`、`condition.Counter[uint64]`）；向 `NewManager` 传入无类型 `nil` 计数器时必须显式提供类型参数。
- **移除导出字段 `Query.Index`**：内部索引改为私有不可变切片，请改用 `Query.ExactValue`、`Query.ForEachIndex`、`Query.IndexLen`、`Query.IndexValues` 与 `Query.HasIndex` 读取精确候选。
- **行为变更（更严格的配置校验）**：倒序闭区间（如 `10-1`）不再自动交换修正，而是直接返回解析错误，尽早暴露异常配置。
- 新增公开错误哨兵变量：`ErrNilExpr`、`ErrDuplicate`、`ErrUnknownPlan`、`ErrNilCounter`、`ErrNilPlans`、`ErrNilManager`、`ErrQueueOverflow`（可配合 `errors.Is` 判断）。

现有项目如需继续保留 `uint64` 键，只需将 `condition.InstanceKey` 替换为 `uint64` 并补全显式泛型类型即可。计数器实现本身无需改为泛型，除非业务希望复用泛型实现。

## 使用其他键类型

使用字符串键可直接注册业务标识符：

```go
manager, err := condition.NewManager[string](counter, state, plans)
if err != nil {
	return err
}
err = manager.Register("quest-42", expr, handler)
```

使用可比较结构体键替代手动位拼接：

```go
type questKey struct {
	OwnerID     uint64
	ConditionID uint64
}
```

使用 Redis、数据库或其他编码存储时，应用方仍需自行负责所选键类型的序列化，以及键格式变更时的数据迁移。

完整步骤请见 [泛型 `InstanceKey` 迁移指南](migration-generic-instance-key.md)。

## 保持不变的行为

`Plans`、`Expr`、`ChangeSet`、`StateSource`、`Result` 与 `Handler` 保持非泛型。表达式主体语法、状态缓存、独立进度切片（无回调时复用内部缓冲保持零分配）、回调完成注销与重入命令队列语义均保持不变。

现有测试与基准测试已适配为 `uint64` 键；新增测试覆盖了字符串键与可比较结构体键、`Schema`、`StateRecord`、`AccState` / `MemoryCounter`、队列超限熔断、`Eval` / `Has`、嵌套深度限制与 Fuzz 测试；公开示例覆盖了字符串键与 `uint64` 键。

## 验证情况

本次变更已通过以下本地检查：

```bash
go test -count=1 ./...
go vet ./...
go test -run '^Example' -count=1 -v .
go test -run '^$' -bench . -benchtime 1x -count=1 .
```

代码格式与 `git diff --check` 均已通过。基准测试为单次迭代冒烟验证，不作为性能对比结论。由于本地 Windows 开发环境缺少 gcc，未在本地执行 `-race` 测试；打标签前须确保 GitHub CI 在 Go 1.22.x 与 stable 上全部通过（包含 `go test -race -count=1 ./...`）。
