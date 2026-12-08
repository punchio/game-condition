package condition

import "fmt"

// regState 是注册的生命周期。
type regState uint8

const (
	regPending regState = iota + 1
	regActive
	regCanceled
)

type registration[InstanceKey comparable] struct {
	key   InstanceKey
	plan  *plan[InstanceKey]
	h     Handler
	state regState
}

// plan 是一份表达式在某个 Manager 内的运行期绑定。
type plan[InstanceKey comparable] struct {
	prog     *program
	slots    []*sourceState[InstanceKey]
	ownSlots map[*leafExpr]*sourceState[InstanceKey]
	hasEvent bool // 表达式里是否含事件叶，编译期确定

	// active 按注册顺序保存本计划的实例。注销只把 state 置为 canceled，
	// 数组本身不动，因此在回调里注销不会打断正在进行的遍历；
	// 墓碑由 sweep 在遍历之外统一清理。
	active      []*registration[InstanceKey]
	activeCount int
	dirty       bool // 有待清理的墓碑

	stamp      uint64 // 本轮是否已成为候选
	stateStamp uint64 // 本轮是否有状态依赖命中
}

// sourceState 是一个状态查询的共享求值单元：
// 指纹相同的查询（同数据域、同过滤、同聚合、同属性）只求值一次。
type sourceState[InstanceKey comparable] struct {
	fp    string
	q     Query
	value int64
	has   bool
	dirty bool
}

// depRef 是索引条目：状态依赖带 slot（用于标脏），事件依赖只有 plan。
type depRef[InstanceKey comparable] struct {
	plan      *plan[InstanceKey]
	slot      *sourceState[InstanceKey]
	dirtyOnly bool // 只标脏状态缓存，不唤醒计划
}

type attrKey struct {
	src  Source
	attr Attr
}

// depBucket 是某个 (域, 属性) 上的依赖集合。
// wild 保存无精确过滤条件的通配依赖；scopedWild 按“守卫精确过滤属性”分桶保存附属于
// 精确过滤状态叶的通配依赖（如聚合属性或非等值过滤）：当 StateRecord 已提供该守卫属性时
// O(1) 跳过整桶（避免击穿精确索引），未提供时自动回退扫描（绝不静默漏触发）。
type depBucket[InstanceKey comparable] struct {
	wild       []depRef[InstanceKey]
	scopedWild map[Attr][]depRef[InstanceKey]
	exact      map[int64][]depRef[InstanceKey]
}

type commandKind uint8

const (
	cmdRegister commandKind = iota + 1
	cmdTrigger
)

type command[InstanceKey comparable] struct {
	kind commandKind
	reg  *registration[InstanceKey]
	cs   *ChangeSet
}

// pendingDelta 是某个事件叶在本轮预算出的增量，与实例无关。
type pendingDelta struct {
	lp    *leafPlan
	delta int64
}

// defaultMaxQueueSteps 是单次 run() 默认允许执行的最大命令队列步数（含重入的 Register/Trigger），
// 用于熔断因配表循环触发导致的死循环与内存膨胀。
const defaultMaxQueueSteps = 4096

// QueueOverflowCause 描述触发命令队列超限熔断的直接原因。
type QueueOverflowCause uint8

const (
	// OverflowExecSteps 表示单次触发周期内命令队列步数超过上限。
	OverflowExecSteps QueueOverflowCause = iota + 1
	// OverflowEnqueueRegister 表示在回调内排队 Register 时已达队列上限而被拒绝。
	OverflowEnqueueRegister
)

func (c QueueOverflowCause) String() string {
	switch c {
	case OverflowExecSteps:
		return "exec_steps"
	case OverflowEnqueueRegister:
		return "enqueue_register"
	default:
		return "?"
	}
}

// QueueOverflow 描述一次命令队列超限熔断的上下文原因。
// 它实现 error 接口，且可通过 errors.Is(info, ErrQueueOverflow) 判断。
type QueueOverflow[InstanceKey comparable] struct {
	Cause   QueueOverflowCause // 触发超限的直接原因
	Limit   int                // 本轮生效的队列步数上限
	Steps   int                // 熔断前已执行的命令步数
	Queued  int                // 熔断时尚未执行而被清理的残留命令数
	Dropped int                // 因队列已满在入队时被拒绝的命令数
	Round   uint64             // 发生熔断时的触发轮次
	EventID int64              // 触发超限的事件 ID（非事件或 Register 触发时为 0）
	LastKey InstanceKey        // 触发超限时正在执行回调的实例键（HasKey 为 true 时有效）
	HasKey  bool
}

