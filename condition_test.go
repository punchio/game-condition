package condition

import (
	"errors"
	"math"
	"strings"
	"sync"
	"testing"
)

func TestStateLeafEvaluation(t *testing.T) {
	b := &bag{items: []rec{item(2, 5, 5, 1)}}
	m, _, plans := newTestManager(t, b)
	r := &recorder{}
	e := mustParse(t, "Item(item_class=2, sum(item_count)) >= 10")
	register(t, m, plans, 1, e, r.handler)

	last := r.last()
	if last.Match || !last.Progress[0].Has || last.Progress[0].Value != 5 {
		t.Fatalf("初始结果 = %+v", last)
	}

	b.items = append(b.items, item(2, 4, 5, 2))
	cs := NewChangeSet()
	cs.Mark(ExactKey(domainItem, attrClass, 2))
	m.Trigger(cs)

	last = r.last()
	if !last.Match || last.Progress[0].Value != 10 {
		t.Fatalf("加道具后结果 = %+v", last)
	}

	b.items = nil
	cs.Reset()
	cs.Mark(ExactKey(domainItem, attrClass, 2))
	m.Trigger(cs)
	last = r.last()
	if last.Match || last.Progress[0].Value != 0 {
		t.Fatalf("清空后结果 = %+v", last)
	}
}

func TestFilterThreeValue(t *testing.T) {
	b := &bag{items: []rec{{attrClass: 2}}} // 没有 quality 属性
	m, _, plans := newTestManager(t, b)
	r1, r2 := &recorder{}, &recorder{}

	register(t, m, plans, 1, mustParse(t, "Item(item_quality != 3) >= 1"), r1.handler)
	register(t, m, plans, 2, mustParse(t, "Item(!(item_quality = 3)) >= 1"), r2.handler)

	if r1.last().Match || r2.last().Match {
		t.Fatalf("属性缺失应为 unknown，不等于命中: %+v %+v", r1.last(), r2.last())
	}

	b.items = []rec{item(2, 4, 1, 1)}
	cs := NewChangeSet()
	cs.Mark(ExactKey(domainItem, attrQuality, 4))
	m.Trigger(cs)

	if !r1.last().Match || !r2.last().Match {
		t.Fatalf("属性存在后应命中: %+v %+v", r1.last(), r2.last())
	}
}

func TestFilterLogic(t *testing.T) {
	b := &bag{items: []rec{
		item(1, 5, 5, 1),
		item(2, 1, 10, 2),
		item(3, 5, 100, 3),
	}}
	m, _, plans := newTestManager(t, b)
	r := &recorder{}
	e := mustParse(t, "Item((item_class=1 | item_class=2) & !(item_quality<3), sum(item_count)) >= 5")
	register(t, m, plans, 1, e, r.handler)

	if !r.last().Match || r.last().Progress[0].Value != 5 {
		t.Fatalf("(class=1|class=2) & !(quality<3) 结果 = %+v", r.last())
	}
}

func TestPredicateForms(t *testing.T) {
	b := &bag{items: []rec{
		item(1, 2, 3, 1),
		item(2, 3, 1, 2),
		item(0, 9, 1, 3),
	}}
	m, _, plans := newTestManager(t, b)
	r := &recorder{}

	register(t, m, plans, 1, mustParse(t, "Item(item_class=1,2) >= 2"), r.handler)
	if r.last().Progress[0].Value != 2 {
		t.Fatalf("多值等值 = %+v", r.last())
	}
	register(t, m, plans, 2, mustParse(t, "Item(item_quality 2-3) >= 2"), r.handler)
	if r.last().Progress[0].Value != 2 {
		t.Fatalf("闭区间 = %+v", r.last())
	}
	register(t, m, plans, 3, mustParse(t, "Item(item_class) >= 2"), r.handler)
	if r.last().Progress[0].Value != 2 {
		t.Fatalf("裸属性应等价 class != 0: %+v", r.last())
	}
}

func TestEventRecordsAndAggregations(t *testing.T) {
	tests := []struct {
		name string
		expr string
		want int64
	}{
		{"sum", "Event(event_id=1001 & item_class=10, sum(item_count)) >= 6", 6},
		{"count", "Event(event_id=1001 & item_class=10, count()) >= 1", 1},
		{"max", "Event(event_id=1001 & item_class=10, max(item_quality)) >= 5", 5},
		{"min", "Event(event_id=1001 & item_class=10, min(item_quality)) >= 3", 3},
		{"avg", "Event(event_id=1001 & item_class=10, avg(item_count)) >= 3", 3},
		{"first", "Event(event_id=1001 & item_class=10, first(item_count)) >= 2", 2},
		{"value", "Event(event_id=1001 & item_class=10, value(item_count)) >= 4", 4},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			b := &bag{}
			m, c, plans := newTestManager(t, b)
			r := &recorder{}
			register(t, m, plans, 1, mustParse(t, tc.expr), r.handler)

			cs := NewChangeSet()
			if err := cs.Event(1001); err != nil {
				t.Fatal(err)
			}
			if err := cs.EventValue(map[Attr]int64{attrClass: 10, attrQuality: 3, attrCount: 2}); err != nil {
				t.Fatal(err)
			}
			if err := cs.EventValue(map[Attr]int64{attrClass: 10, attrQuality: 5, attrCount: 4}); err != nil {
				t.Fatal(err)
			}
			m.Trigger(cs)

			if got := r.last().Progress[0].Value; got != tc.want {
				t.Fatalf("%s 进度 = %d, 期望 %d", tc.name, got, tc.want)
			}
			if !r.last().Match {
				t.Fatalf("%s 未命中: %+v", tc.name, r.last())
			}
			if acc := c.m[1][0].acc; acc != accOf(tc.name) {
				t.Fatalf("%s 计数方式 = %v", tc.name, acc)
			}
		})
	}
}

func accOf(name string) Acc {
	switch name {
	case "sum":
		return AccSum
	case "count":
		return AccCount
	case "max":
		return AccMax
	case "min":
		return AccMin
	case "avg":
		return AccAvg
	case "value":
		return AccValue
	default:
		return AccFirst
	}
}

// 一次事件两条记录：count() 计一次，sum 累加两条。
func TestEventCountIsPerEvent(t *testing.T) {
	b := &bag{}
	m, c, plans := newTestManager(t, b)
	r := &recorder{}
	register(t, m, plans, 1, mustParse(t, "Event(event_id=1001 & item_class=10, count()) >= 2"), r.handler)

	for i := 0; i < 2; i++ {
		cs := NewChangeSet()
		if err := cs.Event(1001); err != nil {
			t.Fatal(err)
		}
		for j := 0; j < 3; j++ {
			if err := cs.EventValue(map[Attr]int64{attrClass: 10, attrCount: 1}); err != nil {
				t.Fatal(err)
			}
		}
		m.Trigger(cs)
	}
	if got, _ := c.Read(1, 0, AccCount); got != 2 {
		t.Fatalf("两次事件（每次三条记录）计次 = %d, 期望 2", got)
	}
	if !r.last().Match {
		t.Fatalf("应命中: %+v", r.last())
	}
}

func TestEventOwn(t *testing.T) {
	b := &bag{}
	m, _, plans := newTestManager(t, b)
	r := &recorder{}
	e := mustParse(t, "Event(event_id=1001, count(), own(Item(item_class=2001 & item_quality>3))) >= 1")
	register(t, m, plans, 1, e, r.handler)

	cs := NewChangeSet()
	if err := cs.Event(1001); err != nil {
		t.Fatal(err)
	}
	m.Trigger(cs)
	if r.last().Match {
		t.Fatalf("own 不满足时不应计数: %+v", r.last())
	}

	b.items = []rec{item(2001, 5, 1, 1)}
	cs2 := NewChangeSet()
	if err := cs2.Event(1001); err != nil {
		t.Fatal(err)
	}
	cs2.State(domainItem, attrClass, 0, 2001)
	m.Trigger(cs2)
	if !r.last().Match || r.last().Progress[0].Value != 1 {
		t.Fatalf("own 满足后应计数: %+v", r.last())
	}
}

func TestOwnSharesStateQueryWithOuterLeaf(t *testing.T) {
	b := &bag{items: []rec{item(2001, 5, 1, 1)}}
	m, counter, plans := newTestManager(t, b)
	e := mustParse(t, "Item(item_class=2001 & item_quality>3) >= 1 & Event(event_id=1001, count(), own(Item(item_class=2001 & item_quality>3))) >= 1")
	if err := plans.Add(e); err != nil {
		t.Fatal(err)
	}
	for _, key := range []uint64{1, 2} {
		if err := m.Register(key, e, nil); err != nil {
			t.Fatal(err)
		}
	}

	before := b.evals
	cs := NewChangeSet()
	if err := cs.Event(1001); err != nil {
		t.Fatal(err)
	}
	cs.State(domainItem, attrClass, 2001, 2001)
	m.Trigger(cs)
	if got := b.evals - before; got != 1 {
		t.Fatalf("普通状态叶与 own 在一轮内查询 %d 次，期望 1 次", got)
	}
	for _, key := range []uint64{1, 2} {
		if got, has := counter.Read(key, 1, AccCount); !has || got != 1 {
			t.Fatalf("实例 %d 事件计数 = %d (has=%v)，期望 1", key, got, has)
		}
	}
}

func TestOwnStateChangeDirtiesWithoutNotify(t *testing.T) {
	b := &bag{}
	m, counter, plans := newTestManager(t, b)
	r := &recorder{}
	register(t, m, plans, 1, mustParse(t, "Event(event_id=1001, count(), own(Item(item_class=2001 & item_quality>3))) >= 1"), r.handler)

	fireEvent := func() {
		t.Helper()
		cs := NewChangeSet()
		if err := cs.Event(1001); err != nil {
			t.Fatal(err)
		}
		m.Trigger(cs)
	}
	fireEvent() // own=false，填充共享缓存。
	if len(r.results) != 2 {
		t.Fatalf("首次事件后回调次数 = %d，期望 2", len(r.results))
	}

	b.items = []rec{item(2001, 5, 1, 1)}
	stateChange := NewChangeSet()
	stateChange.State(domainItem, attrClass, 0, 2001)
	m.Trigger(stateChange)
	if len(r.results) != 2 {
		t.Fatalf("own 状态变化不应唤醒计划，回调次数 = %d", len(r.results))
	}
	if _, has := counter.Read(1, 0, AccCount); has {
		t.Fatal("own 状态变化不应更新 Counter")
	}

	fireEvent()
	if got, has := counter.Read(1, 0, AccCount); !has || got != 1 {
		t.Fatalf("标脏后事件计数 = %d (has=%v)，期望 1", got, has)
	}
}

func TestOwnUsesRoundSharedState(t *testing.T) {
	b := &bag{items: []rec{item(2001, 5, 1, 1)}}
	m, counter, plans := newTestManager(t, b)
	e := mustParse(t, "Event(event_id=1001, count(), own(Item(item_class=2001 & item_quality>3))) >= 1")
	if err := plans.Add(e); err != nil {
		t.Fatal(err)
	}
	mutated := false
	h := func(res Result) bool {
		if res.Round == 0 || mutated {
			return false
		}
		mutated = true
		b.items = nil
		cs := NewChangeSet()
		cs.State(domainItem, attrClass, 2001, 0)
		m.Trigger(cs)
		return false
	}
	if err := m.Register(1, e, h); err != nil {
		t.Fatal(err)
	}
	if err := m.Register(2, e, nil); err != nil {
		t.Fatal(err)
	}
	register(t, m, plans, 3, mustParse(t, "false"), nil)

	fireEvent := func() {
		t.Helper()
		cs := NewChangeSet()
		if err := cs.Event(1001); err != nil {
			t.Fatal(err)
		}
		m.Trigger(cs)
	}
	fireEvent()
	for _, key := range []uint64{1, 2} {
		if got, has := counter.Read(key, 0, AccCount); !has || got != 1 {
			t.Fatalf("同一轮实例 %d 未共享 own 状态: value=%d has=%v", key, got, has)
		}
	}

	fireEvent()
	for _, key := range []uint64{1, 2} {
		if got, has := counter.Read(key, 0, AccCount); !has || got != 1 {
			t.Fatalf("后续轮未使用标脏后的 own 状态: key=%d value=%d has=%v", key, got, has)
		}
	}
}

