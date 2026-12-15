package pine

import (
	"cmp"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"

	"candle/lang"
)

// What a compiled expression gives.
type vkind uint8

const (
	kFloat   vkind = iota // numbers, bools (1, 0), colors (packed RGBA) and ids
	kStr                  // strings
	kTuple                // [a, b, …] of floats
	kVoid                 // what plot's siblings that give nothing give
	kPlot                 // a plot, for fill
	kHline                // a level, for fill
	kMissing              // an argument not given
)

// cx is a compiled expression.
type cx struct {
	histSlot int // local register plus one, for compile-time lookback tracking
	k        vkind
	f        func(m *Machine) float64
	s        func(m *Machine) string
	tu       func(m *Machine) []float64
	n        int   // a tuple's size
	refs     []ref // what a tuple's numbers refer to, by place
	tok      token
	hist     func(m *Machine, k int) float64 // the value k bars back, for x[k], when it has one of its own
	past     bool                            // a fixed positive history offset, independent of the current bar

	konst       bool // known as it compiles: kv or ks
	kv          float64
	ks          string
	lit         string // "bool" or "color": what a constant was written as, for input()
	simple      bool   // the same on every bar: built of constants and inputs
	source      string // which bar value a series is, for input.source
	hasInputSrc bool
	inputSrc    int // input slot of an input.source
	id          int // a plot's or level's index
	ref             // what a kFloat refers to
}

// ref is what a number refers to, as far as the compiler follows it: an
// array, of elements of type elem, or an object of kind obj, a drawing, a
// chart.point or of a type of the script's own (see obj.go and udt.go).
// The zero ref is a plain number.
type ref struct {
	arr  bool
	elem string // as written, as float or line; "" when not followed
	obj  string
}

// or is r, with what it does not know taken from o.
func (r ref) or(o ref) ref {
	return ref{arr: r.arr || o.arr, elem: cmp.Or(r.elem, o.elem), obj: cmp.Or(r.obj, o.obj)}
}

// elemRef is what an element of the array r refers to.
func (r ref) elemRef() ref {
	switch r.elem {
	case "", "int", "float", "bool", "color", "table":
		return ref{}
	}
	return ref{obj: r.elem}
}

func numX(f func(m *Machine) float64) cx { return cx{k: kFloat, f: f} }

func konstX(v float64) cx {
	return cx{k: kFloat, f: func(*Machine) float64 { return v }, konst: true, kv: v, simple: true}
}

func strX(v string) cx {
	return cx{k: kStr, s: func(*Machine) string { return v }, konst: true, ks: v, simple: true}
}

var naX = konstX(math.NaN())

type variable struct {
	k      vkind
	slot   int // a float buffer's, or a string's
	simple bool
	ref    // what the number it holds refers to
	tok    token
	// konst is the constant a global holds that is never assigned again, as
	// GREEN = #089981: where it is used it is that constant, so that it can
	// be an input's default or one of its options.
	konst       *cx
	hasInputSrc bool
	inputSrc    int
	init        expr // immutable top-level expression, for request.security
}

type scope struct {
	parent *scope
	vars   map[string]*variable
}

func (s *scope) find(name string) *variable {
	for ; s != nil; s = s.parent {
		if v, ok := s.vars[name]; ok {
			return v
		}
	}
	return nil
}

type compiler struct {
	s       *Script
	funcs   map[string]*funcS
	methods map[string][]*funcS // by name, of each type they are of
	types   map[string]*udt
	held    []*variable // the vars of numbers: what they hold lives on to the next bar
	global  *scope
	depth   int  // functions being inlined
	local   int  // blocks of if, for, switch and functions the code is in
	loops   int  // loops the code is in
	lazy    bool // and and or skip their right side when the left decides, as in version 6
	hint    string
	version int
	// assigned are the names the script assigns with := and the like.
	assigned map[string]bool
	// outer is the scope around request.security, for its expression's
	// compiler: see outerName.
	outer   *scope
	preRun  []func(*Machine)
	inOuter map[string]bool
}

var versionRE = regexp.MustCompile(`//\s*@version\s*=\s*(\d+)`)

// CompileLazy validates the source and keeps its public declarations available
// to the indicator picker. The executable is compiled once on first use.
func CompileLazy(src string) (*Script, error) {
	s, err := Compile(src)
	if err != nil {
		return nil, err
	}
	s.run = nil
	s.slots = nil
	s.uniformPlots = nil
	s.plotColors = nil
	s.arrSlots = nil
	s.objSlots = nil
	s.late = sync.OnceValue(func() *Script {
		compiled, err := Compile(src)
		if err != nil {
			panic(err)
		}
		return compiled
	})
	return s, nil
}

// Compile reads a script.
func Compile(src string) (*Script, error) {
	body, err := parse(src)
	if err != nil {
		return nil, err
	}
	s := &Script{Precision: -1, Format: "inherit", MaxLabels: defaultObjects, MaxLines: defaultObjects, MaxBoxes: defaultObjects, MaxPolylines: defaultObjects, src: src}
	if v := versionRE.FindStringSubmatch(src); v != nil {
		s.Version, _ = strconv.Atoi(v[1])
	}
	c := &compiler{s: s, funcs: map[string]*funcS{}, methods: map[string][]*funcS{}, types: map[string]*udt{},
		global: &scope{vars: map[string]*variable{}}, lazy: s.Version >= 6, version: s.Version}
	for name, f := range preludeFuncs() {
		c.funcs[name] = f
	}
	for _, st := range body { // functions and types can be used before they are defined
		switch st := st.(type) {
		case *funcS:
			if st.method {
				c.methods[st.name] = append(c.methods[st.name], st)
			} else {
				c.funcs[st.name] = st
			}
		case *typeS:
			if c.types[st.name] != nil {
				return nil, errAt(st.t, "类型 %s 已经定义过了", st.name)
			}
			c.types[st.name] = &udt{name: st.name}
		}
	}
	for _, st := range body {
		if ts, ok := st.(*typeS); ok {
			if err := c.declareType(ts); err != nil {
				return nil, err
			}
		}
	}
	run, err := c.block(body, c.global)
	if err != nil {
		return nil, err
	}
	if !s.declared {
		return nil, &Error{Start: 0, End: min(len(src), 1), Msg: lang.T("缺少 indicator(\"名字\") 这一行")}
	}
	c.finish()
	s.run = run
	return s, nil
}

