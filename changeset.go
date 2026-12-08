package condition

import "errors"

var (
	// ErrEventIDZero 表示事件 id 传了 0；0 保留为“非事件”。
	ErrEventIDZero = errors.New("condition: 事件 id 不能为 0")
	// ErrEventDuplicated 表示一个 ChangeSet 里设置了多个事件。
	ErrEventDuplicated = errors.New("condition: 一个 ChangeSet 只能描述一个事件")
	// ErrEventMissing 表示追加事件记录前没有设置事件 id。
	ErrEventMissing = errors.New("condition: 追加事件记录前请先调用 Event")
	// ErrReservedAttr 表示业务把框架保留的事件属性（0，事件 id）当普通属性上报。
	ErrReservedAttr = errors.New("condition: 事件属性 0 由框架保留，业务属性请从 1 开始")
	// ErrNilChangeSet 表示在 nil 的 ChangeSet 上执行了返回 error 的操作。
	ErrNilChangeSet = errors.New("condition: ChangeSet 为空")
)

// ChangeKey 是一个依赖点：(域, 属性, 值)。
type ChangeKey struct {
	src      Source
	attr     Attr
	id       int64
	wildcard bool
}

// ExactKey 构造精确依赖点：该域该属性取到指定值。
func ExactKey(src Source, attr Attr, id int64) ChangeKey {
	return ChangeKey{src: src, attr: attr, id: id}
}

// WildcardKey 构造通配依赖点：该域该属性任意取值变化都命中。
func WildcardKey(src Source, attr Attr) ChangeKey {
	return ChangeKey{src: src, attr: attr, wildcard: true}
}

// AttrValue 表示记录中的单个属性键值，可用于免 map 分配的事件上报或状态实体上下文上报。
type AttrValue struct {
	Attr  Attr
	Value int64
}

type eventRecord struct {
	values []AttrValue
}

func (r eventRecord) get(attr Attr) (int64, bool) {
	for _, v := range r.values {
		if v.Attr == attr {
			return v.Value, true
		}
	}
	return 0, false
}

type stateRecord struct {
	src    Source
	values []AttrValue
}

func (r stateRecord) hasAttr(attr Attr) bool {
	for _, v := range r.values {
		if v.Attr == attr {
			return true
		}
	}
	return false
}

// mayMatchIndex 判定一条带上下文的状态记录是否可能命中状态叶的精确等值索引：
// 只要某个精确过滤属性在记录中被提供了，且记录中该属性的所有取值都不在候选集内，
// 即可安全排除；若记录漏传了该精确属性，则保守放行，绝不漏触发。
func (r stateRecord) mayMatchIndex(idx []indexEntry) bool {
	for i := range idx {
		attr := idx[i].attr
		wantVals := idx[i].values
		provided := false
		matched := false
		for _, v := range r.values {
			if v.Attr != attr {
				continue
			}
			provided = true
			for _, want := range wantVals {
				if v.Value == want {
					matched = true
					break
				}
			}
			if matched {
				break
			}
		}
		if provided && !matched {
			return false
		}
	}
	return true
}

// linearMarkLimit 是 Mark 线性去重的规模上限；超过后改用 map，避免大批量属性时 O(n²)。
const linearMarkLimit = 16

// ChangeSet 描述一次业务变化。
//
// 状态变化可用 State/Mark（无上下文）或 StateRecord（带实体上下文，避免击穿精确索引）上报；
// 事件用 Event 开始、EventValue 或 EventFields 追加记录。
// 一次 Trigger 只描述一个事件；多个事件请分别 Trigger。
//
// nil 的 ChangeSet 不会 panic：返回 error 的方法返回 ErrNilChangeSet，
// Mark、State、StateRecord、Reset 为空操作，Empty 返回 true。
type ChangeSet struct {
	// event 是本次事件 id，0 表示非事件。它是 ChangeSet 的语义字段，
	// 不只靠 keys 里的依赖点表达：手动 Mark 事件域的 Key 不会被当成一次事件。
	event        int64
	keys         []ChangeKey
	seen         map[ChangeKey]struct{} // keys 较大时启用的去重索引
	stateRecords []stateRecord          // StateRecord 写入的带实体上下文状态记录
	records      []eventRecord
}

// NewChangeSet 创建空的变更集。
func NewChangeSet() *ChangeSet { return &ChangeSet{} }

// Event 设置本次触发的事件 id，0 非法。
func (cs *ChangeSet) Event(id int64) error {
	if cs == nil {
		return ErrNilChangeSet
	}
	if id == 0 {
		return ErrEventIDZero
	}
	if cs.event != 0 {
		return ErrEventDuplicated
	}
	cs.event = id
	cs.Mark(ExactKey(SourceEvent, eventAttrID, id))
	return nil
}

// EventValue 复制并追加一条完整事件记录，同时生成精确索引元数据。
// 返回后调用方可以立即复用原 map。
func (cs *ChangeSet) EventValue(values map[Attr]int64) error {
	if cs == nil {
		return ErrNilChangeSet
	}
	if cs.event == 0 {
		return ErrEventMissing
	}
	r := eventRecord{values: make([]AttrValue, 0, len(values))}
	for attr, value := range values {
		if attr == eventAttrID {
			return ErrReservedAttr
		}
		r.values = append(r.values, AttrValue{Attr: attr, Value: value})
	}
	for _, v := range r.values {
		cs.Mark(ExactKey(SourceEvent, v.Attr, v.Value))
	}
	cs.records = append(cs.records, r)
	return nil
}