func TestEventPrefilter(t *testing.T) {
	b := &bag{}
	m, c, plans := newTestManager(t, b)
	r := &recorder{}
	register(t, m, plans, 1, mustParse(t, "Event(event_id=1001 & item_class=10, count()) >= 1"), r.handler)

	// 不同事件 id：不进入候选。
	cs := NewChangeSet()
	if err := cs.Event(1002); err != nil {
		t.Fatal(err)
	}
	m.Trigger(cs)
	if _, ok := c.Read(1, 0, AccCount); ok {
		t.Fatal("事件 id 不匹配时不应计数")
	}

	// 同一事件 id，但记录属性不满足过滤器。
	cs2 := NewChangeSet()
	if err := cs2.Event(1001); err != nil {
		t.Fatal(err)
	}
	if err := cs2.EventValue(map[Attr]int64{attrClass: 99}); err != nil {
		t.Fatal(err)
	}
	m.Trigger(cs2)
	if _, ok := c.Read(1, 0, AccCount); ok {
		t.Fatal("过滤条件不满足时不应计数")
	}
}

// Handler 内再次 Trigger 应排队，并且排队的是深拷贝，Reset 原对象不影响。
func TestHandlerQueueAndClone(t *testing.T) {
	b := &bag{}
	m, c, plans := newTestManager(t, b)
	queued := false
	h := func(Result) bool {
		if !queued {
			queued = true
			inner := NewChangeSet()
			if err := inner.Event(1001); err != nil {
				t.Fatal(err)
			}
			if err := inner.EventValue(map[Attr]int64{attrClass: 10}); err != nil {
				t.Fatal(err)
			}
			m.Trigger(inner)
			inner.Reset() // 排队的是深拷贝，Reset 不应影响已排队的触发
		}
		return false
	}
	register(t, m, plans, 1, mustParse(t, "Event(event_id=1001 & item_class=10, count()) >= 1"), h)

	if got, _ := c.Read(1, 0, AccCount); got != 1 {
		t.Fatalf("排队触发应计 1 次，得到 %d", got)
	}
}

func TestResultProgressLifetime(t *testing.T) {
	m, _, plans := newTestManager(t, &bag{})
	var results []Result
	h := func(res Result) bool {
		results = append(results, res)
		return false
	}
	register(t, m, plans, 1, mustParse(t, "Event(event_id=1001) >= 2"), h)

	for i := 0; i < 2; i++ {
		cs := NewChangeSet()
		if err := cs.Event(1001); err != nil {
			t.Fatal(err)
		}
		m.Trigger(cs)
	}
	if len(results) != 3 {
		t.Fatalf("回调次数 = %d，期望 3", len(results))
	}
	want := []struct {
		has   bool
		value int64
	}{{false, 0}, {true, 1}, {true, 2}}
	for i, w := range want {
		got := results[i].Progress[0]
		if got.Has != w.has || got.Value != w.value {
			t.Errorf("结果 %d 被后续回调改写: %+v，期望 has=%v value=%d", i, got, w.has, w.value)
		}
	}
	if &results[0].Progress[0] == &results[1].Progress[0] {
		t.Fatal("不同 Result 仍共享 Progress 切片")
	}

	clone := results[0].Clone()
	results[0].Progress[0].Value = 99
	if clone.Progress[0].Value != 0 {
		t.Fatalf("Clone 不再返回独立副本: %+v", clone.Progress[0])
	}
}

func TestLeafNodeIndexAndCounterDel(t *testing.T) {
	b := &bag{items: []rec{item(2, 5, 1, 1)}}
	m, c, plans := newTestManager(t, b)
	done := false
	var lastEventValue int64
	h := func(res Result) bool {
		if len(res.Progress) != 2 {
			t.Fatalf("叶数量 = %d", len(res.Progress))
		}
		if res.Progress[1].Node != 1 {
			t.Fatalf("事件叶编号 = %d, 期望 1", res.Progress[1].Node)
		}
		lastEventValue = res.Progress[1].Value
		if res.Match && !done {
			done = true
			return true
		}
		return false
	}
	register(t, m, plans, 7, mustParse(t, "Item(item_class=2) >= 1 & Event(event_id=1001) >= 3"), h)

	for i := 0; i < 3; i++ {
		cs := NewChangeSet()
		if err := cs.Event(1001); err != nil {
			t.Fatal(err)
		}
		m.Trigger(cs)
	}
	if lastEventValue != 3 {
		t.Fatalf("事件叶累计 = %d, 期望 3", lastEventValue)
	}
	if c.dels != 1 {
		t.Fatalf("条件完成应清理计数，Del 次数 = %d", c.dels)
	}
	if m.Len() != 0 {
		t.Fatalf("条件完成后应注销，Len = %d", m.Len())
	}
}

// 同模板多实例共享一次状态查询，避免不同计划重复读取相同状态。
func TestSharedStateEvaluation(t *testing.T) {
	b := &bag{items: []rec{item(2, 5, 1, 1)}}
	m, _, plans := newTestManager(t, b)
	e := mustParse(t, "Item(item_class=2, sum(item_count)) >= 1")
	if err := plans.Add(e); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 1000; i++ {
		if err := m.Register(uint64(i+1), e, nil); err != nil {
			t.Fatal(err)
		}
	}
	if b.evals != 1 {
		t.Fatalf("1000 个实例注册应只求值 1 次，实际 %d", b.evals)
	}

	cs := NewChangeSet()
	cs.Mark(ExactKey(domainItem, attrClass, 2))
	m.Trigger(cs)
	if b.evals != 2 {
		t.Fatalf("一次触发应只求值 1 次，累计 %d", b.evals)
	}
}

// 含 OR 的过滤器使用通配依赖：任意 class 变化都要唤醒，不能漏选。
func TestWildcardDependency(t *testing.T) {
	b := &bag{items: []rec{item(1, 5, 1, 1)}}
	m, _, plans := newTestManager(t, b)
	r := &recorder{}
	register(t, m, plans, 1, mustParse(t, "Item(item_class=1 | item_class=2, sum(item_count)) >= 1"), r.handler)
	if !r.last().Match {
		t.Fatalf("初始应命中: %+v", r.last())
	}

	b.items = []rec{item(3, 5, 1, 1)}
	cs := NewChangeSet()
	cs.Mark(ExactKey(domainItem, attrClass, 3))
	m.Trigger(cs)
	if r.last().Match {
		t.Fatalf("class=3 时不应命中: %+v", r.last())
	}
}

// 同一个 ChangeSet 既改状态又带事件时：纯状态计划不能被事件粗筛跳过，
// 纯事件计划也不能被状态 Key 唤醒。
func TestMixedStateAndEventTrigger(t *testing.T) {
	b := &bag{items: []rec{item(2, 5, 5, 1)}}
	m, c, plans := newTestManager(t, b)
	state, event, mixed := &recorder{}, &recorder{}, &recorder{}

	register(t, m, plans, 1, mustParse(t, "Item(item_class=2, sum(item_count)) >= 10"), state.handler)
	register(t, m, plans, 2, mustParse(t, "Event(event_id=1001, count()) >= 1"), event.handler)
	register(t, m, plans, 3, mustParse(t, "Item(item_class=2, sum(item_count)) >= 10 & Event(event_id=1001, count()) >= 1"), mixed.handler)

	cs := NewChangeSet()
	if err := cs.Event(1001); err != nil {
		t.Fatal(err)
	}
	b.items = []rec{item(1, 5, 5, 1)} // class 2 -> 1：状态计划的 sum 从 5 变 0
	cs.State(domainItem, attrClass, 2, 1)
	m.Trigger(cs)

	if got := state.last().Progress[0].Value; got != 0 {
		t.Fatalf("纯状态计划未被重算，进度 = %d, 期望 0", got)
	}
	if state.last().Match {
		t.Fatalf("纯状态计划不应命中: %+v", state.last())
	}
	if !event.last().Match {
		t.Fatalf("纯事件计划应命中: %+v", event.last())
	}
	if mixed.last().Match {
		t.Fatalf("混合计划的状态叶不满足，不应命中: %+v", mixed.last())
	}
	if got, _ := c.Read(3, 1, AccCount); got != 1 {
		t.Fatalf("混合计划事件叶累计 = %d, 期望 1", got)
	}

	// 只含无关事件 Key 的触发不应唤醒任何计划。
	before := len(state.results) + len(event.results) + len(mixed.results)
	other := NewChangeSet()
	if err := other.Event(1002); err != nil {
		t.Fatal(err)
	}
	m.Trigger(other)
	if after := len(state.results) + len(event.results) + len(mixed.results); after != before {
		t.Fatalf("无关事件唤醒了计划: %d -> %d", before, after)
	}
}

// 事件 id 是 ChangeSet 的语义字段：只 Mark 事件域 Key 不算一次事件。
func TestEventIDIsExplicit(t *testing.T) {
	b := &bag{}
	m, c, plans := newTestManager(t, b)
	register(t, m, plans, 1, mustParse(t, "Event(event_id=1001, count()) >= 1"), nil)

	cs := NewChangeSet()
	cs.Mark(ExactKey(SourceEvent, eventAttrID, 1001))
	m.Trigger(cs)
	if _, ok := c.Read(1, 0, AccCount); ok {
		t.Fatal("只 Mark 事件 Key 不应被当作一次事件")
	}

	real := NewChangeSet()
	if err := real.Event(1001); err != nil {
		t.Fatal(err)
	}
	real.Reset()
	if err := real.EventValue(map[Attr]int64{attrClass: 10}); err != ErrEventMissing {
		t.Fatalf("Reset 后应要求重新 Event，得到 %v", err)
	}
}

// 排队触发的深拷贝必须保留事件身份与记录。
func TestChangeSetCloneKeepsEvent(t *testing.T) {
	cs := NewChangeSet()
	if err := cs.Event(1001); err != nil {
		t.Fatal(err)
	}
	if err := cs.EventValue(map[Attr]int64{attrClass: 10, attrCount: 3}); err != nil {
		t.Fatal(err)
	}
	cp := cs.clone()
	cs.Reset()

	if cp.eventID() != 1001 {
		t.Fatalf("clone 后事件 id = %d, 期望 1001", cp.eventID())
	}
	if len(cp.records) != 1 || len(cp.records[0].values) != 2 {
		t.Fatalf("clone 后记录 = %+v", cp.records)
	}
	if cs.eventID() != 0 || len(cs.records) != 0 {
		t.Fatalf("Reset 未清空: event=%d records=%d", cs.eventID(), len(cs.records))
	}
}

// 触发时按注册顺序回调，而不是按实例键或 map 顺序。
func TestRegistrationOrder(t *testing.T) {
	b := &bag{items: []rec{item(2, 5, 1, 1)}}
	m, _, plans := newTestManager(t, b)
	e := mustParse(t, "Item(item_class=2) >= 1")
	if err := plans.Add(e); err != nil {
		t.Fatal(err)
	}
	var order []uint64
	for _, k := range []uint64{3, 1, 2} {
		key := k
		if err := m.Register(key, e, func(Result) bool {
			order = append(order, key)
			return false
		}); err != nil {
			t.Fatal(err)
		}
	}

	order = nil
	cs := NewChangeSet()
	cs.Mark(ExactKey(domainItem, attrClass, 2))
	m.Trigger(cs)

	if len(order) != 3 || order[0] != 3 || order[1] != 1 || order[2] != 2 {
		t.Fatalf("回调顺序 = %v, 期望 [3 1 2]", order)
	}
}

// 回调内注销其他实例：只留下空洞，不打断本轮遍历。
func TestCancelDuringDispatch(t *testing.T) {
	b := &bag{items: []rec{item(2, 5, 1, 1)}}
	m, _, plans := newTestManager(t, b)
	e := mustParse(t, "Item(item_class=2) >= 1")
	if err := plans.Add(e); err != nil {
		t.Fatal(err)
	}
	armed := false
	var order []uint64
	for _, k := range []uint64{1, 2, 3} {
		key := k
		h := func(Result) bool {
			if armed && key == 1 {
				m.Unregister(2)
			}
			order = append(order, key)
			return false
		}
		if err := m.Register(key, e, h); err != nil {
			t.Fatal(err)
		}
	}

	armed = true
	order = nil
	cs := NewChangeSet()
	cs.Mark(ExactKey(domainItem, attrClass, 2))
	m.Trigger(cs)

	if len(order) != 2 || order[0] != 1 || order[1] != 3 {
		t.Fatalf("回调顺序 = %v, 期望 [1 3]", order)
	}
	if m.Len() != 2 {
		t.Fatalf("注销后 Len = %d, 期望 2", m.Len())
	}
	p := m.plans[e.signature()]
	if len(p.active) != 2 || p.activeCount != 2 || p.dirty {
		t.Fatalf("本轮结束后墓碑应已清理: len=%d count=%d dirty=%v", len(p.active), p.activeCount, p.dirty)
	}
}

