package condition

import "testing"

// FuzzParse 对词法分析、语法解析、编译及基础运行链路执行模糊测试，
// 确保任意异常输入（非法 UTF-8、深度嵌套、极端整数、随机符号等）都不会导致 panic。
func FuzzParse(f *testing.F) {
	seeds := []string{
		"",
		"true",
		"false",
		"!true & (false | true)",
		"Item(item_class=2, sum(item_count)) >= 10",
		"Item(item_class=1,2 & !(item_quality<3), avg(item_count)) 1-10",
		"Item(item_class -3--1) -10--1",
		"Item(item_class) >= 1",
		"Event(1001) >= 2",
		"Event(-1001) >= 1",
		"Event(event_id=1001 & item_class=10, sum(item_count), own(Item(item_class=2001 & item_quality>3))) >= 3",
		"Event(event_id=1001, value(item_count)) != 0,1,2",
		"Event(event_id=1001, first(item_count)) <= 9223372036854775806",
		"Event(event_id=1001, max(item_count)) > -9223372036854775807",
		"Item()",
		"Event(0)",
		"Item(item_class=9223372036854775808)",
		"Item(item_class=-9223372036854775808)",
		"((((((((true))))))))",
		"!!!!!!!!Item(item_class=1)",
		"Item（item_class=1）",
		"\xff\xfe\xfd",
	}
	for _, s := range seeds {
		f.Add(s)
	}

	schema, err := NewSchema(testCfg)
	if err != nil {
		f.Fatal(err)
	}

	f.Fuzz(func(t *testing.T, input string) {
		e1, err1 := Parse(input, testCfg)
		e2, err2 := schema.Parse(input)
		if (err1 == nil) != (err2 == nil) {
			t.Fatalf("Parse 与 Schema.Parse 结果不一致: input=%q err1=%v err2=%v", input, err1, err2)
		}
		if err1 != nil {
			return
		}
		if e1.String() != input || e2.String() != input {
			t.Fatalf("String() 未保留原始输入: got=%q want=%q", e1.String(), input)
		}
		if e1.signature() != e2.signature() {
			t.Fatalf("签名不一致: %q vs %q", e1.signature(), e2.signature())
		}

		// 对任意合法表达式执行完整注册、求值与触发链路，确保无 panic。
		plans := NewPlans()
		if err := plans.Add(e2); err != nil {
			t.Fatalf("Plans.Add(%q): %v", input, err)
		}
		state := &bag{items: []rec{item(1, 3, 2, 7), item(2, 5, 10, 8)}}
		m, err := NewManager(NewMemoryCounter[uint64](), state, plans)
		if err != nil {
			t.Fatalf("NewManager: %v", err)
		}
		if err := m.Register(1, e2, func(Result) bool { return false }); err != nil {
			t.Fatalf("Register(%q): %v", input, err)
		}
		if _, ok := m.Eval(1); !ok {
			t.Fatalf("Eval(%q) 返回 false", input)
		}

		cs := NewChangeSet()
		cs.StateRecord(domainItem,
			AttrValue{Attr: attrClass, Value: 2},
			AttrValue{Attr: attrQuality, Value: 5},
			AttrValue{Attr: attrCount, Value: 10},
			AttrValue{Attr: attrTid, Value: 8},
		)
		_ = cs.Event(1001)
		_ = cs.EventFields(
			AttrValue{Attr: attrClass, Value: 10},
			AttrValue{Attr: attrQuality, Value: 5},
			AttrValue{Attr: attrCount, Value: 3},
		)
		m.Trigger(cs)
	})
}