// A direct plot statement runs on every bar, even when its value is na.
func (c *compiler) directPlot(x expr, v cx) {
	if call, ok := x.(*callX); ok && call.fn == "plot" && v.k == kPlot && !c.s.Plots[v.id].Dynamic {
		c.s.uniformPlots[v.id] = true
	}
}

// finish notes the var buffers whose arrays and objects live on.
func (c *compiler) finish() {
	for _, v := range c.held {
		switch {
		case v.arr:
			c.s.arrSlots = append(c.s.arrSlots, v.slot)
		case v.obj == objPoint || c.types[v.obj] != nil:
			c.s.objSlots = append(c.s.objSlots, v.slot)
		}
	}
}

func (c *compiler) previousSlot() int { return c.slot(1, false) }

func (c *compiler) newLocal(carry bool) int {
	if carry {
		return c.slot(1, true)
	}
	return c.slot(0, false)
}

func (c *compiler) requireHistory(slot int, off cx) {
	k := -1
	if off.konst && off.kv >= 0 && off.kv < math.MaxInt {
		k = int(off.kv)
	}
	if prev := c.s.slots[slot].lookback; prev >= 0 && (k < 0 || k > prev) {
		c.s.slots[slot].lookback = k
	}
}

func (c *compiler) slot(lookback int, carry bool) int {
	c.s.slots = append(c.s.slots, slotLayout{lookback, carry})
	return len(c.s.slots) - 1
}

func (c *compiler) newStr() int {
	c.s.nstr++
	return c.s.nstr - 1
}

// block compiles statements as statements.
func (c *compiler) block(body []stmt, sc *scope) ([]func(*Machine), error) {
	var out []func(*Machine)
	for _, st := range body {
		f, err := c.stmt(st, sc)
		if err != nil {
			return nil, err
		}
		if f != nil {
			out = append(out, f)
		}
	}
	return out, nil
}

func runBlock(m *Machine, ss []func(*Machine)) {
	for _, s := range ss {
		s(m)
		if m.jump != 0 {
			return
		}
	}
}

// blockValue compiles a block whose last statement, an expression, is its
// value; without one it is na.
func (c *compiler) blockValue(body []stmt, sc *scope) ([]func(*Machine), cx, error) {
	if len(body) == 0 {
		return nil, naX, nil
	}
	last, ok := body[len(body)-1].(*exprS)
	if !ok {
		ss, err := c.block(body, sc)
		return ss, naX, err
	}
	ss, err := c.block(body[:len(body)-1], sc)
	if err != nil {
		return nil, cx{}, err
	}
	v, err := c.value(last.x, sc)
	if err == nil && v.k == kVoid { // a call that gives nothing, as a.push(x): run for what it does
		if v.f != nil {
			ss = append(ss, func(m *Machine) { v.f(m) })
		}
		return ss, naX, nil
	}
	return ss, v, err
}

// value compiles what a block ends with: an expression, or a tuple.
func (c *compiler) value(x expr, sc *scope) (cx, error) {
	if tu, ok := x.(*tupleX); ok {
		parts := make([]cx, len(tu.xs))
		for i, e := range tu.xs {
			v, err := c.expr(e, sc)
			if err != nil {
				return cx{}, err
			}
			if v.k != kFloat {
				return cx{}, errAt(e.at(), "[ ] 里只能放数值")
			}
			parts[i] = v
		}
		refs := make([]ref, len(parts))
		for i, p := range parts {
			refs[i] = p.ref
		}
		return cx{k: kTuple, n: len(parts), refs: refs, tok: tu.t, tu: func(m *Machine) []float64 {
			out := make([]float64, len(parts))
			for i, p := range parts {
				out[i] = p.f(m)
			}
			return out
		}}, nil
	}
	return c.expr(x, sc)
}

func truth(v float64) bool { return v != 0 && !math.IsNaN(v) }

func boolF(b bool) float64 {
	if b {
		return 1
	}
	return 0
}

func (c *compiler) stmt(st stmt, sc *scope) (func(*Machine), error) {
	switch st := st.(type) {
	case *funcS:
		if c.local > 0 || c.depth > 0 {
			return nil, errAt(st.t, "函数只能在最外层定义")
		}
		return nil, nil
	case *typeS:
		if c.local > 0 || c.depth > 0 {
			return nil, errAt(st.t, "type 只能在最外层定义")
		}
		return nil, c.defineType(st, sc)
	case *exprS:
		v, err := c.expr(st.x, sc)
		if err != nil {
			return nil, err
		}
		c.directPlot(st.x, v)
		switch v.k {
		case kFloat, kPlot, kHline, kVoid:
			if v.f == nil {
				return nil, nil
			}
			return func(m *Machine) { v.f(m) }, nil
		case kStr:
			return func(m *Machine) { v.s(m) }, nil
		case kTuple:
			return func(m *Machine) { v.tu(m) }, nil
		}
		return nil, nil
	case *declS:
		return c.decl(st, sc)
	case *tupleDeclS:
		v, err := c.value(st.x, sc)
		if err != nil {
			return nil, err
		}
		if v.k != kTuple {
			return nil, errAt(st.t, "右边不是 [a, b] 这样的多个值")
		}
		if v.n != len(st.names) {
			return nil, errAt(st.t, "右边有 %d 个值，左边是 %d 个变量", v.n, len(st.names))
		}
		slots := make([]int, len(st.names))
		for i, n := range st.names {
			if n.text == "_" {
				slots[i] = -1
				continue
			}
			if _, ok := sc.vars[n.text]; ok {
				return nil, errAt(n, "%s 已经声明过了，要改它的值请用 :=", n.text)
			}
			slots[i] = c.newLocal(false)
			sc.vars[n.text] = &variable{k: kFloat, slot: slots[i], tok: n}
			if i < len(v.refs) {
				sc.vars[n.text].ref = v.refs[i]
			}
		}
		return func(m *Machine) {
			vals := v.tu(m)
			for i, s := range slots {
				if s >= 0 {
					m.regs[s] = vals[i]
				}
			}
		}, nil
	case *assignS:
		return c.assign(st, sc)
	case *forS:
		return c.forStmt(st, sc)
	case *forInS:
		return c.forIn(st, sc)
	case *whileS:
		cond, err := c.expr(st.cond, sc)
		if err != nil {
			return nil, err
		}
		if cond.k != kFloat {
			return nil, errAt(st.t, "while 的条件要是真假值")
		}
		c.local++
		c.loops++
		body, err := c.block(st.body, &scope{parent: sc, vars: map[string]*variable{}})
		c.local--
		c.loops--
		if err != nil {
			return nil, err
		}
		return func(m *Machine) {
			for n := 0; truth(cond.f(m)); n++ {
				m.loop(n)
				runBlock(m, body)
				if m.jump == jumpBreak {
					m.jump = 0
					break
				}
				m.jump = 0
			}
		}, nil
	case *breakS, *continueS:
		var t token
		j := jumpBreak
		if b, ok := st.(*breakS); ok {
			t = b.t
		} else {
			t, j = st.(*continueS).t, jumpContinue
		}
		if c.loops == 0 {
			return nil, errAt(t, "%s 只能用在循环里", t.text)
		}
		return func(m *Machine) { m.jump = j }, nil
	}
	return nil, nil
}