// 触发之外的注销立即回收；注册按注册顺序追加。
func TestUnregisterReclaimsSlot(t *testing.T) {
	b := &bag{items: []rec{item(2, 5, 1, 1)}}
	m, _, plans := newTestManager(t, b)
	e := mustParse(t, "Item(item_class=2) >= 1")
	if err := plans.Add(e); err != nil {
		t.Fatal(err)
	}
	for i := 1; i <= 3; i++ {
		if err := m.Register(uint64(i), e, nil); err != nil {
			t.Fatal(err)
		}
	}
	p := m.plans[e.signature()]
	m.Unregister(3)
	if len(p.active) != 2 || p.activeCount != 2 {
		t.Fatalf("尾部注销后 len=%d count=%d, 期望 2/2", len(p.active), p.activeCount)
	}

	if err := m.Register(4, e, nil); err != nil {
		t.Fatal(err)
	}
	if len(p.active) != 3 || p.activeCount != 3 {
		t.Fatalf("复用尾部后 len=%d count=%d, 期望 3/3", len(p.active), p.activeCount)
	}
	if p.active[0].key != 1 || p.active[1].key != 2 || p.active[2].key != 4 {
		t.Fatalf("顺序 = [%d %d %d], 期望 [1 2 4]", p.active[0].key, p.active[1].key, p.active[2].key)
	}
}

// 批量注销后 active 只保留活跃实例，注册顺序不变。
func TestBulkUnregister(t *testing.T) {
	b := &bag{items: []rec{item(2, 5, 1, 1)}}
	m, _, plans := newTestManager(t, b)
	e := mustParse(t, "Item(item_class=2) >= 1")
	if err := plans.Add(e); err != nil {
		t.Fatal(err)
	}
	for i := 1; i <= 100; i++ {
		if err := m.Register(uint64(i), e, nil); err != nil {
			t.Fatal(err)
		}
	}
	for i := 1; i <= 90; i++ {
		m.Unregister(uint64(i))
	}

	count := 0
	if err := m.Register(101, e, func(Result) bool { count++; return false }); err != nil {
		t.Fatal(err)
	}
	count = 0
	cs := NewChangeSet()
	cs.Mark(ExactKey(domainItem, attrClass, 2))
	m.Trigger(cs)
	if count != 1 {
		t.Fatalf("压缩后回调次数 = %d, 期望 1", count)
	}
	if m.Len() != 11 {
		t.Fatalf("Len = %d, 期望 11", m.Len())
	}
}

func TestRegisterErrors(t *testing.T) {
	b := &bag{}
	m, _, plans := newTestManager(t, b)
	e := mustParse(t, "Item(item_class=2) >= 1")

	if err := m.Register(1, e, nil); err != ErrUnknownPlan {
		t.Fatalf("未登记计划应报错，得到 %v", err)
	}
	if err := plans.Add(e); err != nil {
		t.Fatal(err)
	}
	if err := m.Register(1, nil, nil); err != ErrNilExpr {
		t.Fatalf("nil 表达式应报错，得到 %v", err)
	}
	if err := m.Register(1, e, nil); err != nil {
		t.Fatal(err)
	}
	if err := m.Register(1, e, nil); err != ErrDuplicate {
		t.Fatalf("重复实例应报错，得到 %v", err)
	}
	if _, err := NewManager[uint64](nil, b, plans); err != ErrNilCounter {
		t.Fatalf("nil Counter 应报错，得到 %v", err)
	}
	if _, err := NewManager(newMemCounter[uint64](), b, nil); err != ErrNilPlans {
		t.Fatalf("nil Plans 应报错，得到 %v", err)
	}
	var nilMgr *Manager[uint64]
	if err := nilMgr.Register(1, e, nil); err != ErrNilManager {
		t.Fatalf("nil Manager 应报错，得到 %v", err)
	}
}

func TestParseErrors(t *testing.T) {
	cases := []struct {
		expr string
		want string
	}{
		{"Item()", "必须带过滤条件"},
		{"Event()", "需要 event_id"},
		{"Event(event_id=0)", "不能为 0"},
		{"Event(event_id=1, own(Event(event_id=2)))", "own(...) 内不能使用 Event"},
		{"Event(event_id=1, count(), typo(true))", "期望 own(...)"},
		{"Item(item_class=1) <1,2", "只能有一个值"},
		{"Item(item_class=1,)", "期望聚合函数"},
		{"Item(unknown=1)", "未知属性"},
		{"Item(item_class=1) !", "多余的"},
		{"Item(item_class=1) 1-2-3", "多余的"},
		{"Item(item_class 3-1)", "区间起点"},
		{"count(1)", "未知叶子"},
	}
	for _, tc := range cases {
		_, err := Parse(tc.expr, testCfg)
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Fatalf("Parse(%q) 错误 = %v, 期望包含 %q", tc.expr, err, tc.want)
		}
	}
}

func TestParseNegativeRanges(t *testing.T) {
	for _, expr := range []string{
		"Item(item_class -3--1)",
		"Item(item_class=1) -3--1",
	} {
		t.Run(expr, func(t *testing.T) {
			if _, err := Parse(expr, testCfg); err != nil {
				t.Fatalf("Parse(%q) 拒绝了负数区间: %v", expr, err)
			}
		})
	}
}

func TestParseConstants(t *testing.T) {
	b := &bag{}
	m, _, plans := newTestManager(t, b)
	r := &recorder{}
	register(t, m, plans, 1, mustParse(t, "true"), r.handler)
	if !r.last().Match {
		t.Fatalf("true 应恒真: %+v", r.last())
	}
	register(t, m, plans, 2, mustParse(t, "false | Item(item_class=2) >= 1"), r.handler)
	if r.last().Match {
		t.Fatalf("空集合不应命中: %+v", r.last())
	}
}

// Query 精确候选只从纯 AND 等值谓词推导，业务可通过只读方法直接分桶。
func TestQueryIndex(t *testing.T) {
	b := &bag{items: []rec{item(2, 5, 1, 7)}}
	m, _, plans := newTestManager(t, b)
	register(t, m, plans, 1, mustParse(t, "Item(item_tid=7 & item_class=2, sum(item_count)) >= 1"), nil)

	q := b.lastQuery
	if !q.HasIndex() {
		t.Fatal("纯 AND 等值过滤应具备精确索引")
	}
	if v, ok := q.ExactValue(attrTid); !ok || v != 7 {
		t.Fatalf("ExactValue(attrTid) = (%d, %v)，期望 (7, true)", v, ok)
	}
	if v, ok := q.ExactValue(attrClass); !ok || v != 2 {
		t.Fatalf("ExactValue(attrClass) = (%d, %v)，期望 (2, true)", v, ok)
	}
	if q.IndexLen(attrTid) != 1 || q.IndexLen(attrClass) != 1 || q.IndexLen(attrQuality) != 0 {
		t.Fatalf("IndexLen 异常: tid=%d class=%d quality=%d", q.IndexLen(attrTid), q.IndexLen(attrClass), q.IndexLen(attrQuality))
	}

	// 含 OR 时退化为通配依赖，不给精确索引。
	b2 := &bag{items: []rec{item(2, 5, 1, 7)}}
	m2, _, plans2 := newTestManager(t, b2)
	register(t, m2, plans2, 1, mustParse(t, "Item(item_tid=7 | item_tid=8, sum(item_count)) >= 1"), nil)
	if b2.lastQuery.HasIndex() || b2.lastQuery.IndexValues(attrTid) != nil {
		t.Fatalf("含 OR 时不应给精确索引: %v", b2.lastQuery.IndexValues(attrTid))
	}
}

// 跨事件的均值按“每次事件的聚合值”再平均，而不是展开所有记录。
func TestAvgAcrossEvents(t *testing.T) {
	b := &bag{}
	m, c, plans := newTestManager(t, b)
	register(t, m, plans, 1, mustParse(t, "Event(event_id=1001, avg(item_count)) >= 6"), nil)

	first := NewChangeSet()
	if err := first.Event(1001); err != nil {
		t.Fatal(err)
	}
	if err := first.EventValue(map[Attr]int64{attrCount: 2}); err != nil {
		t.Fatal(err)
	}
	if err := first.EventValue(map[Attr]int64{attrCount: 4}); err != nil {
		t.Fatal(err)
	}
	m.Trigger(first) // 本次均值为 3

	second := NewChangeSet()
	if err := second.Event(1001); err != nil {
		t.Fatal(err)
	}
	if err := second.EventValue(map[Attr]int64{attrCount: 10}); err != nil {
		t.Fatal(err)
	}
	m.Trigger(second) // 本次均值为 10

	if got, _ := c.Read(1, 0, AccAvg); got != 6 {
		t.Fatalf("跨事件均值 = %d, 期望 (3+10)/2 = 6", got)
	}
}

func TestEventAvgInt64Overflow(t *testing.T) {
	const maxInt int64 = 9223372036854775807
	const minInt int64 = -maxInt - 1
	tests := []struct {
		name   string
		values []int64
		want   int64
	}{
		{"positive_overflow", []int64{maxInt, maxInt}, maxInt},
		{"negative_overflow", []int64{minInt, minInt}, minInt},
		{"overflow_before_mixed_signs", []int64{maxInt, maxInt, minInt}, 3074457345618258602},
		{"negative_fraction_truncates_toward_zero", []int64{minInt, minInt, minInt + 1}, minInt + 1},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			m, counter, plans := newTestManager(t, &bag{})
			register(t, m, plans, 1, mustParse(t, "Event(event_id=1001, avg(item_count)) >= 1"), nil)

			cs := NewChangeSet()
			if err := cs.Event(1001); err != nil {
				t.Fatal(err)
			}
			for _, value := range tc.values {
				if err := cs.EventValue(map[Attr]int64{attrCount: value}); err != nil {
					t.Fatal(err)
				}
			}
			m.Trigger(cs)

			if got, has := counter.Read(1, 0, AccAvg); !has || got != tc.want {
				t.Fatalf("事件均值 = %d (has=%v)，期望 %d；输入 %v", got, has, tc.want, tc.values)
			}
		})
	}
}

// 同一事件内 value 取最后一条匹配记录，first 取第一条；跨事件 value 覆盖、first 保留。
func TestValueVsFirstWithinEvent(t *testing.T) {
	b := &bag{}
	m, c, plans := newTestManager(t, b)
	register(t, m, plans, 1, mustParse(t, "Event(event_id=1001 & item_class=10, value(item_count)) >= 9"), nil)
	register(t, m, plans, 2, mustParse(t, "Event(event_id=1001 & item_class=10, first(item_count)) >= 7"), nil)

	fire := func(counts ...int64) {
		t.Helper()
		cs := NewChangeSet()
		if err := cs.Event(1001); err != nil {
			t.Fatal(err)
		}
		for _, v := range counts {
			if err := cs.EventValue(map[Attr]int64{attrClass: 10, attrCount: v}); err != nil {
				t.Fatal(err)
			}
		}
		m.Trigger(cs)
	}

	fire(7, 9)
	if got, _ := c.Read(1, 0, AccValue); got != 9 {
		t.Fatalf("同事件内 value = %d, 期望最后一条 9", got)
	}
	if got, _ := c.Read(2, 0, AccFirst); got != 7 {
		t.Fatalf("同事件内 first = %d, 期望第一条 7", got)
	}

	fire(3)
	if got, _ := c.Read(1, 0, AccValue); got != 3 {
		t.Fatalf("跨事件 value = %d, 期望覆盖为 3", got)
	}
	if got, _ := c.Read(2, 0, AccFirst); got != 7 {
		t.Fatalf("跨事件 first = %d, 期望保留 7", got)
	}
}

// value 每次都覆盖为最新观测值。
func TestValueAcrossEvents(t *testing.T) {
	b := &bag{}
	m, c, plans := newTestManager(t, b)
	register(t, m, plans, 1, mustParse(t, "Event(event_id=1001, value(item_count)) >= 9"), nil)

	for _, v := range []int64{7, 9} {
		cs := NewChangeSet()
		if err := cs.Event(1001); err != nil {
			t.Fatal(err)
		}
		if err := cs.EventValue(map[Attr]int64{attrCount: v}); err != nil {
			t.Fatal(err)
		}
		m.Trigger(cs)
	}
	if got, _ := c.Read(1, 0, AccValue); got != 9 {
		t.Fatalf("value = %d, 期望 9", got)
	}
}