func (o QueueOverflow[InstanceKey]) Error() string {
	if o.HasKey {
		return fmt.Sprintf("%s (cause=%s, limit=%d, steps=%d, queued=%d, dropped=%d, round=%d, event_id=%d, last_key=%v)",
			ErrQueueOverflow.Error(), o.Cause, o.Limit, o.Steps, o.Queued, o.Dropped, o.Round, o.EventID, o.LastKey)
	}
	return fmt.Sprintf("%s (cause=%s, limit=%d, steps=%d, queued=%d, dropped=%d, round=%d, event_id=%d)",
		ErrQueueOverflow.Error(), o.Cause, o.Limit, o.Steps, o.Queued, o.Dropped, o.Round, o.EventID)
}

func (QueueOverflow[InstanceKey]) Unwrap() error { return ErrQueueOverflow }

// Manager 是条件管理器，一个玩家（owner）一个，非并发安全。
// Counter 与 Plans 由业务持有并在 Manager 间共享；StateSource 绑定到该玩家。
// 零值不可用，请使用 NewManager 创建。
type Manager[InstanceKey comparable] struct {
	counter Counter[InstanceKey]
	state   StateSource
	table   *Plans

	regs    map[InstanceKey]*registration[InstanceKey]
	plans   map[string]*plan[InstanceKey]
	sources map[string]*sourceState[InstanceKey]
	deps    map[attrKey]*depBucket[InstanceKey]

	round      uint64
	queue      []command[InstanceKey]
	affected   []*plan[InstanceKey]
	dirtyPlans []*plan[InstanceKey]
	pending    []pendingDelta
	ctx        evalContext[InstanceKey]
	scratch    []LeafState // 无回调时复用的进度缓冲

	maxSteps        int
	runLimit        int
	onOverflow      func(QueueOverflow[InstanceKey])
	curKey          InstanceKey
	hasCurKey       bool
	overflowCause   QueueOverflowCause
	overflowEvent   int64
	overflowDropped int
	overflowKey     InstanceKey
	overflowHasKey  bool
	busy            bool
}

// NewManager 为一个玩家创建管理器。
//
// counter 与 plans 不能为空；state 可以为空（纯事件计次场景），
// 为空时状态叶取不到值、谓词不满足；own 仍按普通布尔逻辑组合这些结果，
// 例如 own(!Item(...)) 在取反后可能为真。同一份 Counter/Plans 可以跨 Manager 共享，
// 但 Counter 的键需在实例维度带上玩家信息（见 Counter 契约）。
func NewManager[InstanceKey comparable](counter Counter[InstanceKey], state StateSource, plans *Plans) (*Manager[InstanceKey], error) {
	if counter == nil {
		return nil, ErrNilCounter
	}
	if plans == nil {
		return nil, ErrNilPlans
	}
	return &Manager[InstanceKey]{
		counter: counter,
		state:   state,
		table:   plans,
		regs:    make(map[InstanceKey]*registration[InstanceKey]),
		plans:   make(map[string]*plan[InstanceKey]),
		sources: make(map[string]*sourceState[InstanceKey]),
		deps:    make(map[attrKey]*depBucket[InstanceKey]),
		ctx:     evalContext[InstanceKey]{state: state, counter: counter},
	}, nil
}

// Register 注册一个条件实例。注册后会立即求值并回调一次初始进度，Round 为 0。
// 表达式必须与 m 的 Plans 使用同一份 ParseConfig，否则返回 ErrPlansConfig。
// Handler 返回 true 表示条件完成，注册随即移除并清理计数。
func (m *Manager[InstanceKey]) Register(key InstanceKey, e Expr, h Handler) error {
	if m == nil {
		return ErrNilManager
	}
	if e == nil {
		return ErrNilExpr
	}
	if m.regs[key] != nil {
		return ErrDuplicate
	}
	sig := e.signature()
	prog := m.table.get(sig)
	if m.table.hasCfg && !m.table.hasVerified(e, prog) && !sameConfig(m.table.cfg, e.config()) {
		return ErrPlansConfig
	}
	if prog == nil {
		return ErrUnknownPlan
	}
	if m.busy && len(m.queue) >= m.runLimit {
		m.noteOverflow(OverflowEnqueueRegister)
		return ErrQueueOverflow
	}
	p := m.bindPlan(sig, prog)
	reg := &registration[InstanceKey]{key: key, plan: p, h: h, state: regPending}
	m.regs[key] = reg
	m.submit(command[InstanceKey]{kind: cmdRegister, reg: reg})
	return nil
}