// EventFields 以切片方式追加一条完整事件记录，避免构造临时 map，适合热路径调用。
// 同一条记录内不应包含重复属性，属性 0 由框架保留；出错时不改动 ChangeSet。
func (cs *ChangeSet) EventFields(fields ...AttrValue) error {
	if cs == nil {
		return ErrNilChangeSet
	}
	if cs.event == 0 {
		return ErrEventMissing
	}
	for _, f := range fields {
		if f.Attr == eventAttrID {
			return ErrReservedAttr
		}
	}
	vals := make([]AttrValue, len(fields))
	copy(vals, fields)
	for _, v := range vals {
		cs.Mark(ExactKey(SourceEvent, v.Attr, v.Value))
	}
	cs.records = append(cs.records, eventRecord{values: vals})
	return nil
}

// Mark 加入一个候选依赖点，重复的 Key 自动忽略；nil 接收者时为空操作。
func (cs *ChangeSet) Mark(k ChangeKey) {
	if cs == nil {
		return
	}
	markInto(&cs.keys, &cs.seen, k)
}

func markInto(keys *[]ChangeKey, seen *map[ChangeKey]struct{}, k ChangeKey) {
	if *seen != nil {
		if _, ok := (*seen)[k]; ok {
			return
		}
		(*seen)[k] = struct{}{}
		*keys = append(*keys, k)
		return
	}
	for i := range *keys {
		if (*keys)[i] == k {
			return
		}
	}
	*keys = append(*keys, k)
	if len(*keys) > linearMarkLimit {
		m := make(map[ChangeKey]struct{}, len(*keys)*2)
		for _, x := range *keys {
			m[x] = struct{}{}
		}
		*seen = m
	}
}

// State 记录一次无上下文的状态变更：old 与 new 两个精确点都会成为候选，
// 并会唤醒该属性上的全部通配依赖（包括聚合属性通配）。
// 调用前请先完成业务数据更新，状态叶读到的是最新数据。
func (cs *ChangeSet) State(src Source, attr Attr, old, new int64) {
	cs.Mark(ExactKey(src, attr, old))
	if old != new {
		cs.Mark(ExactKey(src, attr, new))
	}
}

// StateRecord 上报一条带实体上下文的状态变更（传入受影响实体的属性，
// 如主键、分类及聚合属性）。当某个过滤属性从旧值变为新值时，可对变更前后各调用一次，
// 或将旧值与新值一并传入。
//
// 与 State/Mark 相比，StateRecord 只会在记录已提供对应精确过滤属性且不匹配时
// 跳过其他精确计划，避免聚合属性通配击穿索引；若记录漏传了某计划依赖的精确过滤属性，
// 框架仍会保守唤醒该计划，绝不静默漏触发。
func (cs *ChangeSet) StateRecord(src Source, fields ...AttrValue) {
	if cs == nil || src == SourceEvent || len(fields) == 0 {
		return
	}
	vals := make([]AttrValue, len(fields))
	copy(vals, fields)
	cs.stateRecords = append(cs.stateRecords, stateRecord{src: src, values: vals})
}

// Reset 清空变更集并复用底层缓冲；nil 接收者时为空操作。
func (cs *ChangeSet) Reset() {
	if cs == nil {
		return
	}
	clear(cs.records)
	cs.records = cs.records[:0]
	clear(cs.stateRecords)
	cs.stateRecords = cs.stateRecords[:0]
	cs.keys = cs.keys[:0]
	if cs.seen != nil {
		clear(cs.seen)
	}
	cs.event = 0
}

// Empty 报告变更集是否为空。
func (cs *ChangeSet) Empty() bool {
	return cs == nil || (len(cs.keys) == 0 && len(cs.stateRecords) == 0)
}

func (cs *ChangeSet) empty() bool { return cs.Empty() }

// eventID 返回本次变化携带的事件 id；0 表示不是事件触发。
func (cs *ChangeSet) eventID() int64 {
	if cs == nil {
		return 0
	}
	return cs.event
}

// clone 深拷贝事件记录与状态上下文记录，供 Handler 内排队触发使用。
func (cs *ChangeSet) clone() *ChangeSet {
	if cs == nil {
		return nil
	}
	out := &ChangeSet{
		event: cs.event,
		keys:  append([]ChangeKey(nil), cs.keys...),
	}
	if len(cs.stateRecords) != 0 {
		out.stateRecords = make([]stateRecord, len(cs.stateRecords))
		for i, r := range cs.stateRecords {
			out.stateRecords[i] = stateRecord{
				src:    r.src,
				values: append([]AttrValue(nil), r.values...),
			}
		}
	}
	if len(cs.records) != 0 {
		out.records = make([]eventRecord, len(cs.records))
		for i, r := range cs.records {
			out.records[i].values = append([]AttrValue(nil), r.values...)
		}
	}
	return out
}