// 纯事件场景可以不接 StateSource。
func TestNilStateSource(t *testing.T) {
	c := newMemCounter[uint64]()
	plans := NewPlans()
	m, err := NewManager(c, nil, plans)
	if err != nil {
		t.Fatal(err)
	}
	e := mustParse(t, "Event(event_id=1001) >= 1")
	if err := plans.Add(e); err != nil {
		t.Fatal(err)
	}
	if err := m.Register(1, e, nil); err != nil {
		t.Fatal(err)
	}
	cs := NewChangeSet()
	if err := cs.Event(1001); err != nil {
		t.Fatal(err)
	}
	m.Trigger(cs)
	if got, _ := c.Read(1, 0, AccCount); got != 1 {
		t.Fatalf("纯事件计数 = %d", got)
	}
}

// 同一份 Plans 可跨 Manager 共享，运行期绑定互相独立。
func TestPlansSharedAcrossManagers(t *testing.T) {
	e := mustParse(t, "Item(item_class=2, sum(item_count)) >= 1")
	plans := NewPlans()
	if err := plans.Add(e); err != nil {
		t.Fatal(err)
	}
	b1 := &bag{items: []rec{item(2, 5, 1, 1)}}
	c1 := newMemCounter[uint64]()
	m1, err := NewManager(c1, b1, plans)
	if err != nil {
		t.Fatal(err)
	}
	b2 := &bag{}
	c2 := newMemCounter[uint64]()
	m2, err := NewManager(c2, b2, plans)
	if err != nil {
		t.Fatal(err)
	}
	r1, r2 := &recorder{}, &recorder{}
	if err := m1.Register(1, e, r1.handler); err != nil {
		t.Fatal(err)
	}
	if err := m2.Register(1, e, r2.handler); err != nil {
		t.Fatal(err)
	}
	if !r1.last().Match || r2.last().Match {
		t.Fatalf("两个 Manager 应各自求值: %+v %+v", r1.last(), r2.last())
	}
}

// sum 聚合在 int64 溢出时使用精确求和并饱和，不静默回绕。
func TestEventSumInt64Overflow(t *testing.T) {
	const maxInt int64 = 9223372036854775807
	const minInt int64 = -maxInt - 1
	tests := []struct {
		name   string
		values []int64
		want   int64
	}{
		{"positive_saturates", []int64{maxInt, maxInt}, maxInt},
		{"negative_saturates", []int64{minInt, minInt}, minInt},
		{"overflow_then_back_in_range", []int64{maxInt, maxInt, minInt}, maxInt - 1},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			m, counter, plans := newTestManager(t, &bag{})
			register(t, m, plans, 1, mustParse(t, "Event(event_id=1001, sum(item_count)) >= 1"), nil)
			cs := NewChangeSet()
			if err := cs.Event(1001); err != nil {
				t.Fatal(err)
			}
			for _, value := range tc.values {
				if err := cs.EventValue(map[Attr]int64{attrCount: value}); err != nil {
					t.Fatal(err)
				}
			}
			m.Trigger(cs)
			if got, has := counter.Read(1, 0, AccSum); !has || got != tc.want {
				t.Fatalf("事件求和 = %d (has=%v)，期望 %d；输入 %v", got, has, tc.want, tc.values)
			}
		})
	}
}

// Register 必须拒绝来自另一份 ParseConfig 的同签名表达式。
func TestRegisterRejectsForeignConfig(t *testing.T) {
	shared := mustParse(t, "Item(item_class=2) >= 1")
	plans := NewPlans()
	if err := plans.Add(shared); err != nil {
		t.Fatal(err)
	}
	foreign, err := Parse("Item(item_class=2) >= 1", &ParseConfig{
		StateSystems: map[string]Source{"Item": domainItem},
		Attrs:        map[string]Attr{"item_class": attrQuality},
	})
	if err != nil {
		t.Fatal(err)
	}
	m, err := NewManager(newMemCounter[uint64](), &bag{}, plans)
	if err != nil {
		t.Fatal(err)
	}
	if err := m.Register(1, foreign, nil); err != ErrPlansConfig {
		t.Fatalf("跨 ParseConfig 注册应报 ErrPlansConfig，得到 %v", err)
	}
	if err := m.Register(1, shared, nil); err != nil {
		t.Fatalf("同配置注册应成功: %v", err)
	}
}

// 语义等价的过滤条件（仅括号/结合方式不同）应得到同一查询指纹。
func TestFilterFingerprintCanonical(t *testing.T) {
	fp := func(text string) string {
		t.Helper()
		e := mustParse(t, text)
		return e.(*cond).prog.leaves[0].src.fp
	}
	flat := fp("Item(item_class=1 & item_quality=2 & item_count=3)")
	nested := fp("Item(item_class=1 & (item_quality=2 & item_count=3))")
	if flat != nested {
		t.Fatalf("等价过滤条件应共享指纹:\n%s\n%s", flat, nested)
	}
}

// Mark 在 keys 较多时切换到 map 去重，Reset 后仍然正确。
func TestChangeSetMarkLargeDedup(t *testing.T) {
	cs := NewChangeSet()
	for i := 0; i < 100; i++ {
		k := ExactKey(domainItem, attrClass, int64(i))
		cs.Mark(k)
		cs.Mark(k)
	}
	if got := len(cs.keys); got != 100 {
		t.Fatalf("大集合去重后 key 数 = %d，期望 100", got)
	}
	cs.Reset()
	cs.Mark(ExactKey(domainItem, attrClass, 1))
	if got := len(cs.keys); got != 1 {
		t.Fatalf("Reset 后 key 数 = %d，期望 1", got)
	}
}

// nil ChangeSet 不 panic：返回 error 的方法报错，其余为空操作。
func TestNilChangeSet(t *testing.T) {
	var cs *ChangeSet
	if err := cs.Event(1); err != ErrNilChangeSet {
		t.Fatalf("Event = %v，期望 ErrNilChangeSet", err)
	}
	if err := cs.EventValue(map[Attr]int64{attrClass: 1}); err != ErrNilChangeSet {
		t.Fatalf("EventValue = %v，期望 ErrNilChangeSet", err)
	}
	cs.Mark(ExactKey(domainItem, attrClass, 1))
	cs.State(domainItem, attrClass, 1, 2)
	cs.Reset()
	if !cs.Empty() {
		t.Fatal("nil ChangeSet 应视为空")
	}
}

// 触发过若干轮后再注册，初始回调的 Round 仍必须是 0。
func TestInitialRegistrationRoundIsZero(t *testing.T) {
	m, _, plans := newTestManager(t, &bag{})
	e := mustParse(t, "Event(event_id=1001) >= 1")
	if err := plans.Add(e); err != nil {
		t.Fatal(err)
	}
	cs := NewChangeSet()
	if err := cs.Event(1001); err != nil {
		t.Fatal(err)
	}
	m.Trigger(cs) // round = 1，此时还没有任何注册
	var rounds []uint64
	if err := m.Register(1, e, func(r Result) bool {
		rounds = append(rounds, r.Round)
		return false
	}); err != nil {
		t.Fatal(err)
	}
	if len(rounds) != 1 || rounds[0] != 0 {
		t.Fatalf("初始回调 Round = %v，期望 [0]", rounds)
	}
}

// 相近属性名配合闭区间语法不得发生表达式签名碰撞；等价写法应共享计划。
func TestExprSignatureNoRangeCollision(t *testing.T) {
	const (
		attrA  Attr = 1
		attrA1 Attr = 2
	)
	cfg := &ParseConfig{
		StateSystems: map[string]Source{"Item": domainItem},
		Attrs: map[string]Attr{
			"item_class":  attrA,
			"item_class1": attrA1,
		},
	}
	e1, err := Parse("Item(item_class 12-30)", cfg)
	if err != nil {
		t.Fatal(err)
	}
	e2, err := Parse("Item(item_class1 2-30)", cfg)
	if err != nil {
		t.Fatal(err)
	}
	if e1.signature() == e2.signature() {
		t.Fatalf("语义不同的表达式发生了签名碰撞: %q", e1.signature())
	}
	plans := NewPlans()
	if err := plans.Add(e1); err != nil {
		t.Fatal(err)
	}
	if err := plans.Add(e2); err != nil {
		t.Fatal(err)
	}
	if plans.Len() != 2 {
		t.Fatalf("Plans.Len() = %d，期望 2", plans.Len())
	}

	b := &bag{items: []rec{{attrA: 15, attrA1: 1}}}
	m, err := NewManager(newMemCounter[uint64](), b, plans)
	if err != nil {
		t.Fatal(err)
	}
	r1, r2 := &recorder{}, &recorder{}
	if err := m.Register(1, e1, r1.handler); err != nil {
		t.Fatal(err)
	}
	if err := m.Register(2, e2, r2.handler); err != nil {
		t.Fatal(err)
	}
	if !r1.last().Match || r2.last().Match {
		t.Fatalf("两个条件求值结果错误: r1=%+v r2=%+v", r1.last(), r2.last())
	}

	// 等价写法共享同一计划。
	evShort := mustParse(t, "Event(1001)")
	evFull := mustParse(t, "Event(event_id=1001, count()) >= 1")
	if evShort.signature() != evFull.signature() {
		t.Fatalf("等价事件表达式应共享签名: %q vs %q", evShort.signature(), evFull.signature())
	}
	p2 := NewPlans()
	if err := p2.Add(evShort); err != nil {
		t.Fatal(err)
	}
	if err := p2.Add(evFull); err != nil {
		t.Fatal(err)
	}
	if p2.Len() != 1 {
		t.Fatalf("等价表达式去重后 Plans.Len() = %d，期望 1", p2.Len())
	}
}