// Unregister 取消注册并清理该实例的计数；重复调用安全。
func (m *Manager[InstanceKey]) Unregister(key InstanceKey) {
	if m == nil {
		return
	}
	if reg := m.regs[key]; reg != nil {
		m.cancel(reg)
	}
}

// Len 返回当前注册的实例数（含等待执行的注册）。
func (m *Manager[InstanceKey]) Len() int {
	if m == nil {
		return 0
	}
	return len(m.regs)
}

// Has 报告实例键当前是否已注册（含队列中等待激活的注册）。
func (m *Manager[InstanceKey]) Has(key InstanceKey) bool {
	if m == nil {
		return false
	}
	reg := m.regs[key]
	return reg != nil && reg.state != regCanceled
}

// Eval 基于当前已提交的状态槽缓存与计数器快照主动求值一个已注册实例
// （不穿透强制刷新未标脏的状态槽，不触发 Handler，也不修改 Counter）。
// 业务更新状态后需先通过 Trigger 标脏再读取最新结果。
// 返回的 Result.Progress 为独立切片；对尚未激活的队列内注册（regPending）固定返回 Round=0；
// 若实例未注册返回 (Result{}, false)。可安全地在 Handler 回调内调用。
func (m *Manager[InstanceKey]) Eval(key InstanceKey) (Result, bool) {
	if m == nil {
		return Result{}, false
	}
	reg := m.regs[key]
	if reg == nil || reg.state == regCanceled {
		return Result{}, false
	}
	ctx := evalContext[InstanceKey]{
		state:   m.state,
		counter: m.counter,
		key:     reg.key,
		plan:    reg.plan,
	}
	match, progress := evalPlan(reg.plan, &ctx)
	round := m.round
	if reg.state == regPending {
		round = 0
	}
	return Result{Round: round, Progress: progress, Match: match}, true
}

// Trigger 提交一次业务变化；Handler 内再次调用会自动排队。
// 若单次触发的级联队列步数超过上限（默认 4096，可通过 SetMaxQueueSteps 调整），
// 框架会在当前命令执行结束后熔断、清理残留队列，
// 随后调用 OnQueueOverflow 注册的告警回调（不 panic）。
func (m *Manager[InstanceKey]) Trigger(cs *ChangeSet) {
	if m == nil || cs == nil || cs.empty() {
		return
	}
	if m.busy {
		m.queue = append(m.queue, command[InstanceKey]{kind: cmdTrigger, cs: cs.clone()})
		return
	}
	m.submit(command[InstanceKey]{kind: cmdTrigger, cs: cs})
}

// SetMaxQueueSteps 设置单次触发周期内命令队列允许执行的最大步数。
// limit <= 0 时恢复默认值（4096）；nil 接收者为空操作。
// 若在回调执行期间修改，自下一次顶层触发周期生效。
func (m *Manager[InstanceKey]) SetMaxQueueSteps(limit int) {
	if m == nil {
		return
	}
	m.maxSteps = limit
}

// OnQueueOverflow 设置命令队列步数超限熔断后的告警回调。
// 回调参数 QueueOverflow 携带触发超限的原因、上限、步数、事件 ID 及当前回调实例键，
// 且实现了 error 接口（支持 errors.Is(info, ErrQueueOverflow)）。
// 回调在残留队列与未激活注册清理完毕、Manager 退出 busy 状态后调用，不会 panic。
// 传入 nil 可取消回调；nil 接收者为空操作。
func (m *Manager[InstanceKey]) OnQueueOverflow(fn func(QueueOverflow[InstanceKey])) {
	if m == nil {
		return
	}
	m.onOverflow = fn
}

func (m *Manager[InstanceKey]) noteOverflow(cause QueueOverflowCause) {
	m.overflowDropped++
	if m.overflowCause != 0 {
		return
	}
	m.overflowCause = cause
	m.overflowKey = m.curKey
	m.overflowHasKey = m.hasCurKey
}

