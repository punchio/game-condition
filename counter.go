package condition

import (
	"math"
	"math/bits"
	"sync"
)

// AccState 保存单个事件叶的累计状态，字段均为基础整型/布尔类型，可直接用于序列化存储（如 Redis / DB）。
// 业务自定义 Counter 时可直接复用 Fold 与 Read，统一 7 种聚合及溢出保护语义。
// AccAvg 使用 (SumHi, SumLo) 组成 128 位有符号整数精确累计观测和，在 int64 样本数范围内永不溢出且零精度漂移。
type AccState struct {
	Acc   Acc
	Val   int64
	SumHi int64  // AccAvg 128 位有符号累计和的高 64 位（二进制补码）
	SumLo uint64 // AccAvg 128 位有符号累计和的低 64 位
	N     int64
	Has   bool
}

// Fold 将一次事件的聚合观测值折叠进累计状态。
//
//   - AccCount / AccSum 在 int64 溢出时饱和到端点，不静默回绕；
//   - AccAvg 使用 128 位精确整数累计观测和并向零取整，全程零分配且无精度漂移；
//   - 若此前已记录过不同的聚合方式，将重置状态并按新的 acc 重新累计。
func (s *AccState) Fold(acc Acc, val int64) {
	if s == nil || !acc.Valid() {
		return
	}
	if !s.Has || s.Acc != acc {
		*s = AccState{Acc: acc}
	}
	switch acc {
	case AccCount, AccSum:
		s.Val = satAddInt64(s.Val, val)
	case AccAvg:
		if s.Has && s.N <= 0 {
			// 防御外部反序列化传入损坏状态（如 N == -1 导致 N++ 后除零）。
			*s = AccState{Acc: AccAvg}
		}
		if s.N < math.MaxInt64 {
			s.SumHi, s.SumLo = add128(s.SumHi, s.SumLo, val)
			s.N++
			s.Val = div128ByPos(s.SumHi, s.SumLo, s.N)
		}
	case AccMax:
		if !s.Has || val > s.Val {
			s.Val = val
		}
	case AccMin:
		if !s.Has || val < s.Val {
			s.Val = val
		}
	case AccFirst:
		if !s.Has {
			s.Val = val
		}
	case AccValue:
		s.Val = val
	}
	s.Has = true
}

// Read 按指定聚合方式读取累计值；未观测或聚合方式不匹配时返回 (0, false)。
func (s AccState) Read(acc Acc) (int64, bool) {
	if !s.Has || s.Acc != acc {
		return 0, false
	}
	return s.Val, true
}

func satAddInt64(a, b int64) int64 {
	if b > 0 && a > math.MaxInt64-b {
		return math.MaxInt64
	}
	if b < 0 && a < math.MinInt64-b {
		return math.MinInt64
	}
	return a + b
}

// add128 将有符号 64 位整数 v 累加到 128 位二进制补码整数 (hi, lo)；
// 若外部损坏状态导致 128 位越界，则饱和到 128 位有符号端点，不静默回绕。
func add128(hi int64, lo uint64, v int64) (int64, uint64) {
	vLo := uint64(v)
	vHi := v >> 63
	newLo, carry := bits.Add64(lo, vLo, 0)
	dHi := vHi + int64(carry)
	if dHi > 0 && hi == math.MaxInt64 {
		return math.MaxInt64, math.MaxUint64
	}
	if dHi < 0 && hi == math.MinInt64 {
		return math.MinInt64, 0
	}
	return hi + dHi, newLo
}

// div128ByPos 计算 128 位有符号整数 (hi, lo) 除以正整数 n 的商（向零取整）。
// 调用前提：|sum| <= n * 2^63，商保证落在 int64 范围内。
func div128ByPos(hi int64, lo uint64, n int64) int64 {
	// 快速路径：累计和仍在 int64 范围内。
	if hi == int64(lo)>>63 {
		return int64(lo) / n
	}
	neg := hi < 0
	uHi := uint64(hi)
	uLo := lo
	if neg {
		var carry uint64
		uLo, carry = bits.Add64(^uLo, 1, 0)
		uHi = ^uHi + carry
	}
	un := uint64(n)
	qHi, rem := bits.Div64(0, uHi, un)
	qLo, _ := bits.Div64(rem, uLo, un)
	if neg {
		if qHi > 0 || qLo >= uint64(1)<<63 {
			return math.MinInt64
		}
		return -int64(qLo)
	}
	if qHi > 0 || qLo > math.MaxInt64 {
		return math.MaxInt64
	}
	return int64(qLo)
}

// MemoryCounter 是框架提供的并发安全内存 Counter 参考实现，
// 支持全部 7 种聚合语义及溢出保护，可直接跨多个 Manager 共享。
// 零值可直接安全使用，也可用 NewMemoryCounter 创建。
type MemoryCounter[InstanceKey comparable] struct {
	mu   sync.RWMutex
	data map[InstanceKey]map[uint16]*AccState
}

// NewMemoryCounter 创建一个空的并发安全内存计数器。
func NewMemoryCounter[InstanceKey comparable]() *MemoryCounter[InstanceKey] {
	return &MemoryCounter[InstanceKey]{
		data: make(map[InstanceKey]map[uint16]*AccState),
	}
}

// Update 将一次事件聚合值折叠进 (k, index) 对应的累计状态。
func (c *MemoryCounter[InstanceKey]) Update(k InstanceKey, index uint16, acc Acc, val int64) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.data == nil {
		c.data = make(map[InstanceKey]map[uint16]*AccState)
	}
	slots := c.data[k]
	if slots == nil {
		slots = make(map[uint16]*AccState, 2)
		c.data[k] = slots
	}
	st := slots[index]
	if st == nil {
		st = &AccState{}
		slots[index] = st
	}
	st.Fold(acc, val)
}

// Read 读取 (k, index) 对应的累计值。
func (c *MemoryCounter[InstanceKey]) Read(k InstanceKey, index uint16, acc Acc) (int64, bool) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	slots := c.data[k]
	if slots == nil {
		return 0, false
	}
	st := slots[index]
	if st == nil {
		return 0, false
	}
	return st.Read(acc)
}

// Del 删除实例 k 的全部计数。
func (c *MemoryCounter[InstanceKey]) Del(k InstanceKey) {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.data, k)
}
