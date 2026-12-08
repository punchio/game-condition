package condition

import (
	"strconv"
	"strings"
)

// logicOp 是表达式与状态前置条件的逻辑算子。
type logicOp uint8

const (
	logicAnd logicOp = iota
	logicOr
	logicNot
)

// exprNode 是表达式语法树节点，只能由 Parse 组装。
type exprNode interface{ exprNode() }

// leafExpr 是单个依赖叶：状态叶实时取数，事件叶累计事件增量。
type leafExpr struct {
	src    dataReader
	acc    Acc
	cmp    cmpOp
	values []int64
}

func (*leafExpr) exprNode() {}

type logicExpr struct {
	op       logicOp
	children []exprNode
}

func (*logicExpr) exprNode() {}

type constExpr struct{ val bool }

func (*constExpr) exprNode() {}

var (
	exprTrue  exprNode = &constExpr{val: true}
	exprFalse exprNode = &constExpr{val: false}
)

func newLeaf(src dataReader, acc Acc, cmp cmpOp, values ...int64) exprNode {
	return &leafExpr{src: src, acc: acc, cmp: cmp, values: values}
}

func newAnd(children ...exprNode) exprNode {
	return &logicExpr{op: logicAnd, children: children}
}

func newOr(children ...exprNode) exprNode {
	return &logicExpr{op: logicOr, children: children}
}

func newNot(child exprNode) exprNode {
	return &logicExpr{op: logicNot, children: []exprNode{child}}
}

// cond 是 Parse 的产物：语法树 + 编译好的运行计划。
// 语法树保留下来供 own 求值（own 不占用外部叶编号与计数槽位）。
type cond struct {
	root   exprNode
	prog   *program
	raw    string
	sig    string
	cfg    *ParseConfig
	frozen bool
}

func (*cond) cond() {}

func (c *cond) String() string { return c.raw }

func (c *cond) plan() *program { return c.prog }

func (c *cond) signature() string { return c.sig }

func (c *cond) config() *ParseConfig { return c.cfg }

func (c *cond) frozenConfig() bool { return c.frozen }

// newExpr 把语法树编译成运行计划。
func newExpr(root exprNode, text string, cfg *ParseConfig, frozen bool) (Expr, error) {
	prog, err := compile(root)
	if err != nil {
		return nil, err
	}
	return &cond{root: root, prog: prog, raw: text, sig: exprSignature(root), cfg: cfg, frozen: frozen}, nil
}

// exprSignature 从语法树生成规范化签名，避免去空白文本拼接带来的歧义碰撞，
// 同时让等价写法（如 Event(1001) 与 Event(event_id=1001, count()) >= 1）共享同一计划。
// 子节点保持原有书写顺序，不重排叶节点索引。
func exprSignature(root exprNode) string {
	var b strings.Builder
	writeExprSig(&b, root)
	return b.String()
}

func writeExprSig(b *strings.Builder, e exprNode) {
	switch n := e.(type) {
	case *constExpr:
		if n.val {
			b.WriteByte('T')
		} else {
			b.WriteByte('F')
		}
	case *logicExpr:
		switch n.op {
		case logicAnd:
			b.WriteString("(A")
			writeLogicSigKids(b, n.children, logicAnd, '&')
			b.WriteByte(')')
		case logicOr:
			b.WriteString("(O")
			writeLogicSigKids(b, n.children, logicOr, '|')
			b.WriteByte(')')
		case logicNot:
			b.WriteString("(N")
			if len(n.children) == 1 {
				writeExprSig(b, n.children[0])
			}
			b.WriteByte(')')
		}
	case *leafExpr:
		var numBuf [24]byte
		switch n.src.kind {
		case readerState:
			b.WriteByte('S')
			b.Write(strconv.AppendUint(numBuf[:0], uint64(n.src.q.Source), 10))
			b.WriteByte('(')
			if n.src.flt.root != nil {
				writeFilterText(b, n.src.flt.root)
			}
			b.WriteByte(',')
			b.Write(strconv.AppendUint(numBuf[:0], uint64(n.acc), 10))
			b.WriteByte(',')
			b.Write(strconv.AppendUint(numBuf[:0], uint64(n.src.attr), 10))
			b.WriteByte(')')
		case readerEvent:
			b.WriteByte('E')
			b.Write(strconv.AppendInt(numBuf[:0], n.src.id, 10))
			b.WriteByte('(')
			if n.src.flt.root != nil {
				writeFilterText(b, n.src.flt.root)
			}
			b.WriteByte(',')
			b.Write(strconv.AppendUint(numBuf[:0], uint64(n.acc), 10))
			b.WriteByte(',')
			b.Write(strconv.AppendUint(numBuf[:0], uint64(n.src.attr), 10))
			b.WriteByte(',')
			if n.src.own != nil {
				writeExprSig(b, n.src.own)
			}
			b.WriteByte(')')
		}
		b.WriteString(cmpText(n.cmp, n.values))
	}
}

// writeLogicSigKids 展平同算子的嵌套层并保持原有书写顺序。
func writeLogicSigKids(b *strings.Builder, kids []exprNode, op logicOp, sep byte) {
	for _, kid := range kids {
		if nested, ok := kid.(*logicExpr); ok && nested.op == op {
			writeLogicSigKids(b, nested.children, op, sep)
			continue
		}
		writeExprSig(b, kid)
		b.WriteByte(sep)
	}
}

// hasEventLeaf 报告表达式里是否含事件叶（own 内不允许）。
func hasEventLeaf(e exprNode) bool {
	switch n := e.(type) {
	case *leafExpr:
		return n.src.kind == readerEvent
	case *logicExpr:
		for _, kid := range n.children {
			if hasEventLeaf(kid) {
				return true
			}
		}
	}
	return false
}