func (m *Manager[InstanceKey]) queueLimit() int {
	if m.maxSteps > 0 {
		return m.maxSteps
	}
	return defaultMaxQueueSteps
}

// Compact 回收没有活跃实例的空闲计划、依赖索引与无人引用的共享状态槽。
// 在 Handler 回调执行期间调用为空操作。
func (m *Manager[InstanceKey]) Compact() {
	if m == nil || m.busy {
		return
	}
	m.sweepDirty()
	var dead map[*plan[InstanceKey]]struct{}
	for sig, p := range m.plans {
		if p.activeCount > 0 {
			continue
		}
		if dead == nil {
			dead = make(map[*plan[InstanceKey]]struct{})
		}
		dead[p] = struct{}{}
		delete(m.plans, sig)
	}
	if len(dead) == 0 {
		return
	}
	for ak, b := range m.deps {
		b.wild = filterDeadRefs(b.wild, dead)
		for guard, list := range b.scopedWild {
			list = filterDeadRefs(list, dead)
			if len(list) == 0 {
				delete(b.scopedWild, guard)
			} else {
				b.scopedWild[guard] = list
			}
		}
		for id, list := range b.exact {
			list = filterDeadRefs(list, dead)
			if len(list) == 0 {
				delete(b.exact, id)
			} else {
				b.exact[id] = list
			}
		}
		if len(b.wild) == 0 && len(b.scopedWild) == 0 && len(b.exact) == 0 {
			delete(m.deps, ak)
		}
	}
	used := make(map[*sourceState[InstanceKey]]struct{}, len(m.sources))
	for _, p := range m.plans {
		for _, slot := range p.slots {
			if slot != nil {
				used[slot] = struct{}{}
			}
		}
		for _, slot := range p.ownSlots {
			if slot != nil {
				used[slot] = struct{}{}
			}
		}
	}
	for fp, slot := range m.sources {
		if _, ok := used[slot]; !ok {
			delete(m.sources, fp)
		}
	}
}

func filterDeadRefs[InstanceKey comparable](list []depRef[InstanceKey], dead map[*plan[InstanceKey]]struct{}) []depRef[InstanceKey] {
	if len(list) == 0 {
		return list
	}
	out := list[:0]
	for _, ref := range list {
		if _, gone := dead[ref.plan]; gone {
			continue
		}
		out = append(out, ref)
	}
	clear(list[len(out):])
	return out
}

// ---- 运行期绑定 ----

// bindPlan 取得计划的运行期绑定，首次使用时把状态叶挂到共享的 sourceState，
// 并把每个叶的依赖 Key 写入索引。
func (m *Manager[InstanceKey]) bindPlan(sig string, prog *program) *plan[InstanceKey] {
	if p, ok := m.plans[sig]; ok {
		return p
	}
	p := &plan[InstanceKey]{
		prog:     prog,
		slots:    make([]*sourceState[InstanceKey], prog.stateCount),
		hasEvent: prog.hasEvent(),
		active:   make([]*registration[InstanceKey], 0, 4),
	}
	m.plans[sig] = p
	for i := range p.prog.leaves {
		lp := &p.prog.leaves[i]
		var slot *sourceState[InstanceKey]
		guard, hasGuard := Attr(0), false
		if lp.kind == readerState {
			slot = m.bindSource(lp.src)
			p.slots[lp.slot] = slot
			guard, hasGuard = firstIndexAttr(lp.src.q.index)
		}
		for _, k := range lp.keys {
			m.addDepMode(p, k, slot, false, guard, hasGuard)
		}
		if lp.kind == readerEvent {
			m.bindOwn(p, lp.src.own)
		}
	}
	return p
}

// firstIndexAttr 返回精确索引中编号最小的属性作为守卫属性（index 已按 attr 升序排列）。
func firstIndexAttr(idx []indexEntry) (Attr, bool) {
	if len(idx) == 0 {
		return 0, false
	}
	return idx[0].attr, true
}

func (m *Manager[InstanceKey]) bindSource(r dataReader) *sourceState[InstanceKey] {
	slot := m.sources[r.fp]
	if slot == nil {
		slot = &sourceState[InstanceKey]{fp: r.fp, q: r.q, dirty: true}
		m.sources[slot.fp] = slot
	}
	return slot
}

