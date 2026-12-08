# game-condition

[![CI](https://github.com/punchio/game-condition/actions/workflows/ci.yml/badge.svg)](https://github.com/punchio/game-condition/actions/workflows/ci.yml)
[![Go Reference](https://pkg.go.dev/badge/github.com/punchio/game-condition.svg)](https://pkg.go.dev/github.com/punchio/game-condition)
[![License: MIT](https://img.shields.io/badge/License-MIT-yellow.svg)](LICENSE)

`game-condition` 是一个面向游戏服务端的轻量级条件与进度求值库。它使用声明式表达式统一描述常驻状态判断与事件增量累计，同时把业务模型与持久化存储完全留给接入方，不充当通用规则引擎。

本模块仅依赖 Go 标准库，零外部依赖。

## 核心特性

- **状态与事件语义分离**：常驻状态由 `StateSource` 读取并按查询指纹共享缓存；事件增量由当次 `ChangeSet` 提供并逐条记录独立过滤与聚合。
- **统一逻辑表达**：外层表达式、`own(...)` 与记录过滤器统一支持 `!`、`&`、`|` 与括号分组。
- **丰富的过滤与聚合**：支持记录级三值逻辑过滤、多值等值、不等式、闭区间阈值，以及 7 种聚合（`value`、`count`、`sum`、`avg`、`max`、`min`、`first`）。
- **双层依赖索引防广播风暴**：依赖索引只做候选筛选，最终由实时过滤与求值决定结果；配合 `ChangeSet.StateRecord` 带实体上下文上报状态变更，避免聚合属性通配依赖击穿精确过滤索引。
- **同计划共享计算**：同一 `Manager` 内共享状态查询缓存，同一计划多实例共享每轮事件增量计算。
- **可选前置状态检查**：事件叶末尾支持 `own(...)`，仅在满足当前状态前提时更新事件计数；其依赖只负责标脏缓存，不主动唤醒回调。
- **可插拔泛型 `Counter[InstanceKey]` 与官方参考实现**：支持整数、字符串及可比较结构体直接作为实例键，并内置可序列化的 `AccState` 折叠逻辑与并发安全的 `MemoryCounter`。
- **不可变编译上下文与完善生命周期**：提供 `Schema` 预校验并快照化配置；支持 `Has`/`Eval` 主动快照查询、`Compact()` 回收空闲计划与索引，以及独立的 `Result.Progress` 切片和 `Handler` 重入/panic 恢复安全。

## 安装

需要 Go 1.22 或更高版本：

```bash
go get github.com/punchio/game-condition
```

```go
import "github.com/punchio/game-condition"
```

## 快速开始

最核心的事件计次流程如下：

```go
expr, err := condition.Parse("Event(1001) >= 2", nil)
if err != nil {
	panic(err)
}

plans := condition.NewPlans()
if err := plans.Add(expr); err != nil {
	panic(err)
}

manager, err := condition.NewManager(condition.NewMemoryCounter[string](), nil, plans)
if err != nil {
	panic(err)
}

err = manager.Register("quest-42", expr, func(result condition.Result) bool {
	fmt.Printf("round=%d match=%t progress=%d\n",
		result.Round, result.Match, result.Progress[0].Value)
	return result.Match // 达成后返回 true，自动完成并注销
})
if err != nil {
	panic(err)
}

for i := 0; i < 2; i++ {
	changes := condition.NewChangeSet()
	if err := changes.Event(1001); err != nil {
		panic(err)
	}
	manager.Trigger(changes)
}
```

完整可运行示例请见 [example_test.go](example_test.go)（包含纯事件与 `StateSource` 状态条件示例）。

注册后会立即执行一次初始求值并触发回调（`Round == 0`）。上述示例中，两次事件分别将进度推进至 1 和 2；回调返回 `true` 时框架会自动注销该条件并清理对应计数。

## 表达式语法

状态叶读取玩家当前常驻状态：

```text
Item(item_class=2, sum(item_count)) >= 10
```

事件叶对每次上报的事件记录做过滤与聚合，再折叠进历史计数：

```text
Event(event_id=1001 & item_class=10, sum(item_count)) >= 3
```

核心规则：

- 逻辑优先级为 `!` > `&` > `|`，括号可任意分组；表达式（含括号、取反、`own` 与过滤器）最大递归嵌套深度为 64 层，超限直接返回错误防止异常配表栈溢出。
- 解析产物 `Expr` 实现 `String() string`（返回原始表达式文本），便于线上日志与排障。
- 阈值、不等式与区间端点不能直接写 `MinInt64` / `MaxInt64`（闭区间使用二者表示无界端点），可用相邻值等价表达，例如 `> 9223372036854775806` 等价于 `>= MaxInt64`。
- `Event` 参数顺序固定为：`事件匹配` → `聚合（可选）` → `own(...)（可选）`。
- 聚合省略时默认为 `count()`，阈值省略时默认为 `>=1`。
- `event_id` 必须显式指定且不能为 `0`。
- `own(...)` 只能作为 `Event` 的最后一个参数，且内部只允许状态表达式；仅在事件记录命中后、更新计数前检查当前状态。
- 状态系统名与属性名由业务通过 `ParseConfig` 定义；批量加载配置时推荐使用 `NewSchema(cfg)` 预校验并生成不可变快照，再调用 `Schema.Parse`。

完整文法与语义规范请查阅 [设计文档](docs/design.md)。

## 状态与事件上报

状态与事件回答不同的业务问题：

- `StateSource` 在业务完成数据更新后读取当前常驻状态；可在 `Eval` 中通过不可变只读访问器 `Query.ExactValue(attr)`、`Query.ForEachIndex(attr, fn)`、`Query.IndexLen(attr)`、`Query.IndexValues(attr)` 或 `Query.HasIndex()` 获取精确分桶候选（热路径零分配，且无法误写污染共享计划）。
- 高频修改具备主键/分类等精确过滤条件的实体（例如某件道具数量变动）时，推荐使用 `changes.StateRecord(src, fields...)` 上报实体上下文属性：当记录已提供对应精确过滤属性且不匹配时自动跳过无关精确计划（并支持多精确属性联合剪枝），漏传某精确属性时自动回退唤醒对应分桶，绝不静默漏触发；未携带实体上下文时可继续使用 `changes.State(src, attr, old, new)` 或 `changes.Mark(...)`。
- 事件记录在 `ChangeSet` 中描述当次发生的增量事实，可用 `EventValue(map[Attr]int64)` 或免 map 分配的 `EventFields(fields ...AttrValue)` 追加；不会被玩家当前状态替代。
- 过滤器对每条记录独立按三值逻辑求值，绝不跨记录拼凑属性。

## 计数存储契约（`Counter`）

业务可直接使用内置并发安全的 `MemoryCounter[InstanceKey]`，也可自行实现 `Counter[InstanceKey]` 接口接入外部存储：

```go
type Counter[InstanceKey comparable] interface {
	Update(k InstanceKey, index uint16, acc Acc, val int64)
	Read(k InstanceKey, index uint16, acc Acc) (val int64, has bool)
	Del(k InstanceKey)
}
```

- `Counter` 是同步无错契约：如需持久化到 Redis 或数据库，推荐在玩家内存态维护计数并异步落库，避免在触发热路径执行可能失败的同步网络 I/O。
- 自定义存储可直接复用可序列化的 `AccState`（`AccState.Fold` / `AccState.Read`），统一全部 7 种聚合语义（`AccAvg` 使用 `SumHi`/`SumLo` 128 位精确累计，零分配且零精度漂移）。
- 计数槽位由 `(InstanceKey, 叶编号)` 唯一确定；叶编号按表达式书写顺序从 0 递增（状态叶占号但不读写计数器）。
- 条件完成或主动 `Unregister` 时，框架会调用 `Del(k)` 清理该实例的全部计数。
- 若线上修改了表达式叶数量或顺序，需同步迁移或重置对应历史计数。

## 结果、查询与生命周期

- 每次回调收到的 `Result.Progress` 均为独立切片，调用方可直接持有而无需克隆；仍保留 `Result.Clone()` 供显式深拷贝。未提供回调时内部复用缓冲，不产生进度切片分配。
- `Manager.Has(key)` 与 `Manager.Eval(key)` 支持随时主动检查注册状态并获取基于当前状态槽缓存与计数器的进度快照（不穿透强制刷缓存、不触发回调、不修改计数，对队列中未激活实例返回 `Round == 0`，且在回调内调用安全）。
- 回调内再次调用 `Register` 或 `Trigger` 会自动入队执行；入队触发会深拷贝 `ChangeSet`（含事件记录与上下文键）。单次触发周期命令队列默认上限为 4096 步（可通过 `SetMaxQueueSteps` 调整）：队列已满时 `Register` 直接返回 `ErrQueueOverflow`，每步命令执行结束后若队列已超限则立即熔断；框架在清理残留队列与未激活注册后调用 `OnQueueOverflow(func(QueueOverflow[InstanceKey]))` 回调上报详细原因（`Cause`、`Limit`、`Steps`、`Queued`、`Dropped`、`EventID`、`LastKey`，实现 `error` 且支持 `errors.Is(info, ErrQueueOverflow)`），不 `panic`，防止配表循环触发导致死循环或 OOM。
- `Handler` 若发生 `panic` 且被外层 `recover`，`Manager` 会自动清理残留队列与未激活注册并恢复可用状态。
- 空闲计划与状态槽默认保留以便同模板条件复用；长生命周期 `Manager` 在活动轮换后可调用 `Compact()` 回收无活跃实例的计划、依赖索引与无人引用的状态槽。

## 并发说明

单个 `Manager` 服务一个玩家（owner），**非并发安全**。`Parse` / `Schema.Parse` 产出的 `Expr` 不可变，可跨 `Manager` 并发复用；`Schema` 与构建完成后的 `Plans` 均可并发只读共享。

多个 `Manager` 可共享同一个并发安全的 `Counter`（如 `MemoryCounter`）；共享存储时应确保实例键全局唯一（例如使用包含 `OwnerID` 与 `ConditionID` 的可比较结构体作为 `InstanceKey`）。

## 测试与基准

```bash
go test ./...
go test -race ./...
go vet ./...
go test -bench=. -benchmem ./...
```

## 文档索引

- [设计与实现文档](docs/design.md)
- [泛型 `InstanceKey` 迁移指南](docs/migration-generic-instance-key.md)
- [`v1.0.0` 发布说明](docs/release-notes-v1.0.0.md)
- [`v1.0.0` 发布检查清单](docs/release-checklist-v1.0.0.md)
- [Trigger 时序图源文件](docs/diagrams/trigger-sequence/trigger-sequence.kanva.pptd)

## 许可证

基于 [MIT 许可证](LICENSE) 发布。