const (
	jumpBreak = 1 + iota
	jumpContinue
)

func (c *compiler) decl(st *declS, sc *scope) (func(*Machine), error) {
	if st.name == "_" { // _ = f(): run for what it does, as often as written
		delete(sc.vars, "_")
	}
	if _, ok := sc.vars[st.name]; ok {
		return nil, errAt(st.t, "%s 已经声明过了，要改它的值请用 :=", st.name)
	}
	c.hint = st.name
	v, err := c.value(st.x, sc)
	c.hint = ""
	if err != nil {
		return nil, err
	}
	if st.typ != "" {
		r, str, err := c.typeRef(st.typ, st.t)
		switch {
		case err != nil:
			return nil, err
		case str && isNaX(v):
			v = strX("")
		case r.arr && !v.arr && !isNaX(v):
			return nil, errAt(st.t, "%s 是数组，右边也要是数组", st.name)
		default:
			v.ref = r.or(v.ref)
		}
	}
	var konst *cx
	var initExpr expr
	if st.mode == "" && sc == c.global && !c.reassigned(st.name) {
		initExpr = st.x
		if v.konst && (v.k == kFloat || v.k == kStr) {
			k := v
			konst = &k
		}
	}
	switch v.k {
	case kTuple:
		return nil, errAt(st.t, "右边有好几个值，要写成 [a, b] = …")
	case kVoid, kMissing:
		return nil, errAt(st.t, "右边没有值")
	case kPlot, kHline: // p = plot(…), for fill: the name stands for the plot
		c.directPlot(st.x, v)
		sc.vars[st.name] = &variable{k: v.k, slot: v.id, tok: st.t}
		return func(m *Machine) { v.f(m) }, nil
	case kStr:
		slot := c.newStr()
		sc.vars[st.name] = &variable{k: kStr, slot: slot, simple: v.simple && st.mode == "", tok: st.t, konst: konst, init: initExpr}
		if st.mode != "" {
			init := c.newLocal(true)
			return func(m *Machine) {
				if m.regs[init] != 1 {
					m.regs[init] = 1
					m.str[slot] = v.s(m)
				}
			}, nil
		}
		return func(m *Machine) { m.str[slot] = v.s(m) }, nil
	}
	slot := c.newLocal(st.mode != "")
	vr := &variable{k: kFloat, slot: slot, simple: v.simple && st.mode == "", ref: v.ref, tok: st.t, konst: konst,
		hasInputSrc: v.hasInputSrc && st.mode == "", inputSrc: v.inputSrc, init: initExpr}
	sc.vars[st.name] = vr
	if st.mode != "" {
		c.held = append(c.held, vr)
		init := c.newLocal(true)
		return func(m *Machine) {
			if m.regs[init] != 1 {
				m.regs[init] = 1
				m.regs[slot] = v.f(m)
			}
		}, nil
	}
	return func(m *Machine) { m.regs[slot] = v.f(m) }, nil
}

func (c *compiler) assign(st *assignS, sc *scope) (func(*Machine), error) {
	vr := sc.find(st.name)
	if head, path, ok := strings.Cut(st.name, "."); ok && vr == nil && sc.find(head) != nil {
		return c.assignField(st, head, path, sc)
	}
	if vr == nil {
		if isBuiltinName(st.name) {
			return nil, errAt(st.t, "%s 是内置的，不能改", st.name)
		}
		return nil, errAt(st.t, "%s 还没声明，第一次给值要用 =", st.name)
	}
	if vr.k == kPlot || vr.k == kHline {
		return nil, errAt(st.t, "%s 是 plot/hline，不能改", st.name)
	}
	v, err := c.value(st.x, sc)
	if err != nil {
		return nil, err
	}
	vr.simple = false
	slot := vr.slot
	if vr.k == kStr {
		if v.k != kStr {
			if v.k == kFloat && v.konst && math.IsNaN(v.kv) {
				v = strX("")
			} else {
				return nil, errAt(st.t, "%s 是文字，不能换成数值", st.name)
			}
		}
		switch st.op {
		case ":=":
			return func(m *Machine) { m.str[slot] = v.s(m) }, nil
		case "+=":
			return func(m *Machine) { m.str[slot] += v.s(m) }, nil
		}
		return nil, errAt(st.t, "文字只能用 := 和 +=")
	}
	if v.k != kFloat {
		return nil, errAt(st.t, "%s 是数值，右边也要是数值", st.name)
	}
	if vr.arr != v.arr && !isNaX(v) || vr.arr && st.op != ":=" {
		if vr.arr {
			return nil, errAt(st.t, "%s 是数组，只能用 := 换成另一个数组", st.name)
		}
		return nil, errAt(st.t, "%s 是数值，不能换成数组", st.name)
	}
	vr.ref = vr.ref.or(v.ref)
	op := arith(st.op[:1])
	if st.op == ":=" {
		return func(m *Machine) { m.regs[slot] = v.f(m) }, nil
	}
	return func(m *Machine) { m.regs[slot] = op(m.regs[slot], v.f(m)) }, nil
}

func arith(op string) func(a, b float64) float64 {
	switch op {
	case "+":
		return func(a, b float64) float64 { return a + b }
	case "-":
		return func(a, b float64) float64 { return a - b }
	case "*":
		return func(a, b float64) float64 { return a * b }
	case "/":
		return func(a, b float64) float64 {
			if b == 0 {
				return math.NaN()
			}
			return a / b
		}
	case "%":
		return func(a, b float64) float64 {
			if b == 0 {
				return math.NaN()
			}
			return math.Mod(a, b)
		}
	}
	return nil
}