func (m *Manager[InstanceKey]) bindOwn(p *plan[InstanceKey], e exprNode) {
	switch n := e.(type) {
	case *leafExpr:
		if n.src.kind != readerState {
			return
		}
		slot := m.bindSource(n.src)
		if p.ownSlots == nil {
			p.ownSlots = make(map[*leafExpr]*sourceState[InstanceKey])
		}
		p.ownSlots[n] = slot
		guard, hasGuard := firstIndexAttr(n.src.q.index)
		for _, k := range n.src.keys() {
			m.addDepMode(p, k, slot, true, guard, hasGuard)
		}
	case *logicExpr:
		for _, kid := range n.children {
			m.bindOwn(p, kid)
		}
	}
}

func (m *Manager[InstanceKey]) addDepMode(p *plan[InstanceKey], k ChangeKey, slot *sourceState[InstanceKey], dirtyOnly bool, guard Attr, hasGuard bool) {
	ak := attrKey{src: k.src, attr: k.attr}
	b := m.deps[ak]
	if b == nil {
		b = &depBucket[InstanceKey]{exact: make(map[int64][]depRef[InstanceKey], 2)}
		m.deps[ak] = b
	}
	ref := depRef[InstanceKey]{plan: p, slot: slot, dirtyOnly: dirtyOnly}
	if k.wildcard {
		if hasGuard {
			if b.scopedWild == nil {
				b.scopedWild = make(map[Attr][]depRef[InstanceKey], 2)
			}
			b.scopedWild[guard] = appendUniqueRef(b.scopedWild[guard], ref)
			return
		}
		b.wild = appendUniqueRef(b.wild, ref)
		return
	}
	b.exact[k.id] = appendUniqueRef(b.exact[k.id], ref)
}

func appendUniqueRef[InstanceKey comparable](list []depRef[InstanceKey], ref depRef[InstanceKey]) []depRef[InstanceKey] {
	for _, x := range list {
		if x == ref {
			return list
		}
	}
	return append(list, ref)
}

// ---- 触发调度 ----

// collect 把变更 Key 反查成候选计划，并给命中的状态查询标脏。
func (m *Manager[InstanceKey]) collect(cs *ChangeSet) {
	for _, k := range cs.keys {
		b := m.deps[attrKey{src: k.src, attr: k.attr}]
		if b == nil {
			continue
		}
		if k.wildcard {
			for _, ref := range b.wild {
				m.touch(ref)
			}
			for _, list := range b.scopedWild {
				for _, ref := range list {
					m.touch(ref)
				}
			}
			for _, list := range b.exact {
				for _, ref := range list {
					m.touch(ref)
				}
			}
			continue
		}
		for _, ref := range b.wild {
			m.touch(ref)
		}
		for _, list := range b.scopedWild {
			for _, ref := range list {
				m.touch(ref)
			}
		}
		for _, ref := range b.exact[k.id] {
			m.touch(ref)
		}
	}
	for i := range cs.stateRecords {
		m.collectStateRecord(&cs.stateRecords[i])
	}
}

func (m *Manager[InstanceKey]) collectStateRecord(rec *stateRecord) {
	for _, f := range rec.values {
		b := m.deps[attrKey{src: rec.src, attr: f.Attr}]
		if b == nil {
			continue
		}
		for _, ref := range b.wild {
			m.touch(ref)
		}
		// 仅当记录未提供守卫精确属性时回退扫描对应分桶，并用剩余已提供属性二次过滤，
		// 既避免击穿精确索引又绝对防止漏触发。
		for guard, list := range b.scopedWild {
			if rec.hasAttr(guard) {
				continue
			}
			for _, ref := range list {
				if ref.slot == nil || rec.mayMatchIndex(ref.slot.q.index) {
					m.touch(ref)
				}
			}
		}
		for _, ref := range b.exact[f.Value] {
			if ref.slot == nil || rec.mayMatchIndex(ref.slot.q.index) {
				m.touch(ref)
			}
		}
	}
}

func (m *Manager[InstanceKey]) touch(ref depRef[InstanceKey]) {
	if ref.slot != nil {
		ref.slot.dirty = true
		if !ref.dirtyOnly {
			ref.plan.stateStamp = m.round
		}
	}
	if ref.dirtyOnly {
		return
	}
	if ref.plan.stamp == m.round {
		return
	}
	ref.plan.stamp = m.round
	m.affected = append(m.affected, ref.plan)
}

