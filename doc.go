// Package condition 提供面向游戏服务端的声明式条件与进度求值能力。
//
// 状态叶通过 StateSource 读取当前常驻业务状态，并按查询指纹在 Manager 内共享缓存；
// 事件叶对当次 ChangeSet 中的事件记录逐条过滤与聚合，并将结果折叠进业务提供的 Counter。
// 依赖索引仅用于快速排除不可能命中的候选计划，最终匹配由实时过滤与表达式求值决定；
// 状态变更支持通过 ChangeSet.StateRecord 携带实体上下文，避免聚合通配依赖击穿精确索引。
//
// Parse 与 Schema.Parse 产出的 Expr 不可变，可跨 Manager 并发复用；
// Schema 与加载完成后的 Plans 均可并发只读共享。
// 单个 Manager 服务一个 owner，非并发安全；每次带回调的求值及 Eval 均返回独立的 Result.Progress 切片。
//
// Manager 与 Counter 共享由调用方选定的 comparable 类型参数 InstanceKey，
// 可直接使用整数、字符串或可比较结构体（如携带 owner 与条件实例 ID 的结构体）。
//
// 本包不包含业务实体模型或外部持久化存储实现，仅提供核心求值引擎以及可选的
// AccState 折叠辅助与并发安全内存参考实现 MemoryCounter。
package condition