// Plans 混用 nil 与非 nil ParseConfig 时无论先后顺序都必须一致报错。
func TestPlansNilConfigConsistency(t *testing.T) {
	var nilPlans *Plans
	eNil, err := Parse("Event(1001) >= 1", nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := nilPlans.Add(eNil); err != ErrNilPlans {
		t.Fatalf("nil Plans.Add = %v，期望 ErrNilPlans", err)
	}
	eCfg := mustParse(t, "Item(item_class=2) >= 1")

	p1 := NewPlans()
	if err := p1.Add(eNil); err != nil {
		t.Fatal(err)
	}
	if err := p1.Add(eCfg); err != ErrPlansConfig {
		t.Fatalf("先 nil 后 cfg 应报 ErrPlansConfig，得到 %v", err)
	}

	p2 := NewPlans()
	if err := p2.Add(eCfg); err != nil {
		t.Fatal(err)
	}
	if err := p2.Add(eNil); err != ErrPlansConfig {
		t.Fatalf("先 cfg 后 nil 应报 ErrPlansConfig，得到 %v", err)
	}
}

// 事件过滤未命中或非合法事件触发时，不应触发冗余回调。
func TestEventFilterMissDoesNotNotify(t *testing.T) {
	b := &bag{}
	m, _, plans := newTestManager(t, b)
	rRange, rOr, rMixed := &recorder{}, &recorder{}, &recorder{}

	register(t, m, plans, 1, mustParse(t, "Event(event_id=1001 & item_quality>3, sum(item_count)) >= 1"), rRange.handler)
	register(t, m, plans, 2, mustParse(t, "Event(event_id=1001 & (item_class=10 | item_class=20), count()) >= 1"), rOr.handler)
	register(t, m, plans, 3, mustParse(t, "Item(item_class=2) >= 1 & Event(event_id=1001 & item_quality>3, count()) >= 1"), rMixed.handler)

	// 事件过滤未命中：仅事件依赖唤醒但无增量，三个计划都不应回调。
	cs := NewChangeSet()
	if err := cs.Event(1001); err != nil {
		t.Fatal(err)
	}
	if err := cs.EventValue(map[Attr]int64{attrClass: 99, attrQuality: 1, attrCount: 5}); err != nil {
		t.Fatal(err)
	}
	m.Trigger(cs)
	if len(rRange.results) != 1 || len(rOr.results) != 1 || len(rMixed.results) != 1 {
		t.Fatalf("事件过滤未命中不应触发回调: range=%d or=%d mixed=%d",
			len(rRange.results), len(rOr.results), len(rMixed.results))
	}

	// 只 Mark 事件 Key 但未调用 Event()：不是合法事件，不应回调。
	fake := NewChangeSet()
	fake.Mark(ExactKey(SourceEvent, eventAttrID, 1001))
	m.Trigger(fake)
	if len(rRange.results) != 1 || len(rOr.results) != 1 || len(rMixed.results) != 1 {
		t.Fatalf("仅 Mark 事件 Key 不应触发回调: range=%d or=%d mixed=%d",
			len(rRange.results), len(rOr.results), len(rMixed.results))
	}

	// 混合计划状态发生变化但事件过滤未命中：状态依赖命中，混合计划必须回调。
	b.items = []rec{item(2, 5, 1, 1)}
	mixedCS := NewChangeSet()
	if err := mixedCS.Event(1001); err != nil {
		t.Fatal(err)
	}
	if err := mixedCS.EventValue(map[Attr]int64{attrQuality: 1}); err != nil {
		t.Fatal(err)
	}
	mixedCS.State(domainItem, attrClass, 0, 2)
	m.Trigger(mixedCS)
	if len(rRange.results) != 1 || len(rOr.results) != 1 || len(rMixed.results) != 2 {
		t.Fatalf("状态变化仅应回调混合计划: range=%d or=%d mixed=%d",
			len(rRange.results), len(rOr.results), len(rMixed.results))
	}
}

// Handler 发生 panic 被外层 recover 后，Manager 状态必须恢复干净。
func TestHandlerPanicRecovery(t *testing.T) {
	b := &bag{}
	m, counter, plans := newTestManager(t, b)
	e := mustParse(t, "Event(event_id=1001) >= 2")
	if err := plans.Add(e); err != nil {
		t.Fatal(err)
	}

	shouldPanic := false
	panicked := false
	h1 := func(res Result) bool {
		if shouldPanic && res.Round > 0 {
			shouldPanic = false
			// 在 panic 前向队列提交一个 Register 和一个 Trigger，验证 recover 后不会污染后续状态。
			if err := m.Register(2, e, nil); err != nil {
				t.Errorf("queued Register: %v", err)
			}
			inner := NewChangeSet()
			_ = inner.Event(1001)
			m.Trigger(inner)
			panic("handler boom")
		}
		return false
	}
	if err := m.Register(1, e, h1); err != nil {
		t.Fatal(err)
	}

	shouldPanic = true
	func() {
		defer func() {
			if recover() != nil {
				panicked = true
			}
		}()
		cs := NewChangeSet()
		if err := cs.Event(1001); err != nil {
			t.Fatal(err)
		}
		m.Trigger(cs)
	}()
	if !panicked {
		t.Fatal("期望捕获 Handler panic")
	}
	if m.busy {
		t.Fatal("panic 恢复后 busy 必须重置为 false")
	}
	if len(m.queue) != 0 || len(m.affected) != 0 {
		t.Fatalf("panic 恢复后队列与 affected 应已清空: queue=%d affected=%d", len(m.queue), len(m.affected))
	}
	// 尚未激活的排队注册 2 应被清理，允许重新注册。
	if m.Len() != 1 {
		t.Fatalf("panic 恢复后 Len = %d，期望 1", m.Len())
	}
	r2 := &recorder{}
	if err := m.Register(2, e, r2.handler); err != nil {
		t.Fatalf("清理后重新注册 key=2 失败: %v", err)
	}

	// 后续正常 Trigger 不应重复执行上次残留的排队命令。
	cs2 := NewChangeSet()
	if err := cs2.Event(1001); err != nil {
		t.Fatal(err)
	}
	m.Trigger(cs2)
	if got, _ := counter.Read(1, 0, AccCount); got != 2 {
		t.Fatalf("key=1 计数 = %d，期望 2", got)
	}
	if got, _ := counter.Read(2, 0, AccCount); got != 1 {
		t.Fatalf("key=2 计数 = %d，期望 1", got)
	}
}

// Query 精确候选对同属性重复等值谓词必须去重排序，且 IndexValues 返回独立副本防污染。
func TestQueryIndexDedup(t *testing.T) {
	b := &bag{items: []rec{item(2, 5, 1, 1)}}
	m, _, plans := newTestManager(t, b)
	register(t, m, plans, 1, mustParse(t, "Item(item_class=2,1 & item_class=2,3, sum(item_count)) >= 1"), nil)

	q := b.lastQuery
	got := q.IndexValues(attrClass)
	want := []int64{1, 2, 3}
	if len(got) != len(want) {
		t.Fatalf("IndexValues(attrClass) = %v，期望 %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("IndexValues(attrClass) = %v，期望 %v", got, want)
		}
	}

	// 修改返回的副本绝不能污染框架内部索引。
	got[0] = 999
	var visited []int64
	q.ForEachIndex(attrClass, func(v int64) bool {
		visited = append(visited, v)
		return true
	})
	if len(visited) != 3 || visited[0] != 1 || visited[1] != 2 || visited[2] != 3 {
		t.Fatalf("修改 IndexValues 副本污染了内部索引: %v", visited)
	}

	// ForEachIndex 支持返回 false 提前终止，且 nil 回调安全。
	q.ForEachIndex(attrClass, nil)
	var early []int64
	q.ForEachIndex(attrClass, func(v int64) bool {
		early = append(early, v)
		return len(early) < 2
	})
	if len(early) != 2 || early[0] != 1 || early[1] != 2 {
		t.Fatalf("ForEachIndex 提前终止异常: %v", early)
	}
}

// Compact 回收无活跃实例的计划、依赖索引与无人引用的状态槽，且不破坏共享状态槽。
func TestManagerCompact(t *testing.T) {
	b := &bag{items: []rec{item(2, 5, 1, 1), item(3, 5, 1, 2)}}
	m, _, plans := newTestManager(t, b)
	eShared1 := mustParse(t, "Item(item_class=2, sum(item_count)) >= 1")
	eShared2 := mustParse(t, "Item(item_class=2, sum(item_count)) >= 2")
	eIdle := mustParse(t, "Item(item_class=3, sum(item_count)) >= 1")

	register(t, m, plans, 1, eShared1, nil)
	register(t, m, plans, 2, eShared2, nil)
	register(t, m, plans, 3, eIdle, nil)

	// 注销 eShared2 与 eIdle，保留 eShared1（与 eShared2 共享同一个 sourceState）。
	m.Unregister(2)
	m.Unregister(3)
	m.Compact()

	if len(m.plans) != 1 {
		t.Fatalf("Compact 后计划数 = %d，期望 1", len(m.plans))
	}
	if len(m.sources) != 1 {
		t.Fatalf("Compact 后状态槽数 = %d，期望 1", len(m.sources))
	}
	// eIdle 关联的 attrClass=3 精确依赖应已被清理。
	if bucket := m.deps[attrKey{src: domainItem, attr: attrClass}]; bucket == nil || len(bucket.exact[3]) != 0 {
		t.Fatalf("Compact 后应清除空闲计划的精确依赖: %+v", bucket)
	}

	// 回收后重新注册 eIdle 应正常工作。
	r := &recorder{}
	if err := m.Register(4, eIdle, r.handler); err != nil {
		t.Fatalf("Compact 后重新注册失败: %v", err)
	}
	if !r.last().Match {
		t.Fatalf("重新注册后求值失败: %+v", r.last())
	}

	// 回调内调用 Compact 应为空操作且安全。
	r5 := &recorder{}
	if err := m.Register(5, eShared2, func(res Result) bool {
		m.Compact()
		return r5.handler(res)
	}); err != nil {
		t.Fatal(err)
	}
	if len(r5.results) != 1 {
		t.Fatalf("回调内 Compact 影响了正常回调: %d", len(r5.results))
	}
}

// 词法应支持 Unicode 字母标识符并拒绝全角标点/非法字节，校验应拦截 own 保留字并支持负数 event_id。
func TestParserUnicodeAndValidation(t *testing.T) {
	cfg := &ParseConfig{
		StateSystems: map[string]Source{"道具": domainItem},
		Attrs:        map[string]Attr{"品质": attrQuality},
	}
	if _, err := Parse("道具(品质>=3)", cfg); err != nil {
		t.Fatalf("Unicode 标识符解析失败: %v", err)
	}
	for _, bad := range []string{
		"道具（品质>=3）",
		"Item(item_class=1，count())",
		"Item(item_class=1)\u3000",
		"Item(\xff=1)",
	} {
		if _, err := Parse(bad, testCfg); err == nil || !strings.Contains(err.Error(), "非法字符") {
			t.Fatalf("Parse(%q) = %v，期望报非法字符", bad, err)
		}
	}

	ownCfg := &ParseConfig{
		StateSystems: map[string]Source{"own": domainItem},
	}
	if _, err := Parse("true", ownCfg); err == nil || !strings.Contains(err.Error(), "保留字") {
		t.Fatalf("own 作为状态系统名应报保留字错误，得到 %v", err)
	}

	// 负数 event_id 与 ChangeSet.Event 语义一致。
	m, counter, plans := newTestManager(t, &bag{})
	register(t, m, plans, 1, mustParse(t, "Event(-1001) >= 1"), nil)
	register(t, m, plans, 2, mustParse(t, "Event(event_id=-1001) >= 1"), nil)
	cs := NewChangeSet()
	if err := cs.Event(-1001); err != nil {
		t.Fatal(err)
	}
	m.Trigger(cs)
	for _, key := range []uint64{1, 2} {
		if got, has := counter.Read(key, 0, AccCount); !has || got != 1 {
			t.Fatalf("负数 event_id 实例 %d 计数 = %d (has=%v)，期望 1", key, got, has)
		}
	}
}

// 外层逻辑非 !Item(...) / !Event(...) / !!Item(...) 覆盖。
func TestOuterNotExpression(t *testing.T) {
	b := &bag{}
	m, _, plans := newTestManager(t, b)
	rState, rDouble, rEvent := &recorder{}, &recorder{}, &recorder{}

	register(t, m, plans, 1, mustParse(t, "!Item(item_class=2) >= 1"), rState.handler)
	register(t, m, plans, 2, mustParse(t, "!!Item(item_class=2) >= 1"), rDouble.handler)
	register(t, m, plans, 3, mustParse(t, "!Event(event_id=1001) >= 1"), rEvent.handler)

	if !rState.last().Match || rDouble.last().Match || !rEvent.last().Match {
		t.Fatalf("初始取反结果错误: state=%v double=%v event=%v",
			rState.last().Match, rDouble.last().Match, rEvent.last().Match)
	}

	b.items = []rec{item(2, 5, 1, 1)}
	cs := NewChangeSet()
	cs.State(domainItem, attrClass, 0, 2)
	if err := cs.Event(1001); err != nil {
		t.Fatal(err)
	}
	m.Trigger(cs)

	if rState.last().Match || !rDouble.last().Match || rEvent.last().Match {
		t.Fatalf("触发后取反结果错误: state=%v double=%v event=%v",
			rState.last().Match, rDouble.last().Match, rEvent.last().Match)
	}
}

// own(...) 内部支持完整的 &、|、!、true、false 布尔组合。
func TestOwnComplexLogic(t *testing.T) {
	b := &bag{items: []rec{item(10, 5, 1, 1)}}
	m, counter, plans := newTestManager(t, b)

	// (class=10 & !class=20) | class=30 -> 满足
	register(t, m, plans, 1, mustParse(t, "Event(1001, count(), own((Item(item_class=10) & !Item(item_class=20)) | Item(item_class=30))) >= 1"), nil)
	// own(false | (true & Item(item_class=99))) -> 不满足
	register(t, m, plans, 2, mustParse(t, "Event(1001, count(), own(false | (true & Item(item_class=99)))) >= 1"), nil)
	// own(true) -> 恒满足
	register(t, m, plans, 3, mustParse(t, "Event(1001, count(), own(true)) >= 1"), nil)

	cs := NewChangeSet()
	if err := cs.Event(1001); err != nil {
		t.Fatal(err)
	}
	m.Trigger(cs)

	if got, has := counter.Read(1, 0, AccCount); !has || got != 1 {
		t.Fatalf("复合 own 满足时计数 = %d (has=%v)，期望 1", got, has)
	}
	if _, has := counter.Read(2, 0, AccCount); has {
		t.Fatal("复合 own 不满足时不应计数")
	}
	if got, has := counter.Read(3, 0, AccCount); !has || got != 1 {
		t.Fatalf("own(true) 计数 = %d (has=%v)，期望 1", got, has)
	}

	// 加入 class=20 使第一个 own 失效（需标脏）。
	b.items = append(b.items, item(20, 5, 1, 2))
	cs2 := NewChangeSet()
	cs2.State(domainItem, attrClass, 0, 20)
	if err := cs2.Event(1001); err != nil {
		t.Fatal(err)
	}
	m.Trigger(cs2)
	if got, _ := counter.Read(1, 0, AccCount); got != 1 {
		t.Fatalf("own 失效后不应继续计数，得到 %d", got)
	}
}

// 业务主动上报 WildcardKey 应同时命中 exact、wild 与 scopedWild 依赖。
func TestWildcardKeyTrigger(t *testing.T) {
	b := &bag{}
	m, _, plans := newTestManager(t, b)
	rExact, rWild, rScoped := &recorder{}, &recorder{}, &recorder{}

	register(t, m, plans, 1, mustParse(t, "Item(item_class=2) >= 1"), rExact.handler)
	register(t, m, plans, 2, mustParse(t, "Item(item_class>1) >= 1"), rWild.handler)
	register(t, m, plans, 3, mustParse(t, "Item(item_tid=7, sum(item_count)) >= 5"), rScoped.handler)

	b.items = []rec{item(2, 5, 6, 7)}
	cs := NewChangeSet()
	cs.Mark(WildcardKey(domainItem, attrClass))
	cs.Mark(WildcardKey(domainItem, attrCount))
	m.Trigger(cs)

	if !rExact.last().Match || !rWild.last().Match || !rScoped.last().Match {
		t.Fatalf("WildcardKey 应唤醒全部相关计划: exact=%v wild=%v scoped=%v",
			rExact.last().Match, rWild.last().Match, rScoped.last().Match)
	}
}

// Acc.String() 与 cmpOp.String() 覆盖合法值与越界值。
func TestEnumString(t *testing.T) {
	accCases := []struct {
		acc  Acc
		want string
	}{
		{AccValue, "value"},
		{AccCount, "count"},
		{AccSum, "sum"},
		{AccAvg, "avg"},
		{AccMax, "max"},
		{AccMin, "min"},
		{AccFirst, "first"},
		{Acc(0), "?"},
		{Acc(99), "?"},
	}
	for _, tc := range accCases {
		if got := tc.acc.String(); got != tc.want {
			t.Errorf("Acc(%d).String() = %q，期望 %q", tc.acc, got, tc.want)
		}
	}
	cmpCases := []struct {
		op   cmpOp
		want string
	}{
		{cmpEqual, "="},
		{cmpNotEqual, "!="},
		{cmpInRange, "range"},
		{cmpOp(99), "?"},
	}
	for _, tc := range cmpCases {
		if got := tc.op.String(); got != tc.want {
			t.Errorf("cmpOp(%d).String() = %q，期望 %q", tc.op, got, tc.want)
		}
	}
}

// StateRecord 带实体上下文上报，不会因聚合属性通配击穿其他精确过滤计划。
func TestStateRecordScopedIndex(t *testing.T) {
	b := &bag{items: []rec{item(2, 5, 1, 0), item(2, 5, 1, 1)}}
	m, _, plans := newTestManager(t, b)
	recs := make([]*recorder, 10)
	for i := 0; i < 10; i++ {
		recs[i] = &recorder{}
		expr := mustParse(t, "Item(item_tid="+string(rune('0'+i))+", sum(item_count)) >= 10")
		register(t, m, plans, uint64(i+1), expr, recs[i].handler)
	}
	// 无精确等值过滤的状态叶，仍需由普通 wild 正常唤醒。
	rUnscoped := &recorder{}
	register(t, m, plans, 100, mustParse(t, "Item(item_quality>3, sum(item_count)) >= 10"), rUnscoped.handler)

	evalsBefore := b.evals
	b.items[0][attrCount] = 10
	cs := NewChangeSet()
	cs.StateRecord(domainItem,
		AttrValue{Attr: attrTid, Value: 0},
		AttrValue{Attr: attrClass, Value: 2},
		AttrValue{Attr: attrQuality, Value: 5},
		AttrValue{Attr: attrCount, Value: 10},
	)
	if cs.Empty() {
		t.Fatal("StateRecord 后 ChangeSet 不应为空")
	}
	m.Trigger(cs)

	// 仅 tid=0 计划与无精确键的 quality>3 计划应被求值（共 2 次），其余 9 个精确计划不被击穿。
	if got := b.evals - evalsBefore; got != 2 {
		t.Fatalf("StateRecord 应只求值 2 次，实际 %d 次", got)
	}
	if !recs[0].last().Match || !rUnscoped.last().Match {
		t.Fatalf("目标计划未命中: tid0=%+v unscoped=%+v", recs[0].last(), rUnscoped.last())
	}
	for i := 1; i < 10; i++ {
		if len(recs[i].results) != 1 {
			t.Fatalf("无关计划 tid=%d 被误唤醒，回调次数 = %d", i, len(recs[i].results))
		}
	}

	// nil 与 SourceEvent 保护以及 Reset。
	var nilCS *ChangeSet
	nilCS.StateRecord(domainItem, AttrValue{Attr: attrTid, Value: 0})
	cs.Reset()
	if !cs.Empty() {
		t.Fatal("Reset 后 ChangeSet 应为空")
	}
	cs.StateRecord(SourceEvent, AttrValue{Attr: attrTid, Value: 0})
	if !cs.Empty() {
		t.Fatal("StateRecord 传入 SourceEvent 应忽略")
	}
}

// EventFields 免 map 分配追加事件记录与错误校验。
func TestEventFieldsZeroMap(t *testing.T) {
	var nilCS *ChangeSet
	if err := nilCS.EventFields(AttrValue{Attr: attrClass, Value: 1}); err != ErrNilChangeSet {
		t.Fatalf("nil EventFields = %v，期望 ErrNilChangeSet", err)
	}

	cs := NewChangeSet()
	if err := cs.EventFields(AttrValue{Attr: attrClass, Value: 1}); err != ErrEventMissing {
		t.Fatalf("未调用 Event 时 EventFields = %v，期望 ErrEventMissing", err)
	}
	if err := cs.Event(1001); err != nil {
		t.Fatal(err)
	}
	if err := cs.EventFields(AttrValue{Attr: 0, Value: 99}); err != ErrReservedAttr {
		t.Fatalf("保留属性 0 应报 ErrReservedAttr，得到 %v", err)
	}
	if len(cs.records) != 0 {
		t.Fatalf("出错后不应改动 records，得到 %d", len(cs.records))
	}

	m, counter, plans := newTestManager(t, &bag{})
	register(t, m, plans, 1, mustParse(t, "Event(event_id=1001 & item_class=10, sum(item_count)) >= 7"), nil)

	if err := cs.EventFields(AttrValue{Attr: attrClass, Value: 10}, AttrValue{Attr: attrCount, Value: 3}); err != nil {
		t.Fatal(err)
	}
	if err := cs.EventFields(AttrValue{Attr: attrClass, Value: 10}, AttrValue{Attr: attrCount, Value: 4}); err != nil {
		t.Fatal(err)
	}
	m.Trigger(cs)
	if got, has := counter.Read(1, 0, AccSum); !has || got != 7 {
		t.Fatalf("EventFields 求和 = %d (has=%v)，期望 7", got, has)
	}
}

// Schema 不可变快照与同值不同指针的 ParseConfig 兼容。
func TestSchemaImmutableAndSameValueConfig(t *testing.T) {
	badCfg := &ParseConfig{Attrs: map[string]Attr{"bad": 0}}
	if _, err := NewSchema(badCfg); err == nil {
		t.Fatal("非法 ParseConfig 构造 Schema 应报错")
	}

	rawCfg := &ParseConfig{
		StateSystems: map[string]Source{"Item": domainItem},
		Attrs:        map[string]Attr{"item_class": attrClass, "item_count": attrCount},
	}
	schema, err := NewSchema(rawCfg)
	if err != nil {
		t.Fatal(err)
	}
	// 修改原始 map 不应影响已创建的 Schema 快照。
	rawCfg.Attrs["item_class"] = attrQuality
	rawCfg.StateSystems["Item"] = Source(99)

	e1, err := schema.Parse("Item(item_class=2, sum(item_count)) >= 1")
	if err != nil {
		t.Fatal(err)
	}
	// 用另一份内容与快照一致的新 ParseConfig 指针解析，应允许混入同一 Plans 并注册。
	sameValCfg := &ParseConfig{
		StateSystems: map[string]Source{"Item": domainItem},
		Attrs:        map[string]Attr{"item_class": attrClass, "item_count": attrCount},
	}
	e2, err := Parse("Item(item_class=2, sum(item_count)) >= 2", sameValCfg)
	if err != nil {
		t.Fatal(err)
	}

	plans := NewPlans()
	if err := plans.Add(e1); err != nil {
		t.Fatal(err)
	}
	if err := plans.Add(e2); err != nil {
		t.Fatalf("同值 ParseConfig 应允许加入同一 Plans: %v", err)
	}
	m, err := NewManager(NewMemoryCounter[uint64](), &bag{items: []rec{item(2, 1, 3, 1)}}, plans)
	if err != nil {
		t.Fatal(err)
	}
	if err := m.Register(1, e1, nil); err != nil {
		t.Fatal(err)
	}
	if err := m.Register(2, e2, nil); err != nil {
		t.Fatalf("同值 ParseConfig 应允许注册: %v", err)
	}
	if res, ok := m.Eval(1); !ok || !res.Match || res.Progress[0].Value != 3 {
		t.Fatalf("Schema 快照求值错误: ok=%v res=%+v", ok, res)
	}

	// nil Schema 支持纯事件表达式。
	var nilSchema *Schema
	if _, err := nilSchema.Parse("Event(1001) >= 1"); err != nil {
		t.Fatalf("nil Schema 解析纯事件失败: %v", err)
	}
	emptySchema, err := NewSchema(nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := emptySchema.Parse("Event(1001) >= 1"); err != nil {
		t.Fatalf("NewSchema(nil) 解析纯事件失败: %v", err)
	}
}

// AccState.Fold 与并发安全 MemoryCounter 覆盖全部 7 种聚合与溢出保护。
func TestAccStateFoldAndMemoryCounter(t *testing.T) {
	var st AccState
	// 无效 Acc 忽略。
	st.Fold(Acc(0), 10)
	if _, ok := st.Read(AccSum); ok {
		t.Fatal("无效 Acc 不应写入状态")
	}

	// AccSum 正负饱和溢出。
	st.Fold(AccSum, math.MaxInt64)
	st.Fold(AccSum, 100)
	if v, ok := st.Read(AccSum); !ok || v != math.MaxInt64 {
		t.Fatalf("AccSum 正溢出饱和 = (%d, %v)，期望 MaxInt64", v, ok)
	}
	st = AccState{}
	st.Fold(AccSum, math.MinInt64)
	st.Fold(AccSum, -100)
	if v, ok := st.Read(AccSum); !ok || v != math.MinInt64 {
		t.Fatalf("AccSum 负溢出饱和 = (%d, %v)，期望 MinInt64", v, ok)
	}

	// AccAvg 溢出保护。
	st = AccState{}
	st.Fold(AccAvg, math.MaxInt64)
	st.Fold(AccAvg, math.MaxInt64)
	st.Fold(AccAvg, math.MinInt64)
	if v, ok := st.Read(AccAvg); !ok || v != 3074457345618258602 {
		t.Fatalf("AccAvg 溢出均值 = (%d, %v)，期望 3074457345618258602", v, ok)
	}

	// 聚合方式切换重置与 Read 不匹配返回 false。
	st.Fold(AccFirst, 7)
	st.Fold(AccFirst, 9)
	if v, ok := st.Read(AccFirst); !ok || v != 7 {
		t.Fatalf("AccFirst = (%d, %v)，期望 7", v, ok)
	}
	if _, ok := st.Read(AccMax); ok {
		t.Fatal("聚合方式不匹配时 Read 应返回 false")
	}

	// 零值 MemoryCounter 支持全部聚合与并发安全访问。
	var mc MemoryCounter[uint64]
	mc.Update(1, 0, AccCount, 1)
	mc.Update(1, 0, AccCount, 1)
	mc.Update(1, 1, AccMax, 3)
	mc.Update(1, 1, AccMax, 8)
	mc.Update(1, 2, AccMin, 8)
	mc.Update(1, 2, AccMin, 3)
	mc.Update(1, 3, AccValue, 5)
	mc.Update(1, 3, AccValue, 9)

	if v, ok := mc.Read(1, 0, AccCount); !ok || v != 2 {
		t.Fatalf("AccCount = (%d, %v)", v, ok)
	}
	if v, ok := mc.Read(1, 1, AccMax); !ok || v != 8 {
		t.Fatalf("AccMax = (%d, %v)", v, ok)
	}
	if v, ok := mc.Read(1, 2, AccMin); !ok || v != 3 {
		t.Fatalf("AccMin = (%d, %v)", v, ok)
	}
	if v, ok := mc.Read(1, 3, AccValue); !ok || v != 9 {
		t.Fatalf("AccValue = (%d, %v)", v, ok)
	}
	mc.Del(1)
	if _, ok := mc.Read(1, 0, AccCount); ok {
		t.Fatal("Del 后不应再读到数据")
	}

	// 并发读写安全验证。
	shared := NewMemoryCounter[uint64]()
	var wg sync.WaitGroup
	for g := 0; g < 4; g++ {
		id := uint64(g + 1)
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < 100; i++ {
				shared.Update(id, 0, AccCount, 1)
				shared.Read(id, 0, AccCount)
			}
		}()
	}
	wg.Wait()
	for g := 1; g <= 4; g++ {
		if v, ok := shared.Read(uint64(g), 0, AccCount); !ok || v != 100 {
			t.Fatalf("并发计数 key=%d 得到 (%d, %v)，期望 100", g, v, ok)
		}
	}
}

// Manager.Has / Manager.Eval 主动查询快照（含回调内安全重入）。
func TestManagerHasAndEval(t *testing.T) {
	var nilMgr *Manager[uint64]
	if nilMgr.Has(1) {
		t.Fatal("nil Manager.Has 应返回 false")
	}
	if _, ok := nilMgr.Eval(1); ok {
		t.Fatal("nil Manager.Eval 应返回 false")
	}

	b := &bag{items: []rec{item(2, 5, 4, 1)}}
	m, _, plans := newTestManager(t, b)
	if m.Has(1) {
		t.Fatal("未注册键 Has 应返回 false")
	}
	if _, ok := m.Eval(1); ok {
		t.Fatal("未注册键 Eval 应返回 false")
	}

	eState := mustParse(t, "Item(item_class=2, sum(item_count)) >= 10")
	eEvent := mustParse(t, "Event(event_id=1001) >= 2")
	register(t, m, plans, 1, eState, nil)

	// 在 key=2 的回调中重入调用 m.Eval(1)，不应破坏外层上下文。
	var snapInHandler Result
	var snapOK bool
	calls := 0
	register(t, m, plans, 2, eEvent, func(res Result) bool {
		calls++
		snapInHandler, snapOK = m.Eval(1)
		return false
	})

	if !m.Has(1) || !m.Has(2) {
		t.Fatal("已注册键 Has 应返回 true")
	}
	if !snapOK || snapInHandler.Progress[0].Value != 4 {
		t.Fatalf("回调内 Eval(1) = (%+v, %v)，期望 value=4", snapInHandler, snapOK)
	}

	// Eval 不触发 Handler 回调，也不改写计数。
	beforeCalls := calls
	res, ok := m.Eval(2)
	if !ok || res.Match || calls != beforeCalls {
		t.Fatalf("Eval(2) = (%+v, %v), calls=%d (before=%d)", res, ok, calls, beforeCalls)
	}

	m.Unregister(1)
	if m.Has(1) {
		t.Fatal("注销后 Has 应返回 false")
	}
	if _, ok := m.Eval(1); ok {
		t.Fatal("注销后 Eval 应返回 false")
	}
}

// Query.ExactValue 与 sweepDirty 清空底层指针数组。
func TestQueryExactValueAndSweepDirtyClear(t *testing.T) {
	b := &bag{items: []rec{item(2, 5, 1, 7)}}
	m, _, plans := newTestManager(t, b)
	register(t, m, plans, 1, mustParse(t, "Item(item_tid=7 & item_class=1,2, sum(item_count)) >= 1"), nil)

	if v, ok := b.lastQuery.ExactValue(attrTid); !ok || v != 7 {
		t.Fatalf("单精确值 ExactValue(attrTid) = (%d, %v)，期望 (7, true)", v, ok)
	}
	if _, ok := b.lastQuery.ExactValue(attrClass); ok {
		t.Fatal("多候选值 ExactValue(attrClass) 应返回 false")
	}
	if _, ok := b.lastQuery.ExactValue(attrQuality); ok {
		t.Fatal("不存在属性 ExactValue(attrQuality) 应返回 false")
	}

	m.Unregister(1)
	backing := m.dirtyPlans[:cap(m.dirtyPlans)]
	for i, p := range backing {
		if p != nil {
			t.Fatalf("sweepDirty 未清空底层数组下标 %d", i)
		}
	}
}

// StateRecord 漏传某精确过滤属性时自动回退防漏触发，且支持多精确属性联合剪枝与排队深拷贝。
func TestStateRecordGuardFallbackAndJointPrune(t *testing.T) {
	b := &bag{items: []rec{item(2, 5, 1, 7)}}
	m, _, plans := newTestManager(t, b)
	rTid, rClass, rBoth := &recorder{}, &recorder{}, &recorder{}

	register(t, m, plans, 1, mustParse(t, "Item(item_tid=7, sum(item_count)) >= 10"), rTid.handler)
	register(t, m, plans, 2, mustParse(t, "Item(item_class=2, sum(item_count)) >= 10"), rClass.handler)
	register(t, m, plans, 3, mustParse(t, "Item(item_tid=7 & item_class=2, sum(item_count)) >= 10"), rBoth.handler)

	// 场景 1：仅上报 tid=999 与 count=10（漏传 attrClass）。
	// - rTid: 提供了守卫属性 attrTid 且 999 != 7 -> 安全跳过
	// - rBoth: 虽漏传守卫 attrClass，但二次过滤发现 attrTid=999 != 7 -> 精准剪枝
	// - rClass: 漏传守卫 attrClass 且无其他冲突属性 -> 必须回退唤醒，绝不漏触发
	b.items = append(b.items, item(2, 5, 10, 999))
	cs := NewChangeSet()
	cs.StateRecord(domainItem, AttrValue{Attr: attrTid, Value: 999}, AttrValue{Attr: attrCount, Value: 10})
	m.Trigger(cs)

	if len(rTid.results) != 1 {
		t.Fatalf("tid=7 计划被无关 tid=999 误唤醒: %d", len(rTid.results))
	}
	if len(rBoth.results) != 1 {
		t.Fatalf("tid=7&class=2 计划未被联合剪枝: %d", len(rBoth.results))
	}
	if len(rClass.results) != 2 || !rClass.last().Match {
		t.Fatalf("漏传 attrClass 时 class=2 计划应自动回退防漏触发: %+v", rClass.results)
	}

	// 场景 2：传齐 tid=999, class=2, count=20，rBoth 虽命中 exact[class=2]，
	// 但因 tid=999 != 7 仍应被联合剪枝，不误唤醒。
	cs2 := NewChangeSet()
	cs2.StateRecord(domainItem,
		AttrValue{Attr: attrTid, Value: 999},
		AttrValue{Attr: attrClass, Value: 2},
		AttrValue{Attr: attrCount, Value: 20},
	)
	m.Trigger(cs2)
	if len(rBoth.results) != 1 {
		t.Fatalf("传齐属性后 tid=7&class=2 仍被误唤醒: %d", len(rBoth.results))
	}
	if len(rClass.results) != 3 {
		t.Fatalf("class=2 应正常唤醒，实际回调次数 = %d", len(rClass.results))
	}

	// 场景 3：Handler 内排队 StateRecord 深拷贝后立即 Reset 原对象，不得丢失记录。
	queued := false
	b.items[0][attrCount] = 15
	register(t, m, plans, 4, mustParse(t, "Event(1001) >= 1"), func(res Result) bool {
		if res.Round == 0 && !queued {
			queued = true
			inner := NewChangeSet()
			inner.StateRecord(domainItem, AttrValue{Attr: attrTid, Value: 7}, AttrValue{Attr: attrCount, Value: 15})
			m.Trigger(inner)
			inner.Reset()
		}
		return false
	})
	if len(rTid.results) != 2 || !rTid.last().Match {
		t.Fatalf("排队 StateRecord 深拷贝后 Reset 影响了触发: %+v", rTid.results)
	}
}

// AccState 128 位精确跨事件均值：极值累加、正负抵消与余数保留均零漂移。
func TestAccState128BitExactAverage(t *testing.T) {
	tests := []struct {
		name   string
		values []int64
		want   int64
	}{
		{"no_remainder_drift", []int64{math.MaxInt64, math.MaxInt64 - 1, math.MaxInt64, 1}, 6917529027641081855},
		{"min_min", []int64{math.MinInt64, math.MinInt64}, math.MinInt64},
		{"neg_trunc_toward_zero", []int64{math.MinInt64, math.MinInt64, math.MinInt64 + 1}, math.MinInt64 + 1},
		{"cancel_to_zero", []int64{math.MaxInt64, math.MaxInt64, math.MinInt64, math.MinInt64, 2}, 0},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var st AccState
			for _, v := range tc.values {
				st.Fold(AccAvg, v)
			}
			got, ok := st.Read(AccAvg)
			if !ok || got != tc.want {
				t.Fatalf("128 位均值 = (%d, %v)，期望 %d；输入 %v", got, ok, tc.want, tc.values)
			}
		})
	}
}