func (c *compiler) forStmt(st *forS, sc *scope) (func(*Machine), error) {
	from, err := c.expr(st.from, sc)
	if err != nil {
		return nil, err
	}
	to, err := c.expr(st.to, sc)
	if err != nil {
		return nil, err
	}
	by := cx{}
	if st.by != nil {
		if by, err = c.expr(st.by, sc); err != nil {
			return nil, err
		}
	}
	if from.k != kFloat || to.k != kFloat || st.by != nil && by.k != kFloat {
		return nil, errAt(st.t, "for 的起止要是数")
	}
	inner := &scope{parent: sc, vars: map[string]*variable{}}
	slot := c.newLocal(false)
	inner.vars[st.v] = &variable{k: kFloat, slot: slot, tok: st.t}
	c.local++
	c.loops++
	body, err := c.block(st.body, inner)
	c.local--
	c.loops--
	if err != nil {
		return nil, err
	}
	return func(m *Machine) {
		a, b := from.f(m), to.f(m)
		if math.IsNaN(a) || math.IsNaN(b) {
			return
		}
		step := 1.0
		if by.f != nil {
			step = math.Abs(by.f(m))
		}
		if step == 0 || math.IsNaN(step) {
			return
		}
		if b < a {
			step = -step
		}
		n := 0
		for v := a; step > 0 && v <= b || step < 0 && v >= b; v += step {
			m.loop(n)
			n++
			m.regs[slot] = v
			runBlock(m, body)
			if m.jump == jumpBreak {
				m.jump = 0
				break
			}
			m.jump = 0
		}
	}, nil
}

// expr compiles an expression that gives one value.
func (c *compiler) expr(x expr, sc *scope) (cx, error) {
	v, err := c.expr1(x, sc)
	if err != nil {
		return v, err
	}
	if v.tok.end == 0 {
		v.tok = x.at()
	}
	return v, nil
}

func (c *compiler) expr1(x expr, sc *scope) (cx, error) {
	switch x := x.(type) {
	case *numLit:
		return konstX(x.t.num), nil
	case *strLit:
		return strX(x.t.text), nil
	case *colorLit:
		v := konstX(parseColor(x.t.text))
		v.lit = "color"
		return v, nil
	case *boolLit:
		v := konstX(boolF(x.v))
		v.lit = "bool"
		return v, nil
	case *naLit:
		return naX, nil
	case *nameRef:
		return c.name(x.t, sc)
	case *callX:
		return c.call(x, sc)
	case *indexX:
		return c.index(x, sc)
	case *unaryX:
		v, err := c.expr(x.x, sc)
		if err != nil {
			return cx{}, err
		}
		if v.k != kFloat {
			return cx{}, errAt(x.t, "%s 只能用在数值上", x.op)
		}
		var out cx
		switch x.op {
		case "-":
			out = numX(func(m *Machine) float64 { return -v.f(m) })
		case "+":
			out = v
		default:
			out = numX(func(m *Machine) float64 {
				a := v.f(m)
				if math.IsNaN(a) {
					return math.NaN()
				}
				return boolF(!truth(a))
			})
		}
		out.simple = v.simple
		if v.konst {
			return konstX(out.f(nil)), nil
		}
		return out, nil
	case *binaryX:
		return c.binary(x, sc)
	case *ternaryX:
		cond, err := c.expr(x.c, sc)
		if err != nil {
			return cx{}, err
		}
		a, err := c.expr(x.a, sc)
		if err != nil {
			return cx{}, err
		}
		b, err := c.expr(x.b, sc)
		if err != nil {
			return cx{}, err
		}
		a, b, err = unify(a, b, x.t)
		if err != nil {
			return cx{}, err
		}
		simple := cond.simple && a.simple && b.simple
		if a.k == kStr {
			return cx{k: kStr, simple: simple, s: func(m *Machine) string {
				if truth(cond.f(m)) {
					return a.s(m)
				}
				return b.s(m)
			}}, nil
		}
		return cx{k: kFloat, simple: simple, ref: a.ref.or(b.ref), f: func(m *Machine) float64 {
			if truth(cond.f(m)) {
				return a.f(m)
			}
			return b.f(m)
		}}, nil
	case *tupleX:
		return cx{}, errAt(x.t, "[a, b] 只能写在函数的最后一行，当返回值")
	case *ifX:
		return c.ifExpr(x, sc)
	case *switchX:
		return c.switchExpr(x, sc)
	case *fieldX:
		recv, err := c.expr(x.x, sc)
		if err != nil {
			return cx{}, err
		}
		return c.fields(recv, x.name, x.t)
	}
	return cx{}, errAt(x.at(), "看不懂这里")
}

func isNaX(v cx) bool { return v.k == kFloat && v.konst && math.IsNaN(v.kv) }

// unify makes a and b the same kind, na taking the other's.
func unify(a, b cx, t token) (cx, cx, error) {
	switch {
	case a.k == b.k:
	case a.k == kStr && isNaX(b):
		b = strX("")
	case b.k == kStr && isNaX(a):
		a = strX("")
	default:
		return a, b, errAt(t, "两边的值不是一类（一边是文字，一边是数值）")
	}
	if a.k != kFloat && a.k != kStr {
		return a, b, errAt(t, "这里只能是数值或文字")
	}
	return a, b, nil
}

