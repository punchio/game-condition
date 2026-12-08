# 迁移到泛型 `InstanceKey` 指南

本指南适用于基于早期未打标签版本编写的代码：在早期版本中，`condition.InstanceKey` 是 `uint64` 的类型别名，且 `condition.Counter` 与 `condition.Manager` 为非泛型类型。

现在，实例键类型由接入方自行决定：

```go
type Counter[InstanceKey comparable] interface {
	Update(k InstanceKey, index uint16, acc Acc, val int64)
	Read(k InstanceKey, index uint16, acc Acc) (val int64, has bool)
	Del(k InstanceKey)
}

func NewManager[InstanceKey comparable](
	counter Counter[InstanceKey],
	state StateSource,
	plans *Plans,
) (*Manager[InstanceKey], error)
```

`InstanceKey` 是类型参数，不再是导出的具体类型。计数器实现本身可以是泛型的，也可以不是：现有使用 `uint64` 的具体存储实现会自动满足 `condition.Counter[uint64]`。

## 1. 继续使用 `uint64` 作为实例键

这是改动最小的迁移路径，不需要转换已持久化的计数数据。

按如下对照表替换已移除的声明：

| 早期 API | 迁移后 API |
| --- | --- |
| `condition.InstanceKey` | `uint64` |
| `condition.Counter` | `condition.Counter[uint64]` |
| `*condition.Manager` | `*condition.Manager[uint64]` |
| `map[condition.InstanceKey]V` | `map[uint64]V` |
| `Update(k condition.InstanceKey, ...)` | `Update(k uint64, ...)` |
| `Read(k condition.InstanceKey, ...)` | `Read(k uint64, ...)` |
| `Del(k condition.InstanceKey)` | `Del(k uint64)` |

对 `Register`、`Unregister`、辅助函数以及测试夹具中的 `condition.InstanceKey` 同样替换为 `uint64`。计数器方法体与持久化数据结构均无需改动。

对于已有具体实现 `store`，可通过编译期接口断言确认迁移正确：

```go
var _ condition.Counter[uint64] = (*store)(nil)
```

传入非 nil 计数器时，`NewManager` 通常可以自动推导键类型：

```go
func newManager(
	counter *store,
	state condition.StateSource,
	plans *condition.Plans,
) (*condition.Manager[uint64], error) {
	return condition.NewManager(counter, state, plans)
}
```

也支持显式指定类型参数：

```go
manager, err := condition.NewManager[uint64](counter, state, plans)
```

当测试构造校验传入无类型 `nil` 计数器时，编译器无法推导键类型，需要显式补全类型参数：

```go
_, err := condition.NewManager[uint64](nil, state, plans)
```

## 2. 使用字符串作为实例键

提供满足 `condition.Counter[string]` 的计数器（或直接使用 `condition.NewMemoryCounter[string]()`），即可直接注册字符串键：

```go
manager, err := condition.NewManager[string](counter, state, plans)
if err != nil {
	return err
}

if err := manager.Register("quest-42", expr, handler); err != nil {
	return err
}
```

注销时传入相同的键即可：

```go
manager.Unregister("quest-42")
```

全程无需数值转换或框架侧字符串编码。

## 3. 使用可比较结构体作为实例键

可比较结构体可以直接携带多个身份字段，替代过去将多个 ID 手动位拼接为整数的做法：

```go
type questKey struct {
	OwnerID     uint64
	ConditionID uint64
}
```

配合满足 `condition.Counter[questKey]` 的存储实现：

```go
var counter condition.Counter[questKey] = newQuestCounter()

manager, err := condition.NewManager(counter, state, plans)
if err != nil {
	return err
}

key := questKey{OwnerID: 7001, ConditionID: 42}
if err := manager.Register(key, expr, handler); err != nil {
	return err
}

manager.Unregister(key)
```

结构体的全部字段均必须可比较（不能包含切片、map 或函数字段；元素/字段均可比较的数组与嵌套结构体支持使用）。

## 4. 泛型计数器实现

存储实现本身也可以声明相同的键类型参数（也可直接使用框架内置的 `condition.MemoryCounter[InstanceKey]` 或复用 `condition.AccState`）：

```go
type memoryCounter[InstanceKey comparable] struct {
	values map[InstanceKey]map[uint16]int64
}
```

其 `Update`、`Read` 与 `Del` 方法的接收者和键参数都应使用同一个 `InstanceKey`。是否使用泛型存储完全可选，为 `uint64`、`string` 或具体结构体分别编写非泛型实现同样有效。

## 5. 共享存储与持久化数据

- 单个 `Manager` 仍只服务一个 owner。如果多个 owner 共享同一个计数器后端，键必须在该后端范围内全局唯一。
- 包含 owner 与条件编号的结构体键可以直观地保证唯一性。
- 框架不负责序列化泛型键；Redis、数据库或网络编码由接入方的 `Counter` 实现负责。
- 保持 `uint64` 键不需要迁移历史持久化键。
- 若从 `uint64` 切换为其他键表示形式，需由业务自行完成存储迁移，切勿直接按新格式解释旧键。
- 叶节点索引与聚合语义保持不变；增删或重排表达式叶节点后迁移/重置计数的既有规则仍然适用。

## 6. 保持非泛型的公开 API

键类型参数仅限定在管理器、计数器及其内部运行期依赖上。以下公开类型保持非泛型：

- `Schema`、`Plans` 与 `Expr`
- `ChangeSet`、`AttrValue` 与 `StateSource`
- `Result`、`LeafState`、`AccState` 与 `Handler`

表达式语法、状态缓存、事件聚合、独立进度切片、回调行为以及重入命令队列语义均保持不变。

## 迁移检查清单

1. 替换所有已移除的 `condition.InstanceKey` 别名引用。
2. 为显式声明的 `Counter` 与 `Manager` 类型补全 `[uint64]` 或目标键类型参数。
3. 同步更新计数器 map、方法接收者、方法参数与注册辅助函数。
4. 为传入无类型 `nil` 计数器的 `NewManager` 调用显式添加类型参数。
5. 若共享存储或变更键格式，复核键唯一性与序列化迁移方案。
6. 运行业务测试与静态检查：

```bash
go test ./...
go vet ./...
```