// 回调内对尚未激活的 regPending 实例调用 Eval 时，Round 必须为 0。
func TestEvalPendingRoundIsZero(t *testing.T) {
	m, _, plans := newTestManager(t, &bag{})
	e := mustParse(t, "Event(1001) >= 1")
	if err := plans.Add(e); err != nil {
		t.Fatal(err)
	}
	var pendingRes Result
	var pendingOK bool
	if err := m.Register(1, e, func(res Result) bool {
		if res.Round == 1 {
			if err := m.Register(2, e, nil); err != nil {
				t.Errorf("queued Register: %v", err)
			}
			pendingRes, pendingOK = m.Eval(2)
		}
		return false
	}); err != nil {
		t.Fatal(err)
	}
	cs := NewChangeSet()
	if err := cs.Event(1001); err != nil {
		t.Fatal(err)
	}
	m.Trigger(cs)
	if !pendingOK || pendingRes.Round != 0 {
		t.Fatalf("regPending Eval = (%+v, %v)，期望 Round=0 且 ok=true", pendingRes, pendingOK)
	}
}

// 复用同一 ParseConfig 指针但在 Plans.Add 之后篡改 map 时，必须被拦截并报 ErrPlansConfig。
func TestPlansDetectsMutatedParseConfig(t *testing.T) {
	cfg := &ParseConfig{
		StateSystems: map[string]Source{"Item": domainItem},
		Attrs:        map[string]Attr{"item_class": attrClass},
	}
	e1, err := Parse("Item(item_class=2) >= 1", cfg)
	if err != nil {
		t.Fatal(err)
	}
	plans := NewPlans()
	if err := plans.Add(e1); err != nil {
		t.Fatal(err)
	}
	// 中途篡改同一个 ParseConfig 的 Attrs map。
	cfg.Attrs["item_class"] = attrQuality
	e2, err := Parse("Item(item_class=2) >= 2", cfg)
	if err != nil {
		t.Fatal(err)
	}
	if err := plans.Add(e2); err != ErrPlansConfig {
		t.Fatalf("篡改同一 ParseConfig 后应报 ErrPlansConfig，得到 %v", err)
	}
}