func (m *Manager[InstanceKey]) doTrigger(cs *ChangeSet) {
	m.round++
	m.collect(cs)
	event := cs.eventID()
	for _, p := range m.affected {
		if p.activeCount == 0 {
			continue
		}
		// hasEvent 是编译期常量，先排除纯状态计划；只有含事件叶、
		// 且本轮没有状态依赖命中的计划才需要事件粗筛。
		if p.hasEvent && event != 0 && p.stateStamp != m.round && !m.eventCandidate(p, event, cs) {
			continue
		}
		m.collectDelta(p, event, cs)
		// 仅由事件依赖唤醒、但本轮未产生任何事件增量且无状态变化时跳过，
		// 避免是否回调受内部粗筛精度影响。
		if len(m.pending) == 0 && p.stateStamp != m.round {
			continue
		}
		// 直接按注册顺序遍历：回调内注销只改 state，不会移动元素。
		for _, reg := range p.active {
			if reg.state != regActive {
				continue
			}
			m.applyCount(reg)
			m.fire(reg, m.round)
		}
	}
	clear(m.affected)
	m.affected = m.affected[:0]
}

// eventCandidate 报告计划里是否至少一个事件叶可能被本次事件命中。
func (m *Manager[InstanceKey]) eventCandidate(p *plan[InstanceKey], event int64, cs *ChangeSet) bool {
	for i := range p.prog.leaves {
		if p.prog.leaves[i].src.mayMatch(event, cs) {
			return true
		}
	}
	return false
}

// collectDelta 预算本轮事件增量：过滤与聚合只依赖计划与事件，
// 与实例无关，因此每个计划每轮只算一次。
func (m *Manager[InstanceKey]) collectDelta(p *plan[InstanceKey], event int64, cs *ChangeSet) {
	m.pending = m.pending[:0]
	if event == 0 {
		return
	}
	for i := range p.prog.leaves {
		lp := &p.prog.leaves[i]
		if !lp.src.mayMatch(event, cs) {
			continue
		}
		delta, has := lp.src.delta(lp.acc, cs.records)
		if !has {
			continue
		}
		m.pending = append(m.pending, pendingDelta{lp: lp, delta: delta})
	}
}

// applyCount 把预算好的增量记到该实例上；own 按实例检查，状态查询使用轮内共享缓存。
func (m *Manager[InstanceKey]) applyCount(reg *registration[InstanceKey]) {
	m.ctx.key = reg.key
	m.ctx.plan = reg.plan
	for i := range m.pending {
		pd := &m.pending[i]
		if !allow(pd.lp.src, &m.ctx) {
			continue
		}
		m.counter.Update(reg.key, pd.lp.node, pd.lp.acc, pd.delta)
	}
}

// fire 求值一个实例并回调；有回调时每次求值使用独立进度切片。
// round 是本次求值归属的轮次，注册时的初始求值固定为 0。
func (m *Manager[InstanceKey]) fire(reg *registration[InstanceKey], round uint64) {
	p := reg.plan
	m.ctx.key = reg.key
	m.ctx.plan = p
	h := reg.h
	if h == nil {
		// 没有回调时进度不会被外界看到，复用缓冲避免每次求值分配。
		n := len(p.prog.leaves)
		if cap(m.scratch) < n {
			m.scratch = make([]LeafState, n)
		}
		m.scratch = m.scratch[:n]
		evalNode(p, p.prog.root, &m.ctx, m.scratch)
		return
	}
	match, progress := evalPlan(p, &m.ctx)
	res := Result{Round: round, Progress: progress, Match: match}
	prevKey, prevHas := m.curKey, m.hasCurKey
	m.curKey, m.hasCurKey = reg.key, true
	done := h(res)
	m.curKey, m.hasCurKey = prevKey, prevHas
	if done {
		m.cancel(reg)
	}
}

// ---- 注册生命周期 ----

func (m *Manager[InstanceKey]) submit(c command[InstanceKey]) {
	m.queue = append(m.queue, c)
	if m.busy {
		return
	}
	m.run()
}