func (c *compiler) binary(x *binaryX, sc *scope) (cx, error) {
	l, err := c.expr(x.l, sc)
	if err != nil {
		return cx{}, err
	}
	r, err := c.expr(x.r, sc)
	if err != nil {
		return cx{}, err
	}
	simple := l.simple && r.simple
	if l.k == kStr || r.k == kStr {
		if l.k != r.k {
			return cx{}, errAt(x.t, "文字和数值不能直接 %s，数值请先用 str.tostring() 转成文字", x.op)
		}
		var out cx
		switch x.op {
		case "+":
			out = cx{k: kStr, s: func(m *Machine) string { return l.s(m) + r.s(m) }}
		case "==":
			out = numX(func(m *Machine) float64 { return boolF(l.s(m) == r.s(m)) })
		case "!=":
			out = numX(func(m *Machine) float64 { return boolF(l.s(m) != r.s(m)) })
		default:
			return cx{}, errAt(x.t, "文字不能用 %s", x.op)
		}
		out.simple = simple
		if l.konst && r.konst {
			if out.k == kStr {
				return strX(out.s(nil)), nil
			}
			return konstX(out.f(nil)), nil
		}
		return out, nil
	}
	if l.k != kFloat || r.k != kFloat {
		return cx{}, errAt(x.t, "%s 两边要是数值", x.op)
	}
	var out cx
	switch x.op {
	case "+", "-", "*", "/", "%":
		op := arith(x.op)
		out = numX(func(m *Machine) float64 { return op(l.f(m), r.f(m)) })
	case "==", "!=", "<", ">", "<=", ">=":
		var cmp func(a, b float64) bool
		switch x.op {
		case "==":
			cmp = func(a, b float64) bool { return a == b }
		case "!=":
			cmp = func(a, b float64) bool { return a != b }
		case "<":
			cmp = func(a, b float64) bool { return a < b }
		case ">":
			cmp = func(a, b float64) bool { return a > b }
		case "<=":
			cmp = func(a, b float64) bool { return a <= b }
		default:
			cmp = func(a, b float64) bool { return a >= b }
		}
		out = numX(func(m *Machine) float64 {
			a, b := l.f(m), r.f(m)
			if math.IsNaN(a) || math.IsNaN(b) {
				if x.op == "!=" && math.IsNaN(a) != math.IsNaN(b) {
					return 1
				}
				return boolF(x.op == "==" && math.IsNaN(a) && math.IsNaN(b))
			}
			return boolF(cmp(a, b))
		})
	case "and":
		if c.lazy {
			out = numX(func(m *Machine) float64 { return boolF(truth(l.f(m)) && truth(r.f(m))) })
		} else {
			out = numX(func(m *Machine) float64 { a, b := truth(l.f(m)), truth(r.f(m)); return boolF(a && b) })
		}
	case "or":
		if c.lazy {
			out = numX(func(m *Machine) float64 { return boolF(truth(l.f(m)) || truth(r.f(m))) })
		} else {
			out = numX(func(m *Machine) float64 { a, b := truth(l.f(m)), truth(r.f(m)); return boolF(a || b) })
		}
	default:
		return cx{}, errAt(x.t, "不认识运算符 %s", x.op)
	}
	out.simple = simple
	if l.konst && r.konst {
		return konstX(out.f(nil)), nil
	}
	return out, nil
}

func (c *compiler) ifExpr(x *ifX, sc *scope) (cx, error) {
	conds := make([]cx, len(x.conds))
	blocks := make([][]func(*Machine), len(x.conds))
	vals := make([]cx, len(x.conds))
	c.local++
	defer func() { c.local-- }()
	for i, ce := range x.conds {
		cond, err := c.expr(ce, sc)
		if err != nil {
			return cx{}, err
		}
		if cond.k != kFloat {
			return cx{}, errAt(ce.at(), "if 的条件要是真假值")
		}
		conds[i] = cond
		if blocks[i], vals[i], err = c.blockValue(x.blocks[i], &scope{parent: sc, vars: map[string]*variable{}}); err != nil {
			return cx{}, err
		}
	}
	var els []func(*Machine)
	ev := naX
	if x.els != nil {
		var err error
		if els, ev, err = c.blockValue(x.els, &scope{parent: sc, vars: map[string]*variable{}}); err != nil {
			return cx{}, err
		}
	}
	return branches(x.t, conds, blocks, vals, els, ev, func(m *Machine, i int) bool { return truth(conds[i].f(m)) })
}

// branches is the value of the first block whose test passes, else els's.
func branches(t token, conds []cx, blocks [][]func(*Machine), vals []cx, els []func(*Machine), ev cx, test func(m *Machine, i int) bool) (cx, error) {
	k := ev.k
	for _, v := range vals {
		if v.k == kStr {
			k = kStr
		} else if v.k == kTuple {
			k = kTuple
		}
	}
	all := append(append([]cx(nil), vals...), ev)
	for i, v := range all {
		switch {
		case v.k == k:
		case k == kStr && v.k == kFloat && v.konst && math.IsNaN(v.kv):
			all[i] = strX("")
		case k == kTuple || v.k != kFloat || k != kFloat:
			if k == kTuple && v.k == kFloat && v.konst && math.IsNaN(v.kv) {
				continue
			}
			if !(v.k == kVoid || v.k == kPlot || v.k == kHline) {
				return cx{}, errAt(t, "各个分支的值不是一类")
			}
			all[i] = naX
		}
	}
	vals, ev = all[:len(vals)], all[len(vals)]
	pick := func(m *Machine) int {
		for i := range conds {
			if test(m, i) {
				runBlock(m, blocks[i])
				return i
			}
		}
		runBlock(m, els)
		return -1
	}
	at := func(i int) cx {
		if i < 0 {
			return ev
		}
		return vals[i]
	}
	switch k {
	case kStr:
		return cx{k: kStr, s: func(m *Machine) string { return at(pick(m)).s(m) }}, nil
	case kTuple:
		n := 0
		for _, v := range all {
			if v.k == kTuple {
				n = v.n
			}
		}
		return cx{k: kTuple, n: n, tu: func(m *Machine) []float64 {
			v := at(pick(m))
			if v.k != kTuple {
				out := make([]float64, n)
				for i := range out {
					out[i] = math.NaN()
				}
				return out
			}
			return v.tu(m)
		}}, nil
	}
	out := numX(func(m *Machine) float64 {
		v := at(pick(m))
		if v.f == nil {
			return math.NaN()
		}
		return v.f(m)
	})
	for _, v := range all {
		out.ref = out.ref.or(v.ref)
	}
	return out, nil
}