// 表达式嵌套深度超限时必须优雅报错，不得栈溢出。
func TestParseMaxDepth(t *testing.T) {
	deep := maxParseDepth + 1
	cases := []struct {
		name string
		expr string
	}{
		{"outer_parens", strings.Repeat("(", deep) + "true" + strings.Repeat(")", deep)},
		{"outer_not", strings.Repeat("!", deep) + "true"},
		{"filter_parens", "Item(" + strings.Repeat("(", deep) + "item_class=1" + strings.Repeat(")", deep) + ")"},
		{"filter_not", "Item(" + strings.Repeat("!", deep) + "item_class=1)"},
		{"own_nested_parens", "Event(1001, own(" + strings.Repeat("(", maxParseDepth) + "Item(item_class=1)" + strings.Repeat(")", maxParseDepth) + "))"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := Parse(tc.expr, testCfg); err == nil || !strings.Contains(err.Error(), "嵌套深度超过上限") {
				t.Fatalf("Parse(%s) = %v，期望报嵌套深度超过上限", tc.name, err)
			}
		})
	}

	// 合法深度正常解析。
	okExpr := strings.Repeat("(", 16) + "Item(" + strings.Repeat("(", 16) + "item_class=1" + strings.Repeat(")", 16) + ")" + strings.Repeat(")", 16)
	if _, err := Parse(okExpr, testCfg); err != nil {
		t.Fatalf("合法嵌套深度解析失败: %v", err)
	}
}