func (m *Manager[InstanceKey]) run() {
	m.busy = true
	m.runLimit = m.queueLimit()
	m.resetOverflowState()
	completed := false
	defer func() {
		if !completed {
			m.cleanupAborted()
		}
		m.busy = false
	}()
	steps := 0
	for i := 0; i < len(m.queue); i++ {
		c := m.queue[i]
		m.queue[i] = command[InstanceKey]{}
		steps++
		switch c.kind {
		case cmdRegister:
			m.doRegister(c.reg)
		case cmdTrigger:
			m.doTrigger(c.cs)
		}
		if m.overflowCause != 0 || len(m.queue) > m.runLimit {
			if m.overflowCause == 0 {
				m.overflowCause = OverflowExecSteps
				if m.queue[m.runLimit].kind == cmdTrigger && m.queue[m.runLimit].cs != nil {
					m.overflowEvent = m.queue[m.runLimit].cs.eventID()
				}
			}
			completed = true
			m.finishOverflow(steps, len(m.queue)-steps)
			return
		}
	}
	m.queue = m.queue[:0]
	completed = true
	// 本轮遍历全部结束，统一回收墓碑。
	m.sweepDirty()
}

func (m *Manager[InstanceKey]) finishOverflow(steps, queued int) {
	info := QueueOverflow[InstanceKey]{
		Cause:   m.overflowCause,
		Limit:   m.runLimit,
		Steps:   steps,
		Queued:  queued,
		Dropped: m.overflowDropped,
		Round:   m.round,
		EventID: m.overflowEvent,
		LastKey: m.overflowKey,
		HasKey:  m.overflowHasKey,
	}
	m.cleanupAborted()
	m.busy = false
	if m.onOverflow != nil {
		m.onOverflow(info)
	}
}

func (m *Manager[InstanceKey]) resetOverflowState() {
	var zero InstanceKey
	m.curKey = zero
	m.hasCurKey = false
	m.overflowCause = 0
	m.overflowEvent = 0
	m.overflowDropped = 0
	m.overflowKey = zero
	m.overflowHasKey = false
}

// cleanupAborted 在 Handler panic 或队列超限熔断时清理残留队列、未激活注册与临时缓冲。
func (m *Manager[InstanceKey]) cleanupAborted() {
	for _, c := range m.queue {
		if c.kind == cmdRegister && c.reg != nil && c.reg.state == regPending {
			c.reg.state = regCanceled
			if m.regs[c.reg.key] == c.reg {
				delete(m.regs, c.reg.key)
			}
		}
	}
	clear(m.queue)
	m.queue = m.queue[:0]
	clear(m.affected)
	m.affected = m.affected[:0]
	clear(m.pending)
	m.pending = m.pending[:0]
	m.resetOverflowState()
	m.sweepDirty()
}

func (m *Manager[InstanceKey]) doRegister(reg *registration[InstanceKey]) {
	if reg.state != regPending {
		return
	}
	p := reg.plan
	reg.state = regActive
	p.active = append(p.active, reg)
	p.activeCount++
	m.fire(reg, 0)
}

// cancel 只把实例标记为墓碑并摘掉外部索引，物理回收交给 sweep：
// 这样回调内注销任意实例都不会打断本轮遍历，也不需要 nil 空洞。
func (m *Manager[InstanceKey]) cancel(reg *registration[InstanceKey]) {
	if reg.state == regCanceled {
		return
	}
	if reg.state == regActive {
		p := reg.plan
		p.activeCount--
		if !p.dirty {
			p.dirty = true
			m.dirtyPlans = append(m.dirtyPlans, p)
		}
	}
	reg.state = regCanceled
	if m.regs[reg.key] == reg {
		delete(m.regs, reg.key)
	}
	m.counter.Del(reg.key)
	// 不在触发过程中时立即回收，避免墓碑跨轮残留。
	if !m.busy {
		m.sweepDirty()
	}
}

// sweepDirty 清理所有被标记的计划。只能在触发遍历之外调用：
// run 的结尾，或非 busy 的注销路径。
func (m *Manager[InstanceKey]) sweepDirty() {
	if len(m.dirtyPlans) == 0 {
		return
	}
	for _, p := range m.dirtyPlans {
		p.sweep()
	}
	clear(m.dirtyPlans)
	m.dirtyPlans = m.dirtyPlans[:0]
}

// sweep 移除墓碑并保持原有注册顺序；数组长度即活跃实例数。
func (p *plan[InstanceKey]) sweep() {
	if !p.dirty {
		return
	}
	out := p.active[:0]
	for _, reg := range p.active {
		if reg.state == regCanceled {
			continue
		}
		out = append(out, reg)
	}
	clear(p.active[len(out):])
	p.active = out
	p.activeCount = len(out)
	p.dirty = false
}