func (c *compiler) switchExpr(x *switchX, sc *scope) (cx, error) {
	var subject cx
	if x.subject != nil {
		var err error
		if subject, err = c.expr(x.subject, sc); err != nil {
			return cx{}, err
		}
	}
	c.local++
	defer func() { c.local-- }()
	var conds []cx
	var blocks [][]func(*Machine)
	var vals []cx
	var els []func(*Machine)
	ev := naX
	for _, cs := range x.cases {
		ss, v, err := c.blockValue(cs.body, &scope{parent: sc, vars: map[string]*variable{}})
		if err != nil {
			return cx{}, err
		}
		if cs.match == nil {
			els, ev = ss, v
			continue
		}
		mt, err := c.expr(cs.match, sc)
		if err != nil {
			return cx{}, err
		}
		if x.subject != nil && mt.k != subject.k {
			return cx{}, errAt(cs.match.at(), "这个分支和 switch 的值不是一类")
		}
		conds, blocks, vals = append(conds, mt), append(blocks, ss), append(vals, v)
	}
	test := func(m *Machine, i int) bool { return truth(conds[i].f(m)) }
	if x.subject != nil {
		if subject.k == kStr {
			test = func(m *Machine, i int) bool { return subject.s(m) == conds[i].s(m) }
		} else {
			test = func(m *Machine, i int) bool { return subject.f(m) == conds[i].f(m) }
		}
	}
	return branches(x.t, conds, blocks, vals, els, ev, test)
}

// index compiles x[k], x's value k bars back.
func (c *compiler) index(x *indexX, sc *scope) (cx, error) {
	base, err := c.expr(x.x, sc)
	if err != nil {
		return cx{}, err
	}
	off, err := c.expr(x.off, sc)
	if err != nil {
		return cx{}, err
	}
	if off.k != kFloat {
		return cx{}, errAt(x.t, "[ ] 里要是数字")
	}
	if base.k != kFloat {
		return cx{}, errAt(x.t, "只有数值能取历史值 [ ]")
	}
	if off.konst && off.kv < 0 {
		return cx{}, errAt(x.t, "历史引用不能是负数")
	}
	hist := base.hist
	if base.histSlot > 0 {
		c.requireHistory(base.histSlot-1, off)
	}
	if base.konst { // a constant was the same on every bar before
		kv := base.kv
		hist = func(m *Machine, k int) float64 {
			if k > m.i {
				return math.NaN()
			}
			return kv
		}
	}
	if hist == nil { // kept as it is worked out
		buf := c.newLocal(false)
		c.requireHistory(buf, off)
		eval := base.f
		hist = func(m *Machine, k int) float64 {
			m.regs[buf] = eval(m)
			if k > m.i {
				return math.NaN()
			}
			return m.history(buf, k)
		}
	}
	out := numX(func(m *Machine) float64 {
		k := off.f(m)
		if math.IsNaN(k) || k < 0 {
			return math.NaN()
		}
		return hist(m, int(k))
	})
	out.ref = base.ref
	out.past = off.konst && off.kv >= 1 && !math.IsInf(off.kv, 0)
	return out, nil
}

// bufHist is the history of a buffer.
func bufHist(buf int) func(m *Machine, k int) float64 {
	return func(m *Machine, k int) float64 {
		if k > m.i {
			return math.NaN()
		}
		return m.history(buf, k)
	}
}

func (c *compiler) name(t token, sc *scope) (cx, error) {
	if v := sc.find(t.text); v != nil {
		if v.konst != nil {
			k := *v.konst
			k.tok = t
			return k, nil
		}
		switch v.k {
		case kStr:
			slot := v.slot
			return cx{k: kStr, simple: v.simple, s: func(m *Machine) string { return m.str[slot] }}, nil
		case kPlot, kHline:
			return cx{k: v.k, id: v.slot}, nil
		}
		slot := v.slot
		return cx{k: kFloat, simple: v.simple, ref: v.ref, f: func(m *Machine) float64 { return m.regs[slot] }, histSlot: slot + 1, hist: bufHist(slot)}, nil
	}
	if v, ok, err := c.outerName(t); ok {
		return v, err
	}
	if b, ok := builtinVars[t.text]; ok {
		switch t.text {
		case "last_bar_index", "last_bar_time":
			c.s.globalTail = true
		case "timenow":
			c.s.wallClock = true
		case "barstate.islastconfirmedhistory":
			c.s.lastHistory = true
		}
		return b(c), nil
	}
	if b, ok := builtinVars["ta."+t.text]; ok && c.version < 5 { // version 4's names
		return b(c), nil
	}
	if _, ok := c.funcs[t.text]; ok {
		return cx{}, errAt(t, "%s 是函数，要加括号调用", t.text)
	}
	if head, path, ok := strings.Cut(t.text, "."); ok {
		if sc.find(head) != nil { // p.price
			recv, err := c.name(token{kind: tkIdent, text: head, start: t.start, end: t.start + len(head)}, sc)
			if err != nil {
				return cx{}, err
			}
			return c.fields(recv, path, t)
		}
		if skipped[head] { // a constant of what OpenBar skips
			return naX, nil
		}
	}
	return cx{}, errAt(t, "不认识 %s", t.text)
}

// reassigned is whether the script assigns name again anywhere, with :=
// or += and the like: read off its text, a match in a comment or of a
// field of the same name only keeping a global from being a constant.
func (c *compiler) reassigned(name string) bool {
	if c.assigned == nil {
		c.assigned = map[string]bool{}
		for _, m := range assignRE.FindAllStringSubmatch(c.s.src, -1) {
			c.assigned[m[1]] = true
		}
	}
	return c.assigned[name]
}

var assignRE = regexp.MustCompile(`([A-Za-z_][A-Za-z_0-9]*)\s*(?::=|\+=|-=|\*=|/=|%=)`)

// shadowedCall is whether ns.name(…), ns a variable of the script's named as
// a kind of drawing (for line in line.all), is that kind's function: one
// that is no method, as line.new, or given more arguments than its method
// takes, as line.delete(line).
func shadowedCall(ns, name string, x *callX) bool {
	meth, ok := objMethods[ns][name]
	return ok && (meth.params[0] != "id" || len(x.args) > len(meth.params)-1)
}

func isBuiltinName(n string) bool {
	_, ok := builtinVars[n]
	return ok
}