// 回调循环触发或单回调超量入队时，必须立即记录超限原因、Register 直接报 ErrQueueOverflow，
// 熔断清理后向 OnQueueOverflow 传入完整上下文原因且不 panic，后续正常触发不受影响。
func TestManagerQueueOverflowCircuitBreaker(t *testing.T) {
	var nilMgr *Manager[uint64]
	nilMgr.SetMaxQueueSteps(10)
	nilMgr.OnQueueOverflow(func(QueueOverflow[uint64]) {})

	// 场景 1：两任务级联循环 + 超限时排队 Register 直接返回 ErrQueueOverflow。
	m, counter, plans := newTestManager(t, &bag{})
	m.SetMaxQueueSteps(16)

	var gotInfo QueueOverflow[uint64]
	overflowCalls := 0
	busyInCallback := true
	m.OnQueueOverflow(func(info QueueOverflow[uint64]) {
		overflowCalls++
		gotInfo = info
		busyInCallback = m.busy
	})

	e1 := mustParse(t, "Event(1001) >= 1")
	e2 := mustParse(t, "Event(1002) >= 1")
	if err := plans.Add(e1); err != nil {
		t.Fatal(err)
	}
	if err := plans.Add(e2); err != nil {
		t.Fatal(err)
	}

	steps := 0
	var regOverflowErr error
	if err := m.Register(1, e1, func(res Result) bool {
		if res.Round == 0 {
			return false
		}
		steps++
		cs := NewChangeSet()
		_ = cs.Event(1002)
		m.Trigger(cs)
		if steps == 8 {
			// 第 14 步先 Trigger(1002) 把队列填满至 16，再 Register(99) 应直接报 ErrQueueOverflow。
			regOverflowErr = m.Register(99, e1, nil)
		}
		return false
	}); err != nil {
		t.Fatal(err)
	}
	if err := m.Register(2, e2, func(res Result) bool {
		if res.Round == 0 {
			return false
		}
		cs := NewChangeSet()
		_ = cs.Event(1001)
		m.Trigger(cs)
		return false
	}); err != nil {
		t.Fatal(err)
	}

	start := NewChangeSet()
	if err := start.Event(1001); err != nil {
		t.Fatal(err)
	}
	m.Trigger(start)

	if !errors.Is(regOverflowErr, ErrQueueOverflow) {
		t.Fatalf("队列满时 Register 应直接返回 ErrQueueOverflow，得到 %v", regOverflowErr)
	}
	if overflowCalls != 1 {
		t.Fatalf("熔断告警回调次数 = %d，期望 1", overflowCalls)
	}
	if !errors.Is(gotInfo, ErrQueueOverflow) {
		t.Fatalf("QueueOverflow 应匹配 ErrQueueOverflow: %v", gotInfo)
	}
	if gotInfo.Cause != OverflowEnqueueRegister || gotInfo.Limit != 16 || gotInfo.Dropped != 1 || !gotInfo.HasKey || gotInfo.LastKey != 1 {
		t.Fatalf("超限上下文不符合预期: %+v (%s)", gotInfo, gotInfo.Error())
	}
	if !strings.Contains(gotInfo.Error(), "cause=enqueue_register") || !strings.Contains(gotInfo.Error(), "last_key=1") {
		t.Fatalf("QueueOverflow.Error() 格式异常: %s", gotInfo.Error())
	}
	if busyInCallback || m.busy {
		t.Fatalf("熔断回调及返回后 busy 应为 false: inCallback=%v after=%v", busyInCallback, m.busy)
	}
	if len(m.queue) != 0 || len(m.affected) != 0 {
		t.Fatalf("熔断后队列与 affected 应已清空: queue=%d affected=%d", len(m.queue), len(m.affected))
	}
	if m.Has(99) {
		t.Fatal("超限被拒的实例 99 不应留在 Manager 中")
	}

	// 恢复默认上限并解除死循环条件后，Manager 仍可正常工作。
	m.SetMaxQueueSteps(0)
	if m.queueLimit() != defaultMaxQueueSteps {
		t.Fatalf("SetMaxQueueSteps(0) 应恢复默认 %d，得到 %d", defaultMaxQueueSteps, m.queueLimit())
	}
	m.Unregister(2)
	before, _ := counter.Read(1, 0, AccCount)
	m.Trigger(start)
	after, _ := counter.Read(1, 0, AccCount)
	if after != before+1 {
		t.Fatalf("熔断恢复后正常触发计数 = %d，期望 %d", after, before+1)
	}

	// 场景 2：单回调内狂发 Trigger 超过上限，当前命令结束后立即熔断，不继续执行后续队列。
	m2, _, plans2 := newTestManager(t, &bag{})
	m2.SetMaxQueueSteps(4)
	var burstInfo QueueOverflow[uint64]
	burstCalls := 0
	m2.OnQueueOverflow(func(info QueueOverflow[uint64]) {
		burstCalls++
		burstInfo = info
	})
	if err := plans2.Add(e1); err != nil {
		t.Fatal(err)
	}
	if err := m2.Register(7, e1, func(res Result) bool {
		if res.Round == 0 {
			return false
		}
		for i := 0; i < 6; i++ {
			cs := NewChangeSet()
			_ = cs.Event(1002)
			m2.Trigger(cs)
		}
		return false
	}); err != nil {
		t.Fatal(err)
	}
	m2.Trigger(start)
	if burstCalls != 1 {
		t.Fatalf("单回调超量 Trigger 应触发 1 次熔断回调，得到 %d", burstCalls)
	}
	// 第 0 步为 start，回调入队 6 次后队列总长 7 > 4，当前步结束后立即熔断清理剩余 6 条。
	if burstInfo.Cause != OverflowExecSteps || burstInfo.Limit != 4 || burstInfo.Steps != 1 || burstInfo.EventID != 1002 || burstInfo.Dropped != 0 || burstInfo.Queued != 6 || burstInfo.HasKey {
		t.Fatalf("单回调超量 Trigger 上下文错误: %+v (%s)", burstInfo, burstInfo.Error())
	}

	// 覆盖 QueueOverflowCause.String() 全部枚举。
	if OverflowExecSteps.String() != "exec_steps" ||
		OverflowEnqueueRegister.String() != "enqueue_register" ||
		QueueOverflowCause(99).String() != "?" {
		t.Fatal("QueueOverflowCause.String() 输出错误")
	}
	noKeyInfo := QueueOverflow[uint64]{Cause: OverflowExecSteps, Limit: 4}
	if !strings.Contains(noKeyInfo.Error(), "cause=exec_steps") {
		t.Fatalf("无 LastKey 时 Error() 格式异常: %s", noKeyInfo.Error())
	}
}

// Expr.String() 返回原始解析文本，便于日志与排障。
func TestExprString(t *testing.T) {
	const raw = "Item(item_class=2, sum(item_count)) >= 10 & Event(1001) >= 2"
	e := mustParse(t, raw)
	if e.String() != raw {
		t.Fatalf("Expr.String() = %q，期望 %q", e.String(), raw)
	}
}

// 外部反序列化传入损坏的 AccState（如 AccAvg 且 N <= 0 或 Sum 越界）时不得除零 panic 或回绕。
func TestAccStateCorruptedDeserialization(t *testing.T) {
	for _, badN := range []int64{-1, -100, 0} {
		s := AccState{Acc: AccAvg, Has: true, N: badN, SumHi: 42, SumLo: 99}
		s.Fold(AccAvg, 50)
		got, ok := s.Read(AccAvg)
		if !ok || got != 50 || s.N != 1 {
			t.Fatalf("N=%d 损坏状态恢复异常: state=%+v got=(%d,%v)", badN, s, got, ok)
		}
	}
	posOverflow := AccState{Acc: AccAvg, Has: true, N: 1, SumHi: math.MaxInt64, SumLo: math.MaxUint64}
	posOverflow.Fold(AccAvg, 10)
	if got, ok := posOverflow.Read(AccAvg); !ok || got != math.MaxInt64 {
		t.Fatalf("正向损坏 SumHi 应饱和到 MaxInt64，得到 (%d, %v)", got, ok)
	}
	negOverflow := AccState{Acc: AccAvg, Has: true, N: 1, SumHi: math.MinInt64, SumLo: 0}
	negOverflow.Fold(AccAvg, -10)
	if got, ok := negOverflow.Read(AccAvg); !ok || got != math.MinInt64 {
		t.Fatalf("负向损坏 SumHi 应饱和到 MinInt64，得到 (%d, %v)", got, ok)
	}
}

// 非 Schema 路径下重复签名计划通过 Plans.Add 后，Register 走 O(1) 校验放行；
// 外部篡改 ParseConfig 后新解析的表达式仍必须被 Register 拦截报 ErrPlansConfig。
func TestPlansVerifiedShortCircuitAndMutatedConfig(t *testing.T) {
	cfg := &ParseConfig{
		StateSystems: map[string]Source{"Item": domainItem},
		Attrs:        map[string]Attr{"item_class": attrClass},
	}
	e1, err := Parse("Item(item_class=2) >= 1", cfg)
	if err != nil {
		t.Fatal(err)
	}
	e2, err := Parse("Item(item_class = 2) >= 1", cfg)
	if err != nil {
		t.Fatal(err)
	}
	plans := NewPlans()
	if err := plans.Add(e1); err != nil {
		t.Fatal(err)
	}
	if err := plans.Add(e2); err != nil {
		t.Fatal(err)
	}
	m, err := NewManager(NewMemoryCounter[uint64](), &bag{}, plans)
	if err != nil {
		t.Fatal(err)
	}
	if err := m.Register(1, e1, nil); err != nil {
		t.Fatalf("e1 注册失败: %v", err)
	}
	if err := m.Register(2, e2, nil); err != nil {
		t.Fatalf("重复签名 e2 注册失败: %v", err)
	}
	// 篡改外部 cfg 后新解析的表达式未在 Plans.Add 校验过，Register 必须报错。
	cfg.Attrs["item_class"] = attrQuality
	e3, err := Parse("Item(item_class=2) >= 1", cfg)
	if err != nil {
		t.Fatal(err)
	}
	if err := m.Register(3, e3, nil); err != ErrPlansConfig {
		t.Fatalf("篡改 cfg 后新解析表达式注册应报 ErrPlansConfig，得到 %v", err)
	}
}

// OnQueueOverflow 告警回调自身 panic 时，Manager 仍应保持非 busy 且后续触发正常。
func TestOnQueueOverflowPanicRecovery(t *testing.T) {
	m, _, plans := newTestManager(t, &bag{})
	m.SetMaxQueueSteps(2)
	e := mustParse(t, "Event(1001) >= 1")
	if err := plans.Add(e); err != nil {
		t.Fatal(err)
	}
	m.OnQueueOverflow(func(QueueOverflow[uint64]) {
		panic("boom in overflow callback")
	})
	if err := m.Register(1, e, func(res Result) bool {
		if res.Round == 0 {
			return false
		}
		for i := 0; i < 3; i++ {
			cs := NewChangeSet()
			_ = cs.Event(1002)
			m.Trigger(cs)
		}
		return false
	}); err != nil {
		t.Fatal(err)
	}
	start := NewChangeSet()
	_ = start.Event(1001)
	var recovered any
	func() {
		defer func() { recovered = recover() }()
		m.Trigger(start)
	}()
	if recovered != "boom in overflow callback" {
		t.Fatalf("未捕获到期望 panic，得到 %v", recovered)
	}
	if m.busy || len(m.queue) != 0 {
		t.Fatalf("onOverflow panic 后状态异常: busy=%v queue=%d", m.busy, len(m.queue))
	}
}
