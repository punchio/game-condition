package condition

import "errors"

// ErrPlansConfig 表示同一个计划表里混入了不同 ParseConfig 解析出的表达式。
var ErrPlansConfig = errors.New("condition: 同一份 Plans 只能对应一份 ParseConfig")

// Plans 是配置加载期构建的计划表：表达式签名 → 编译产物。
// 表建好后只读，可被所有 Manager 共享。零值不可用，请使用 NewPlans 创建。
type Plans struct {
	progs  map[string]*program
	extra  map[*program]struct{} // 非 Schema 路径下已通过 Add 校验的重复签名计划，供 Register O(1) 放行
	cfg    *ParseConfig
	hasCfg bool
}

// NewPlans 创建空计划表。
func NewPlans() *Plans {
	return &Plans{progs: make(map[string]*program)}
}

// Add 登记一份解析结果；签名相同的配置只保留一份编译产物。
func (p *Plans) Add(e Expr) error {
	if p == nil {
		return ErrNilPlans
	}
	if e == nil {
		return ErrNilExpr
	}
	if p.progs == nil {
		p.progs = make(map[string]*program)
	}
	cfg := e.config()
	if !p.hasCfg {
		if cfg != nil && !e.frozenConfig() {
			p.cfg = cloneConfig(cfg)
		} else {
			p.cfg = cfg
		}
		p.hasCfg = true
	} else if !sameConfig(p.cfg, cfg) {
		return ErrPlansConfig
	}
	sig := e.signature()
	if _, ok := p.progs[sig]; ok {
		if !e.frozenConfig() {
			if p.extra == nil {
				p.extra = make(map[*program]struct{})
			}
			p.extra[e.plan()] = struct{}{}
		}
		return nil
	}
	p.progs[sig] = e.plan()
	return nil
}

// Len 返回已登记的计划数量。
func (p *Plans) Len() int {
	if p == nil {
		return 0
	}
	return len(p.progs)
}

func (p *Plans) get(sig string) *program {
	if p == nil {
		return nil
	}
	prog, ok := p.progs[sig]
	if !ok {
		return nil
	}
	return prog
}

func (p *Plans) hasVerified(e Expr, prog *program) bool {
	ep := e.plan()
	if ep == nil {
		return false
	}
	if prog == ep {
		return true
	}
	if p.extra != nil {
		_, ok := p.extra[ep]
		return ok
	}
	return false
}