// method compiles the method name of recv: a.push(x) is array.push(a, x),
// l.delete() is line.delete(l), p.update() one of the script's own, and
// p.ln.delete() line.delete(p.ln).
func (c *compiler) method(recv cx, name string, x *callX, sc *scope) (cx, error) {
	if i := strings.LastIndexByte(name, '.'); i >= 0 {
		var err error
		if recv, err = c.fields(recv, name[:i], x.t); err != nil {
			return cx{}, err
		}
		name = name[i+1:]
	}
	if f := c.userMethod(name, recv, x); f != nil {
		return c.inline(f, x, sc, &recv)
	}
	if _, builtin := objMethods[recv.obj][name]; objMethods[recv.obj] != nil && !recv.arr && !builtin && len(c.methods[name]) > 0 {
		return cx{}, errAt(x.t, "方法 %s 的参数和它的定义对不上", name)
	}
	if recv.k != kFloat {
		return naX, nil
	}
	if u := c.types[recv.obj]; u != nil {
		return c.udtCall(u, name, &recv, x, sc)
	}
	if recv.arr {
		return c.arrayCall(name, &recv, x, sc)
	}
	raw, err := c.rawArgs(x, sc)
	if err != nil {
		return cx{}, err
	}
	// recv is worked out once, before the method: it is read twice when
	// its kind shows only as it runs, and keep.shift() must shift once.
	slot, eval := c.newLocal(false), recv.f
	once := recv
	once.f, once.hist, once.konst = func(m *Machine) float64 { return m.regs[slot] }, nil, false
	var out cx
	if recv.obj == objPoint {
		out, err = c.pointCall(name, append([]argv{{v: once}}, raw...), x.t)
	} else {
		out, err = c.objCall(recv.obj, name, &once, raw, x.t)
	}
	if err != nil || out.konst {
		return out, err
	}
	if s := out.s; s != nil {
		out.s = func(m *Machine) string { m.regs[slot] = eval(m); return s(m) }
	}
	if f := out.f; f != nil {
		out.f = func(m *Machine) float64 { m.regs[slot] = eval(m); return f(m) }
	}
	return out, nil
}

// call compiles a call of one of the script's functions, or a built-in one.
func (c *compiler) call(x *callX, sc *scope) (cx, error) {
	if x.recv != nil { // lines.shift().delete()
		recv, err := c.expr(x.recv, sc)
		if err != nil {
			return cx{}, err
		}
		return c.method(recv, x.fn, x, sc)
	}
	if f, ok := c.funcs[x.fn]; ok {
		return c.inline(f, x, sc, nil)
	}
	if x.fn == "request.security" || x.fn == "security" && c.version < 5 {
		return c.security(x, sc)
	}
	ns, name, dotted := strings.Cut(x.fn, ".")
	if dotted && (sc.find(ns) != nil || c.outer != nil && c.outer.find(ns) != nil) && !shadowedCall(ns, name, x) { // a.push(x), l.delete()
		recv, err := c.name(token{kind: tkIdent, text: ns, start: x.t.start, end: x.t.start + len(ns)}, sc)
		if err != nil {
			return cx{}, err
		}
		return c.method(recv, name, x, sc)
	}
	if dotted {
		for i := strings.LastIndexByte(x.fn, '.'); i > len(ns); i = strings.LastIndexByte(x.fn[:i], '.') {
			if b := builtinVars[x.fn[:i]]; b != nil {
				return c.method(b(c), x.fn[i+1:], x, sc)
			}
		}
	}
	if u := c.types[ns]; u != nil && dotted { // pivot.new(…)
		return c.udtCall(u, name, nil, x, sc)
	}
	if slices.Contains(drawingKinds, x.fn) || x.fn == objPoint { // line(na), chart.point(na): a cast
		raw, err := c.rawArgs(x, sc)
		if err != nil {
			return cx{}, err
		}
		if len(raw) != 1 || raw[0].v.k != kFloat {
			return cx{}, errAt(x.t, "%s(…) 要一个参数，如 %s(na)", x.fn, x.fn)
		}
		v := raw[0].v
		v.obj = x.fn
		return v, nil
	}
	switch ns {
	case objLabel, objLine, objBox, objLineFill, objPolyline, objTable:
		raw, err := c.rawArgs(x, sc)
		if err != nil {
			return cx{}, err
		}
		return c.objCall(ns, name, nil, raw, x.t)
	case "chart":
		if pn, ok := strings.CutPrefix(name, "point."); ok {
			raw, err := c.rawArgs(x, sc)
			if err != nil {
				return cx{}, err
			}
			return c.pointCall(pn, raw, x.t)
		}
		c.warn(x.t, "OpenBar 还不画 %s，会被跳过", x.fn)
		return naX, nil
	case "fill":
		if !dotted {
			if c.local > 0 || c.depth > 0 {
				return cx{}, errAt(x.t, "%s 只能写在最外层，不能放在 if、for 或函数里", x.fn)
			}
			return c.compileFill(x, sc)
		}
	case "request":
		return cx{}, errAt(x.t, "OpenBar 还不支持 %s", x.fn)
	case "array":
		return c.arrayCall(name, nil, x, sc)
	case "matrix", "map":
		return cx{}, errAt(x.t, "OpenBar 不支持 %s（矩阵、map）", x.fn)
	}
	b, ok := builtinFuncs[x.fn]
	if !ok && c.version < 5 {
		for _, pre := range []string{"ta.", "math.", "input.", "str."} {
			if b, ok = builtinFuncs[pre+x.fn]; ok {
				break
			}
		}
		if alias, found := v4Inputs[x.fn]; found && !ok {
			b, ok = builtinFuncs[alias]
		}
	}
	if !ok {
		switch x.fn {
		case "library":
			return cx{}, errAt(x.t, "这是%s脚本，OpenBar 只跑指标和策略", lang.T("库"))
		case "max_bars_back", "plotcandle", "plotbar":
			if x.fn == "plotcandle" || x.fn == "plotbar" {
				c.warn(x.t, "OpenBar 还不画 %s，会被跳过", x.fn)
			}
			return cx{k: kVoid}, nil
		}
		return cx{}, errAt(x.t, "OpenBar 不认识函数 %s", x.fn)
	}
	args, err := c.args(x, b.params, sc)
	if err != nil {
		return cx{}, err
	}
	for i, p := range b.params { // plotshape(style = shape.circle): the shape's number
		if enumParams[p] {
			args[i] = enumNum(args[i])
		}
	}
	if b.global && (c.local > 0 || c.depth > 0) {
		return cx{}, errAt(x.t, "%s 只能写在最外层，不能放在 if、for 或函数里", x.fn)
	}
	v, err := b.compile(c, args, x)
	if err != nil {
		return cx{}, err
	}
	if b.pure {
		v.simple = true
		konst := true
		for _, a := range args {
			if a.k == kMissing {
				continue
			}
			v.simple = v.simple && a.simple
			konst = konst && a.konst
		}
		if konst && v.k == kFloat && v.f != nil {
			return konstX(v.f(nil)), nil
		}
	}
	return v, nil
}

// args lines up a call's arguments with params, by place, then by name.
func (c *compiler) args(x *callX, params []string, sc *scope) ([]cx, error) {
	out := make([]cx, len(params))
	for i := range out {
		out[i] = cx{k: kMissing}
	}
	named := false
	transp := cx{k: kMissing}
	for i, a := range x.args {
		at := i
		if a.name != "" {
			named = true
			at = -1
			for j, p := range params {
				if p == a.name {
					at = j
				}
			}
			if at < 0 && a.name == "transp" {
				v, err := c.expr(a.x, sc)
				if err != nil {
					return nil, err
				}
				transp = v
				continue
			}
			if at < 0 {
				if ignoredArgs[a.name] {
					continue
				}
				return nil, errAt(a.t, "%s 没有叫 %s 的参数", x.fn, a.name)
			}
		} else if named {
			return nil, errAt(a.t, "带名字的参数后面不能再跟不带名字的")
		}
		if at >= len(params) {
			if variadic(params) {
				params = append(params, params[len(params)-1])
				out = append(out, cx{k: kMissing})
			} else {
				return nil, errAt(a.t, "%s 最多 %d 个参数", x.fn, len(params))
			}
		}
		if _, ok := a.x.(*tupleX); ok && params[at] == "options" { // read as it is written, by the input
			out[at] = cx{k: kVoid, tok: a.x.at()}
			continue
		}
		h := c.hint
		if at > 0 {
			c.hint = ""
		}
		v, err := c.expr(a.x, sc)
		c.hint = h
		if err != nil {
			return nil, err
		}
		v.tok = a.x.at()
		out[at] = v
	}
	foldTransp(params, out, transp)
	return out, nil
}

func variadic(params []string) bool {
	return len(params) > 0 && strings.HasSuffix(params[len(params)-1], "…")
}

// Arguments OpenBar has no use for, which any call may be given.
var ignoredArgs = map[string]bool{"editable": true, "tooltip": true, "inline": true, "group": true, "confirm": true,
	"display": true, "show_last": true, "trackprice": true, "join": true, "fillgaps": true, "force_overlay": true,
	"max_bars_back": true, "explicit_plot_zorder": true, "max_lines_count": true, "max_labels_count": true,
	"max_boxes_count": true, "max_polylines_count": true, "calc_bars_count": true, "dynamic_requests": true,
	"behind_chart": true, "timeframe": true, "timeframe_gaps": true, "scale": true, "active": true,
	"histbase": true, "textcolor": true, "size": true, "text": true, "offset": true}

// inline compiles a call of the script's own function f where it is
// called: what it keeps, as a moving average in it, is this call's own.
// A method's is called on recv, its first parameter.
func (c *compiler) inline(f *funcS, x *callX, sc *scope, recv *cx) (cx, error) {
	if c.depth > 24 {
		return cx{}, errAt(x.t, "函数 %s 调用自己，OpenBar 不支持递归", f.name)
	}
	params := make([]string, len(f.params))
	for i, p := range f.params {
		params[i] = p.t.text
	}
	var args []cx
	var err error
	if recv != nil {
		args, err = c.args(x, params[1:], sc)
		args = append([]cx{*recv}, args...)
	} else {
		args, err = c.args(x, params, sc)
	}
	if err != nil {
		return cx{}, err
	}
	inner := &scope{parent: c.global, vars: map[string]*variable{}}
	type bind struct {
		v    cx
		slot int
	}
	binds := make([]bind, len(args))
	for i, a := range args {
		if a.k == kMissing {
			if f.params[i].def == nil {
				return cx{}, errAt(x.t, "调用 %s 少了参数 %s", f.name, params[i])
			}
			if a, err = c.expr(f.params[i].def, c.global); err != nil {
				return cx{}, err
			}
		}
		if typ := f.params[i].typ; typ != "" { // pivot p = na: p is a pivot
			r, str, err := c.typeRef(typ, f.params[i].t)
			if err != nil {
				return cx{}, err
			}
			if str && isNaX(a) {
				a = strX("")
			} else if a.k == kFloat {
				a.ref = r.or(a.ref)
			}
		}
		// A constant given, as tf in levels('D'), is that constant in the body
		// but where the body assigns it again.
		var konst *cx
		if a.konst && !c.reassigned(params[i]) {
			k := a
			konst = &k
		}
		switch a.k {
		case kStr:
			binds[i] = bind{a, c.newStr()}
			inner.vars[params[i]] = &variable{k: kStr, slot: binds[i].slot, simple: a.simple, konst: konst}
		case kFloat:
			binds[i] = bind{a, c.newLocal(false)}
			inner.vars[params[i]] = &variable{k: kFloat, slot: binds[i].slot, simple: a.simple, ref: a.ref, konst: konst}
		default:
			return cx{}, errAt(a.tok, "这个参数要是数值或文字")
		}
	}
	c.depth++
	c.local++
	ss, v, err := c.blockValue(f.body, inner)
	c.depth--
	c.local--
	if err != nil {
		return cx{}, err
	}
	setup := func(m *Machine) {
		for _, b := range binds {
			if b.v.k == kStr {
				m.str[b.slot] = b.v.s(m)
			} else {
				m.regs[b.slot] = b.v.f(m)
			}
		}
		runBlock(m, ss)
	}
	switch v.k {
	case kStr:
		return cx{k: kStr, s: func(m *Machine) string { setup(m); return v.s(m) }}, nil
	case kTuple:
		return cx{k: kTuple, n: v.n, refs: v.refs, tu: func(m *Machine) []float64 { setup(m); return v.tu(m) }}, nil
	case kFloat:
		out := numX(func(m *Machine) float64 { setup(m); return v.f(m) })
		out.ref = v.ref
		return out, nil
	}
	return cx{k: kVoid, f: func(m *Machine) float64 { setup(m); return math.NaN() }}, nil
}

func (c *compiler) warn(t token, format string, args ...any) {
	e := errAt(t, format, args...)
	for _, w := range c.s.Warnings {
		if w.Msg == e.Msg {
			return
		}
	}
	c.s.Warnings = append(c.s.Warnings, e)
}

// parseColor reads #RRGGBB or #RRGGBBAA as a packed color.
func parseColor(s string) float64 {
	v, _ := strconv.ParseUint(s[1:], 16, 32)
	if len(s) == 7 {
		v = v<<8 | 0xff
	}
	return float64(uint32(v))
}
